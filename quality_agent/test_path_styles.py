"""Path matching is controlled by the generating scanner, not the review host."""

import io
import os
import subprocess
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


class PathStyleTests(unittest.TestCase):
    def compare(self, before, after, *options):
        files = {"before.json": before.encode(), "after.json": after.encode()}
        with (
            patch.object(Path, "read_bytes", lambda path: files[path.name]),
            redirect_stdout(io.StringIO()) as output,
        ):
            review.main(["--report", "after.json", "--baseline", "before.json", *options])
        return output.getvalue()

    def test_current_and_baseline_have_independent_styles(self):
        windows = report(function("check", 23, path=r"src\app.py"))
        posix = report(function("check", 23, path="./src/app.py"))
        for left, right, before, after in (
            (windows, posix, "windows", "posix"),
            (posix, windows, "posix", "windows"),
        ):
            with self.subTest(before=before):
                out = self.compare(
                    left, right, "--baseline-path-style", before, "--report-path-style", after
                )
                self.assertIn("共 0 个", out)
                self.assertIn(
                    "高风险 · 基线未见",
                    self.compare(
                        left,
                        right,
                        "--baseline-path-style",
                        "posix",
                        "--report-path-style",
                        "posix",
                    ),
                )

    def test_posix_preserves_literal_backslash_and_case(self):
        data = report(
            function("same", path=r"src\a.py"),
            function("same", path="src/a.py"),
            function("same", path="src/A.py"),
        )
        parsed = review.parse_report(data, path_style="posix")
        self.assertEqual({fn.path for fn in parsed.values()}, {r"src\a.py", "src/a.py", "src/A.py"})
        before = report(function("same", path=r"src\a.py"))
        after = report(function("same", path="src/a.py"))
        out = self.compare(
            before, after, "--baseline-path-style", "posix", "--report-path-style", "posix"
        )
        self.assertIn("高风险 · 基线未见", out)

    def test_default_native_keeps_host_rules(self):
        raw = report(function("check", path=r"./src\dir/./app.py"))
        parsed = review.parse_report(raw)
        self.assertEqual(next(iter(parsed.values())).path, os.path.normpath(r"./src\dir/./app.py"))

    def test_distinct_source_paths_cannot_collapse_even_with_different_names(self):
        ambiguous = report(
            function("first", path=r"src\app.py"),
            function("second", path="src/app.py"),
        )
        for before, after, flag in (
            (ambiguous, report(), "--baseline-path-style"),
            (report(), ambiguous, "--report-path-style"),
        ):
            with self.subTest(flag=flag), redirect_stderr(io.StringIO()) as error:
                with self.assertRaises(SystemExit) as exit_status:
                    self.compare(before, after, flag, "windows")
                self.assertEqual(exit_status.exception.code, 2)
                self.assertIn("路径冲突", error.getvalue())

    def test_rename_each_side_uses_its_report_style(self):
        opts = ["--baseline-path-style", "windows", "--report-path-style", "posix"]
        before = report(function("read", 20, path=r"old\src\lib.py"))
        after = report(function("read", 25, path=r"new\dir/app.py"))
        out = self.compare(before, after, *opts, "--rename", r"old/src\lib.py", r"new\dir/app.py")
        self.assertIn("圈复杂度 20 → 25", out)
        self.assertIn("old/src/lib.py:5", out)
        self.assertIn(r"new\dir/app.py:5", out)
        reverse = self.compare(
            after,
            before,
            "--baseline-path-style",
            "posix",
            "--report-path-style",
            "windows",
            "--rename",
            r"new\dir/app.py",
            r"old\src/lib.py",
        )
        self.assertIn("共 0 个", reverse)

    def test_rename_duplicates_are_checked_after_normalization(self):
        before = report(function("fn", path=r"src\a.py"))
        after = report(function("fn", path="b.py"), function("fn", path="c.py"))
        with redirect_stderr(io.StringIO()) as error, self.assertRaises(SystemExit) as exit_status:
            self.compare(
                before,
                after,
                "--baseline-path-style",
                "windows",
                "--rename",
                r"src\a.py",
                "b.py",
                "--rename",
                "src/a.py",
                "c.py",
            )
        self.assertEqual(exit_status.exception.code, 2)
        self.assertIn("一一对应", error.getvalue())

    def test_windows_style_preserves_source_order_and_case(self):
        before = report(
            function("read", 24, line=9, path=r"src\A.py"),
            function("read", 21, line=3, path=r"src\A.py"),
            function("read", 26, line=2, path=r"src\a.py"),
        )
        after = report(
            function("read", 22, line=5, path="src/A.py"),
            function("read", 24, line=10, path="src/A.py"),
            function("read", 26, line=4, path="src/a.py"),
        )
        out = self.compare(
            before, after, "--baseline-path-style", "windows", "--report-path-style", "posix"
        )
        self.assertIn("共 1 个", out)
        self.assertIn("圈复杂度 21 → 22", out)
        self.assertIn("src/A.py:5", out)

    @patch.object(subprocess, "run")
    def test_native_directory_against_a_saved_foreign_baseline(self, run):
        for host, local, old, style in (
            ("posix", "src/app.py", r"src\app.py", "windows"),
            ("nt", r"src\app.py", "src/app.py", "posix"),
        ):
            before = report(function("parse", path=old)).encode()
            run.return_value.stdout = report(function("parse", path=local)).encode()
            with (
                self.subTest(host=host),
                patch.object(review, "os") as platform,
                patch.object(Path, "read_bytes", return_value=before),
                redirect_stdout(io.StringIO()) as out,
            ):
                platform.name = host
                review.main([".", "--baseline", "old.json", "--baseline-path-style", style])
                self.assertIn("共 0 个", out.getvalue())

    @patch.object(subprocess, "run")
    def test_unbound_options_stop_before_scan(self, run):
        for args, expected in (
            ([".", "--report-path-style", "windows"], "--report"),
            ([".", "--baseline-path-style", "posix"], "--baseline"),
            (["--report", "a.json", "--report-path-style", "guess"], "guess"),
        ):
            with self.subTest(args=args), redirect_stderr(io.StringIO()) as error:
                with self.assertRaises(SystemExit) as exit_status:
                    review.main(args)
                self.assertEqual(exit_status.exception.code, 2)
                self.assertIn(expected, error.getvalue())
        run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
