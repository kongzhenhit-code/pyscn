"""Command-level checks of machine-readable complexity reviews and CI results."""

import io
import json
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import review
    from .test_review import function, report
else:
    import review
    from test_review import function, report


class QualityGateTests(unittest.TestCase):
    def run_review(self, current, *flags, before=None):
        files = {"new.json": current, "old.json": before}
        args = ["--report", "new.json", *flags]
        if before is not None:
            args.extend(["--baseline", "old.json"])
        with (
            patch.object(Path, "read_bytes", lambda p: files[p.name].encode()),
            redirect_stdout(io.StringIO()) as out,
            redirect_stderr(io.StringIO()) as err,
        ):
            try:
                status = review.main(args)
            except SystemExit as exc:
                status = exc.code
        return status, out.getvalue(), err.getvalue()

    def test_default_review_stays_advisory(self):
        status, out, err = self.run_review(report(function("run")))
        self.assertEqual((status, err), (0, ""))
        self.assertIn("高风险", out)
        self.assertNotIn("阈值", out)
        status, out, _ = self.run_review(report(function("run")), "--json")
        self.assertEqual(status, 0)
        data = json.loads(out)
        self.assertIsNone(data["gate"])
        self.assertEqual(data["findings"][0]["change"], "current")

    def test_require_counts_names_the_missing_side_instead_of_passing_ci(self):
        legacy = report()
        complete = report(summary={"total_functions": 0})
        gate = ("--json", "--fail-on", "high")
        status, out, _ = self.run_review(legacy, *gate, before=complete)
        self.assertEqual(status, 0)
        self.assertTrue(json.loads(out)["gate"]["passed"])
        for current, baseline, missing in (
            (legacy, None, "当前"),
            (legacy, complete, "当前"),
            (complete, legacy, "基线"),
        ):
            with self.subTest(side=missing, baseline=baseline):
                status, out, err = self.run_review(
                    current, *gate, "--require-counts", before=baseline
                )
                self.assertEqual((status, out), (2, ""))
                self.assertIn(missing, err)
                self.assertIn("total_functions", err)

    def test_either_summary_can_confirm_counts_before_module_filtering(self):
        current = report(
            complexity={
                "summary": {"functions_parsed": 2},
                "functions": [{"scope_kind": "module"}, function("deliver")],
            }
        )
        before = report(summary={"total_functions": 0})
        status, out, err = self.run_review(
            current, "--require-counts", "--json", "--fail-on", "high", before=before
        )
        self.assertEqual((status, err), (1, ""))
        self.assertEqual(json.loads(out)["gate"]["matched"], 1)
        status, _, _ = self.run_review(before, "--require-counts", before=before)
        self.assertEqual(status, 0)

    def test_require_counts_never_silences_an_invalid_second_total(self):
        bad = report(
            summary={"total_functions": 0},
            complexity={"summary": {"functions_parsed": False}, "functions": []},
        )
        status, out, err = self.run_review(bad, "--require-counts", "--json")
        self.assertEqual((status, out), (2, ""))
        self.assertIn("functions_parsed", err)

    def test_threshold_respects_baseline_and_renames(self):
        before = report(function("parse", 30), function("emit", 10, risk="medium"))
        after = report(
            function("parse", 30, path="new.py"),
            function("emit", 11, risk="medium", path="new.py"),
        )
        for level, code in (("high", 0), ("medium", 1)):
            with self.subTest(level=level):
                status, out, _ = self.run_review(
                    after,
                    "--json",
                    "--fail-on",
                    level,
                    "--rename",
                    "src/app.py",
                    "new.py",
                    before=before,
                )
                data = json.loads(out)
                self.assertEqual(status, code)
                self.assertEqual(
                    data["gate"], {"threshold": level, "matched": code, "passed": code == 0}
                )
                self.assertEqual(data["total_findings"], 1)
                (item,) = data["findings"]
                self.assertEqual(item["change"], "increased")
                self.assertEqual(item["baseline"]["path"], "src/app.py")
                self.assertEqual(item["current"]["path"], "new.py")
                self.assertEqual(item["current"]["cc"], 11)
                self.assertEqual(item["baseline"]["cc"], 10)

    def test_gate_checks_every_finding_even_if_list_truncated(self):
        after = report(
            function("first", 20), function("second", 19), function("third", 10, risk="medium")
        )
        status, out, err = self.run_review(
            after, "--top", "1", "--json", "--fail-on", "medium", before=report()
        )
        self.assertEqual((status, err), (1, ""))
        data = json.loads(out)
        self.assertEqual(data["gate"]["matched"], 3)
        self.assertEqual(data["total_findings"], 3)
        self.assertEqual(len(data["findings"]), 1)
        item = data["findings"][0]
        self.assertEqual(item["change"], "unmatched")
        self.assertIsNone(item["baseline"])
        self.assertEqual(item["current"]["name"], "first")

    def test_unchanged_high_risk_passes_but_an_increase_in_depth_fails(self):
        before = report(function("parse", 20, depth=4))
        clean, _, _ = self.run_review(before, "--fail-on", "high", before=before)
        self.assertEqual(clean, 0)
        changed = report(function("parse", 19, depth=5))
        status, out, _ = self.run_review(changed, "--fail-on", "high", before=before)
        self.assertEqual(status, 1)
        self.assertIn("未通过", out)
        self.assertIn("4 → 5", out)

    def test_without_baseline_gate_uses_all_functions(self):
        for level, code in (("high", 0), ("medium", 1)):
            with self.subTest(level=level):
                status, _, _ = self.run_review(
                    report(function("中间", risk="medium")), "--fail-on", level
                )
                self.assertEqual(status, code)
        status, out, _ = self.run_review(report(), "--fail-on", "medium", "--json")
        self.assertEqual(status, 0)
        self.assertTrue(json.loads(out)["gate"]["passed"])

    def test_invalid_input_never_produces_a_clean_review(self):
        for data, level in (("{", "high"), (report(), "low"), (report(diagnostics=["bad"]), "medium")):
            with self.subTest(data=data, level=level):
                status, out, err = self.run_review(data, "--json", "--fail-on", level)
                self.assertEqual(status, 2)
                self.assertEqual(out, "")
                self.assertTrue(err)
