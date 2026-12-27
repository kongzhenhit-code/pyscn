"""Compare the counting rules, recursion settings and thresholds used in risk reviews."""

import io
import json
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import review
    from .test_review import function
else:
    import review
    from test_review import function


def report(*rows, **section):
    return json.dumps({"schema_version": 2, "complexity": {"functions": rows, **section}}).encode()


class ThresholdTests(unittest.TestCase):
    def compare(self, old, new, *args, directory=False):
        files = {"before": old, "after": new}
        with (
            patch.object(Path, "read_bytes", lambda p: files[p.name]),
            patch.object(review, "scan", return_value=new) as scan,
            redirect_stderr(io.StringIO()) as error,
            redirect_stdout(io.StringIO()) as output,
        ):
            source = ["."] if directory else ["--report", "after"]
            try:
                review.main([*source, "--baseline", "before", *args])
            except SystemExit as failure:
                self.assertEqual(failure.code, 2)
                self.assertEqual(output.getvalue(), "")
                return error.getvalue()
            self.assertEqual(scan.call_count, int(directory))
            self.assertEqual(error.getvalue(), "")
            return output.getvalue()

    def test_different_or_partially_known_counting_rules_require_a_rescan(self):
        old = report(function("fee", 9, risk="low"))
        new = report(function("fee", 20), cyclomatic_revision=2)
        future = report(function("fee", 21), cyclomatic_revision=3)
        for first, second in ((old, new), (new, old), (new, future), (future, new)):
            for directory in (False, True):
                with self.subTest(first=first, second=second, directory=directory):
                    message = self.compare(first, second, directory=directory)
                    self.assertIn("cyclomatic_revision", message)
                    self.assertIn("重新扫描", message)

    def test_revision_checked_before_rename_or_filtering(self):
        old = report(cyclomatic_revision=2)
        new = report(cyclomatic_revision=3)
        self.assertIn("2 → 3", self.compare(old, new, "--rename", "a.py", "b.py"))
        self.assertIn("未标记 → 2", self.compare(report(), old))

    def test_same_or_both_unmarked_counting_rules_preserve_comparisons(self):
        for metadata in ({}, {"cyclomatic_revision": 2}, {"cyclomatic_revision": 3}):
            before = report(function("fee", 20), version="dev", **metadata)
            after = report(function("fee", 21), version="release", **metadata)
            self.assertIn("20 → 21", self.compare(before, after))
            self.assertIn("共 0 个", self.compare(before, before))

    def test_invalid_revision_cannot_be_read_as_an_unmarked_report(self):
        for value in (None, 0, -1, True, False, 2.0, "2", [], {}):
            with (
                self.subTest(value=value),
                self.assertRaisesRegex(review.ReportError, "cyclomatic_revision"),
            ):
                review.parse_report(report(cyclomatic_revision=value))

    def test_nesting_changes_require_their_own_rescan_even_with_the_same_cc_rule(self):
        old = report(function("rows", cc=4, depth=0, risk="low"), cyclomatic_revision=3)
        new = report(function("rows", cc=4, depth=2), cyclomatic_revision=3, nesting_revision=2)
        future = report(function("rows", cc=4, depth=3), cyclomatic_revision=3, nesting_revision=3)
        for first, second in ((old, new), (new, old), (new, future), (future, new)):
            for directory in (False, True):
                with self.subTest(first=first, second=second, directory=directory):
                    message = self.compare(first, second, directory=directory)
                    self.assertIn("nesting_revision", message)
                    self.assertIn("嵌套深度", message)
                    self.assertIn("重新扫描", message)

    def test_nesting_revision_alone_is_checked_before_filtering_and_rename(self):
        empty = report(nesting_revision=2)
        self.assertIn("未标记 → 2", self.compare(report(), empty, "--rename", "a.py", "b.py"))
        self.assertIn("2 → 3", self.compare(empty, report(nesting_revision=3)))
        self.assertIn("共 0 个", self.compare(empty, empty))

    def test_matching_nesting_rules_keep_real_regressions_and_do_not_mask_cc_drift(self):
        def rows(depth, cc_revision):
            return report(
                function("rows", depth=depth), cyclomatic_revision=cc_revision, nesting_revision=2
            )

        self.assertIn("2 → 3", self.compare(rows(2, 3), rows(3, 3)))
        self.assertIn("cyclomatic_revision", self.compare(rows(2, 3), rows(3, 4)))

    def test_invalid_depth_rule_is_rejected_even_on_its_own(self):
        for value in (None, 0, -1, True, False, 2.0, "2", [], {}):
            with (
                self.subTest(value=value),
                self.assertRaisesRegex(review.ReportError, "nesting_revision"),
            ):
                review.parse_report(report(cyclomatic_revision=3, nesting_revision=value))

    def test_drift_is_rejected_before_filtering_low_risk_rows(self):
        for key, old, new in (
            ("low_threshold", 9, 11),
            ("medium_threshold", 19, 22),
            ("cognitive_complexity_threshold", 6, 7),
            ("nesting_depth_threshold", 3, 4),
        ):
            before = report(function("fee", 19), config={key: old})
            after = report(function("fee", 20, risk="low"), config={key: new})
            for directory in (False, True):
                with self.subTest(key=key, directory=directory):
                    message = self.compare(before, after, directory=directory)
                    self.assertIn(key, message)
                    self.assertIn(f"{old} → {new}", message)
                    self.assertIn("重新扫描", message)

    def test_drift_rejected_even_for_empty_reports_and_renamed_files(self):
        old = {"medium_threshold": 19}
        new = {"medium_threshold": 17}
        self.assertIn("medium_threshold", self.compare(report(config=old), report(request=new)))
        before = report(function("fee", path="a.py"), request=old)
        after = report(function("fee", path="b.py"), config=new)
        self.assertIn("medium_threshold", self.compare(before, after, "--rename", "a.py", "b.py"))

    def test_recursive_drift_is_rejected_in_both_directions(self):
        tree = report(function("fee", path="src/pricing.py"), config={"recursive": True})
        flat = report(request={"recursive": False})
        for before, after in ((tree, flat), (flat, tree)):
            for directory in (False, True):
                with self.subTest(before=before, directory=directory):
                    message = self.compare(before, after, directory=directory)
                    self.assertIn("递归设置", message)
                    self.assertIn("recursive", message)
                    self.assertNotIn("风险阈值", message)

    def test_recursion_is_checked_on_rename_even_if_file_counts_match(self):
        before = report(function("fee", path="a.py"), request={"recursive": False})
        after = report(function("fee", path="b.py"), config={"recursive": True})
        self.assertIn("recursive", self.compare(before, after, "--rename", "a.py", "b.py"))

    def test_missing_recursion_and_removed_files_do_not_imply_a_setting_change(self):
        for flag in (False, True):
            settings = {"recursive": flag}
            before = report(
                function("fee", path="src/pricing.py"), config=settings, request=settings
            )
            for after in (report(), report(request=settings)):
                self.assertIn("共 0 个", self.compare(before, after))
            self.assertIn("基线未见", self.compare(report(), before))

    def test_recursion_must_be_boolean_and_consistent_within_each_report(self):
        for value in (0, 1, "false", None, [], {}):
            for field in ("config", "request"):
                with (
                    self.subTest(field=field, value=value),
                    self.assertRaisesRegex(review.ReportError, "recursive"),
                ):
                    review.parse_report(report(**{field: {"recursive": value}}))
        with self.assertRaisesRegex(review.ReportError, "recursive"):
            review.parse_report(report(config={"recursive": True}, request={"recursive": False}))

    def test_missing_legacy_fields_and_presentation_options_do_not_imply_drift(self):
        before = report(function("fee", 19), config={"low_threshold": 9, "sort_by": "risk"})
        for options in (
            {},
            {"request": {"medium_threshold": 18}},
            {"config": {"low_threshold": 9, "sort_by": "name", "report_unchanged": True}},
        ):
            with self.subTest(options=options):
                after = report(function("fee", 20), **options)
                self.assertIn("19 → 20", self.compare(before, after))

    def test_invalid_or_conflicting_settings_in_either_copy_are_rejected(self):
        for settings in (
            {"config": []},
            {"request": "bad"},
            {"config": {"medium_threshold": True}},
            {"config": {"nesting_depth_threshold": None}},
            {"request": {"low_threshold": "9"}},
            {"config": {"cognitive_complexity_threshold": 1.2}},
            {"request": {"medium_threshold": -1}},
            {"config": {"low_threshold": 0}},
            {"config": {"low_threshold": 9, "medium_threshold": 9}},
            {"config": {"low_threshold": 10}, "request": {"medium_threshold": 9}},
            {"config": {"medium_threshold": 19}, "request": {"medium_threshold": 20}},
        ):
            with self.subTest(settings=settings), self.assertRaises(review.ReportError):
                review.parse_report(report(**settings))

    def test_identical_custom_thresholds_preserve_the_scanner_risk(self):
        settings = {"low_threshold": 1, "medium_threshold": 3}
        before = report(function("fee", 3, risk="medium"), config=settings)
        after = report(function("fee", 4, risk="high"), request=settings, config=settings)
        output = self.compare(before, after)
        self.assertIn("高风险", output)
        self.assertIn("3 → 4", output)

    def test_changed_selection_must_not_look_like_a_deleted_function(self):
        for directory in (True, False):
            with self.subTest(directory=directory):
                before = report(function("cost", 20), file_selection_fingerprint="v1:" + "a" * 64)
                after = report(file_selection_fingerprint="v1:" + "b" * 64)
                message = self.compare(before, after, directory=directory)
                self.assertIn("文件筛选规则", message)
                self.assertIn("重新扫描", message)
                self.assertNotIn("a" * 64, message)
                self.assertNotIn("b" * 64, message)

    def test_matching_or_missing_selection_allows_legitimate_changes(self):
        settings = {"file_selection_fingerprint": "v1:" + "f" * 64}
        for before, after in ((settings, settings), ({}, settings), (settings, {})):
            with self.subTest(before=before, after=after):
                old = report(function("cost", 20), **before)
                self.assertIn("共 0 个", self.compare(old, report(**after)))
                self.assertIn("20 → 21", self.compare(old, report(function("cost", 21), **after)))

    def test_explicit_directory_rules_need_matching_evidence(self):
        current = report(function("fee", 21), file_selection_fingerprint="v2:" + "a" * 64)
        matched = report(function("fee", 20), file_selection_fingerprint="v2:" + "a" * 64)
        self.assertIn("20 → 21", self.compare(matched, current))
        for previous in (
            report(),
            report(file_selection_fingerprint="v1:" + "a" * 64),
            report(file_selection_fingerprint="v2:" + "b" * 64),
        ):
            for first, second in ((previous, current), (current, previous)):
                for directory in (False, True):
                    with self.subTest(previous=previous, first=first, directory=directory):
                        message = self.compare(first, second, directory=directory)
                        self.assertIn("文件筛选", message)
                        self.assertIn("重新扫描", message)

    def test_reject_invalid_or_unknown_selection_fingerprints(self):
        for bad in (
            False,
            None,
            1,
            {},
            [],
            "",
            "v3:" + "a" * 64,
            "v2:" + "g" * 64,
            "v1:" + "A" * 64,
            "a" * 64,
            "v1:" + "a" * 63,
            "v1:" + "0" * 64 + "\n",
        ):
            with (
                self.subTest(bad=bad),
                self.assertRaisesRegex(review.ReportError, "file_selection"),
            ):
                review.parse_report(report(file_selection_fingerprint=bad))
