"""Regression tests using the pyscn v1.34.0 complexity JSON layout."""

import io
import json
import subprocess
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import review
else:
    import review


def function(name, cc=12, cognitive=10, depth=2, risk="high", line=5, path="src/app.py"):
    return {
        "name": name,
        "file_path": path,
        "scope_kind": "function",
        "start_line": line,
        "risk_level": risk,
        "metrics": {
            "complexity": cc,
            "cognitive_complexity": cognitive,
            "nesting_depth": depth,
            "sloc": 25,
        },
    }


def report(*rows, **extra):
    return json.dumps({"schema_version": 2, "complexity": {"functions": rows}, **extra})


def parse(*rows):
    return review.parse_report(report(*rows))


class ReviewTests(unittest.TestCase):
    def test_priorities_top_limit_and_function_scopes(self):
        rows = parse(
            function("first", 10, 18, 5),
            function("second", 9, 16),
            function("middle", 10, risk="medium"),
            function("tiny", 1, risk="low"),
            {"scope_kind": "module"},
            {"scope_kind": "class"},
        )
        output = review.review(rows, top=2)
        self.assertIn("报告含 4 个函数。中高风险函数共 3 个，列出 2 个。", output)
        self.assertLess(output.index("first"), output.index("second"))
        self.assertIn("减少嵌套", output)
        self.assertIn("短路顺序", output)
        self.assertNotIn("middle", output)
        self.assertNotIn("tiny", output)

    def test_diff_filters_unchanged_improved_removed_and_low(self):
        old = parse(function("same", line=1), function("better", 18), function("removed"))
        new = parse(
            function("same", line=80, path="./src/app.py"),
            function("better", 15),
            function("tiny", 1, risk="low"),
        )
        self.assertIn("共 0 个", review.review(new, old))

    def test_each_metric_can_trigger_a_regression(self):
        old = parse(function("branches"), function("logic"), function("nesting"))
        new = parse(
            function("branches", 13),
            function("logic", 11, 16),
            function("nesting", depth=4),
            function("added", 8, risk="medium"),
        )
        output = review.review(new, old)
        self.assertIn("圈复杂度 12 → 13", output)
        self.assertIn("认知复杂度 10 → 16", output)
        self.assertIn("嵌套深度 2 → 4", output)
        self.assertIn("中风险 · 基线未见", output)
        self.assertIn("参数化测试", output)

    def test_repeated_names_are_matched_in_source_order(self):
        old = parse(function("same", 14, line=21), function("same", 12, line=10))
        new = parse(function("same", 16, line=11), function("same", 14, line=22))
        output = review.review(new, old)
        self.assertIn("src/app.py:11", output)
        self.assertIn("12 → 16", output)
        self.assertNotIn("src/app.py:22", output)

    def test_adding_or_removing_overloads_keeps_the_implementation_aligned(self):
        def definitions(count, cc):
            signatures = [
                dict(function("Reader.read", 1, 0, 0, "low", line=2 * i + 2), is_overload=True)
                for i in range(count)
            ]
            # Reports may list the implementation first when sorted by complexity.
            return parse(function("Reader.read", cc, line=2 * count + 3), *signatures)

        for before, after in ((2, 3), (3, 2), (2, 0), (0, 2)):
            with self.subTest(before=before, after=after):
                old = definitions(before, 19)
                current = definitions(after, 19)
                self.assertEqual(len(current), after + 1)
                self.assertEqual(review.candidates(current, old), [])
                self.assertEqual(review.candidates(definitions(after, 15), old), [])
                output = review.review(definitions(after, 20), old)
                self.assertIn("圈复杂度 19 → 20", output)
                self.assertNotIn("· 基线未见", output)

    def test_explicit_overloads_do_not_reorder_other_definitions_on_rename(self):
        old = parse(function("read", 14, line=10), function("read", 12, line=20))
        new = parse(
            function("read", 13, line=30, path="new.py"),
            dict(function("read", 1, 0, 0, "low", line=16, path="new.py"), is_overload=True),
            function("read", 14, line=12, path="new.py"),
        )
        output = review.review(new, old, renames=[("src/app.py", "new.py")])
        self.assertIn("圈复杂度 12 → 13", output)
        self.assertIn("原位置 `src/app.py:20`", output)

    def test_unmarked_definitions_keep_their_original_sequence(self):
        old = parse(function("read", 12, line=8))
        for marker in ({}, {"is_overload": False}):
            with self.subTest(marker=marker):
                short = function("read", 1, 0, 0, "low", line=1) | marker
                current = parse(short, function("read", 12, line=8))
                self.assertIn("· 基线未见", review.review(current, old))

    def test_overload_metadata_and_metrics_are_validated(self):
        for value in ("false", 1, None):
            with self.subTest(value=value), self.assertRaisesRegex(review.ReportError, "is_overload"):
                parse(dict(function("read"), is_overload=value))
        with self.assertRaisesRegex(review.ReportError, "复杂度指标"):
            parse(dict(function("read", -1, risk="low"), is_overload=True))

    def test_dispatch_implementations_follow_owner_and_type_not_order(self):
        def implementation(key, cc, line):
            risk = "low" if cc < 10 else "medium" if cc < 20 else "high"
            return dict(function("_", cc, line=line, risk=risk), dispatch_key=key)

        old = parse(
            implementation("render:int", 24, 3),
            implementation("render:str", 19, 40),
            implementation("check:str", 22, 80),
        )
        reordered = parse(
            implementation("check:str", 22, 3),
            implementation("render:str", 19, 40),
            implementation("render:int", 24, 80),
        )
        self.assertEqual(review.candidates(reordered, old), [])
        worse = parse(implementation("render:str", 20, 3))
        self.assertIn("圈复杂度 19 → 20", review.review(worse, old))
        better = parse(implementation("render:bytes", 2, 3), implementation("render:int", 20, 10))
        self.assertEqual(review.candidates(better, old), [])
        self.assertIn("· 基线未见", review.review(parse(implementation("other:int", 20, 3)), old))

    def test_nested_dispatch_keys_survive_file_renames(self):
        old = parse(
            dict(function("Reader._.normalize", 24, line=3), dispatch_key="read:int"),
            dict(function("Reader._.normalize", 19, line=40), dispatch_key="read:models.Event"),
        )
        moved = function("Reader._.normalize", 20, line=3, path="new.py")
        current = parse(dict(moved, dispatch_key="read:models.Event"))
        output = review.review(current, old, renames=[("src/app.py", "new.py")])
        self.assertIn("圈复杂度 19 → 20", output)
        self.assertIn("原位置 `src/app.py:40`", output)

    def test_dispatch_metadata_must_be_explicit_and_well_formed(self):
        old = parse(function("_", 24))
        current = parse(dict(function("_", 20), dispatch_key="render:int"))
        self.assertIn("· 基线未见", review.review(current, old))
        for key in (None, 1, "", "render", "render:", "render:.int", "render:int|str", "a:b:c"):
            with self.subTest(key=key), self.assertRaisesRegex(review.ReportError, "dispatch_key"):
                parse(dict(function("_"), dispatch_key=key))

    def test_property_accessors_match_by_role_across_insertions_removals_and_moves(self):
        def accessor(role, cc, line, path="src/app.py"):
            row = function(
                "Invoice.status", cc, line=line, path=path, risk="low" if cc == 1 else "high"
            )
            return dict(row, property_role=role)

        getter = accessor("getter", 1, 2)
        old = parse(getter, accessor("setter", 24, 6), accessor("deleter", 19, 40))
        swapped = parse(getter, accessor("deleter", 19, 6), accessor("setter", 24, 40))
        self.assertEqual(review.candidates(swapped, old), [])
        before = parse(getter, accessor("deleter", 20, 6))
        inserted = parse(getter, accessor("setter", 1, 6), accessor("deleter", 20, 10))
        self.assertEqual(review.candidates(inserted, before), [])
        moved = parse(accessor("getter", 1, 2, "new.py"), accessor("deleter", 20, 6, "new.py"))
        output = review.review(moved, old, renames=[("src/app.py", "new.py")])
        self.assertIn("圈复杂度 19 → 20", output)
        self.assertIn("原位置 `src/app.py:40`", output)

    def test_property_roles_are_explicit_and_validated(self):
        old = parse(function("Invoice.status", 24))
        current = parse(dict(function("Invoice.status", 20), property_role="getter"))
        self.assertIn("· 基线未见", review.review(current, old))
        for role in (None, 1, "", "reader", ["setter"]):
            with self.subTest(role=role), self.assertRaisesRegex(review.ReportError, "property_role"):
                parse(dict(function("Invoice.status"), property_role=role))

    def test_rename_preserves_qualified_names_and_definition_order(self):
        old = parse(
            function("Parser.read", 14, line=21),
            function("Parser.read", 12, line=10),
        )
        new = parse(
            function("Parser.read", 16, line=11, path="new dir/core.py"),
            function("Parser.read", 14, line=22, path="new dir/core.py"),
            function("Other.read", 12, line=30, path="new dir/core.py"),
        )
        output = review.review(new, old, renames=[("./src/app.py", "new dir/./core.py")])
        self.assertIn("new dir/core.py:11", output)
        self.assertIn("原位置 `src/app.py:10`", output)
        self.assertIn("圈复杂度 12 → 16", output)
        self.assertNotIn("new dir/core.py:22", output)
        self.assertIn("Other.read", output)
        self.assertIn("中高风险函数共 2 个", output)
        self.assertNotIn("原位置", review.review(new, old))

    def test_rename_pairs_apply_simultaneously_including_swaps(self):
        old = parse(function("run", 17, path="a.py"), function("run", 12, path="b.py"))
        new = parse(function("run", 12, path="a.py"), function("run", 17, path="b.py"))
        pairs = [("a.py", "b.py"), ("b.py", "a.py")]
        self.assertIn("共 0 个", review.review(new, old, renames=pairs))

    def test_renames_reject_ambiguous_or_unmatched_paths(self):
        old = parse(function("a", path="a.py"), function("b", path="b.py"))
        new = parse(function("b", path="b.py"), function("c", path="c.py"), function("d", path="d.py"))
        for pairs, message in (
            ([("a.py", "c.py"), ("./a.py", "d.py")], "一一对应"),
            ([("a.py", "c.py"), ("b.py", "./c.py")], "一一对应"),
            ([("a.py", "c.py"), ("a.py", "c.py")], "一一对应"),
            ([("a.py", "b.py")], "冲突"),
            ([("b.py", "d.py")], "冲突"),
            ([("unknown.py", "c.py")], "基线报告"),
            ([("a.py", "unknown.py")], "当前报告"),
            ([("b.py", "./b.py")], "相同"),
            ([("", "c.py")], "不能为空"),
        ):
            with self.subTest(pairs=pairs), self.assertRaisesRegex(ValueError, message):
                review.review(new, old, renames=pairs)

    @patch.object(subprocess, "run")
    def test_cli_renames_omit_unchanged_functions_without_using_git(self, run):
        files = {
            "old.json": report(function("run", path="a.py"), function("go", path="b.py")),
            "new.json": report(function("run", path="c.py"), function("go", path="d.py")),
        }
        with (
            patch.object(Path, "read_bytes", lambda p: files[p.name].encode()),
            redirect_stdout(io.StringIO()) as output,
        ):
            args = ["--report", "new.json", "--baseline", "old.json"]
            review.main(args + ["--rename", "a.py", "c.py", "--rename", "b.py", "d.py"])
        self.assertIn("共 0 个", output.getvalue())
        run.assert_not_called()

    def test_valid_empty_report_is_not_a_parse_error(self):
        self.assertIn("报告含 0 个函数", review.review(parse()))
        self.assertIn("高风险 · 基线未见", review.review(parse(function("new")), parse()))

    def test_coverage_counts_modules_but_not_separate_class_scopes(self):
        totals = {"total_functions": 2, "functions_parsed": 2, "total_class_scopes": 1}
        section = {
            "summary": totals,
            "functions": [{"scope_kind": "module"}, function("Order.submit")],
            "class_scopes": [{"scope_kind": "class"}],
        }
        parsed = review.parse_report(report(complexity=section, summary=totals))
        self.assertEqual([fn.name for fn in parsed.values()], ["Order.submit"])
        empty = report(complexity={"summary": {"total_functions": 0}, "functions": []})
        self.assertEqual(review.parse_report(empty), {})

    def test_rejects_missing_rows_even_when_no_files_were_skipped(self):
        for rows in ([], [function("submit")]):
            for key in ("total_functions", "functions_parsed"):
                totals = {key: 3, "skipped_files": 0}
                for raw in (
                    report(complexity={"summary": totals, "functions": rows}),
                    report(*rows, summary=totals),
                ):
                    with self.subTest(raw=raw), self.assertRaisesRegex(review.ReportError, key):
                        review.parse_report(raw)

    def test_rejects_invalid_or_contradictory_counts(self):
        for count in (None, True, -1, 0, 1.0, "1", 2):
            totals = {"total_functions": 1, "functions_parsed": count}
            raw = report(complexity={"summary": totals, "functions": [function("submit")]})
            with (
                self.subTest(count=count),
                self.assertRaisesRegex(review.ReportError, "functions_parsed"),
            ):
                review.parse_report(raw)

    def test_filtered_report_is_an_input_error_on_either_side(self):
        partial = report(complexity={"summary": {"total_functions": 3}, "functions": []})
        files = {"partial.json": partial, "full.json": report(function("submit"))}
        for current, baseline in (("full.json", "partial.json"), ("partial.json", "full.json")):
            with (
                self.subTest(current=current),
                patch.object(Path, "read_bytes", lambda p: files[p.name].encode()),
                redirect_stdout(io.StringIO()) as stdout,
                redirect_stderr(io.StringIO()) as stderr,
            ):
                with self.assertRaises(SystemExit) as failure:
                    review.main(["--report", current, "--baseline", baseline])
                self.assertEqual(failure.exception.code, 2)
                self.assertIn("--min-complexity", stderr.getvalue())
                self.assertEqual(stdout.getvalue(), "")

    def test_malformed_and_partial_reports_are_rejected(self):
        for raw in (
            "{",
            "[]",
            "{}",
            report(schema_version=3),
            report({}),
            report(None),
            report(function("bad", cc=True)),
            report(function("bad", depth=-1)),
            report(function("bad", path="line\nbreak")),
            report(complexity={}),
            report(summary=None),
            report(summary={"skipped_files": 1}),
            report(complexity={"functions": [], "summary": {"skipped_files": 1}}),
            report(failures=[{"analysis": "complexity"}]),
            report(diagnostics=[{"code": "parse_error"}]),
        ):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                review.parse_report(raw)

    @patch.object(subprocess, "run")
    def test_directory_scan(self, run):
        run.return_value.stdout = report(function("found")).encode()
        with redirect_stdout(io.StringIO()) as output:
            review.main(["."])
        self.assertIn("found", output.getvalue())
        run.assert_called_once_with(
            [
                "pyscn",
                "analyze",
                "--select",
                "complexity",
                "--min-complexity",
                "1",
                "--json",
                "--output",
                "-",
                ".",
            ],
            cwd=Path("."),
            capture_output=True,
            check=True,
            timeout=120,
        )

    def test_complete_scan_needs_no_retry_even_if_filter_is_configured(self):
        raw = report(
            complexity={
                "config": {"report_unchanged": False},
                "summary": {"total_functions": 1},
                "functions": [function("choose")],
            }
        ).encode()
        with patch.object(review, "run_scan", return_value=raw) as run:
            self.assertEqual(review.scan(Path(".")), raw)
            run.assert_called_once_with(Path("."))

    @patch.object(subprocess, "run")
    def test_directory_baseline_recovers_hidden_definitions(self, run):
        simple = function("read", 1, 0, 0, "low", line=1)
        current = function("read", 13, line=8)
        filtered = report(
            complexity={
                "config": {"report_unchanged": False},
                "summary": {"total_functions": 2},
                "functions": [current],
            }
        )
        run.side_effect = [
            subprocess.CompletedProcess([], 0, stdout=raw.encode())
            for raw in (filtered, report(simple, current))
        ]
        baseline = report(simple, function("read", 12, line=8)).encode()
        with (
            patch.object(Path, "read_bytes", return_value=baseline),
            redirect_stdout(io.StringIO()) as output,
        ):
            review.main([".", "--baseline", "before.json"])
        self.assertIn("圈复杂度 12 → 13", output.getvalue())
        self.assertEqual(run.call_count, 2)
        first, retry = run.call_args_list
        self.assertEqual(retry.kwargs, first.kwargs)
        command = first.args[0].copy()
        command.insert(command.index("--json"), "--report-unchanged")
        self.assertEqual(retry.args[0], command)

    @patch.object(subprocess, "run")
    def test_unsupported_or_ineffective_retry_never_returns_filtered_scan(self, run):
        raw = report(
            complexity={
                "config": {"report_unchanged": False},
                "summary": {"total_functions": 1},
                "functions": [],
            }
        ).encode()
        hidden = subprocess.CompletedProcess([], 0, stdout=raw)
        for retry in (hidden, subprocess.CalledProcessError(1, "pyscn", stderr=b"unsupported")):
            with (
                self.subTest(retry=retry),
                self.assertRaisesRegex(ValueError, "report_unchanged = true"),
            ):
                run.side_effect = [hidden, retry]
                review.scan(Path("."))

    @patch.object(subprocess, "run")
    def test_saved_reports_need_no_binary(self, run):
        files = {"current.json": report(function("check", 15)), "old.json": report(function("check"))}
        with (
            patch.object(Path, "read_bytes", lambda p: files[p.name].encode()),
            redirect_stdout(io.StringIO()) as output,
        ):
            review.main(["--report", "current.json", "--baseline", "old.json", "--top", "1"])
        self.assertIn("12 → 15", output.getvalue())
        run.assert_not_called()

    @patch.object(subprocess, "run")
    def test_errors_are_actionable_and_exit_with_two(self, run):
        for args, error, text in (
            ([".", "--top", "0"], None, "正整数"),
            ([".", "--rename", "a.py", "b.py"], None, "--baseline"),
            (["."], FileNotFoundError(), "未找到 pyscn"),
            (["."], subprocess.TimeoutExpired("pyscn", 120), "120 秒"),
            (["."], subprocess.CalledProcessError(1, "pyscn", stderr=b"failed"), "failed"),
        ):
            run.side_effect = error
            with self.subTest(args=args, error=error), redirect_stderr(io.StringIO()) as stderr:
                with self.assertRaises(SystemExit) as failure:
                    review.main(args)
                self.assertEqual(failure.exception.code, 2)
                self.assertIn(text, stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
