"""Exercise two working copies through the same CLI as archived reports."""

import io
import os
import subprocess
import tempfile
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


class BaselineDirectoryTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.before = Path(temp.name, "checkout A")
        self.after = Path(temp.name, "checkout B")
        self.before.mkdir()
        self.after.mkdir()
        self.pair = [str(self.after), "--baseline-dir", str(self.before)]
        self.output = io.StringIO()
        self.error = io.StringIO()

    def invoke(self, *args):
        with redirect_stdout(self.output), redirect_stderr(self.error):
            review.main(list(args))

    def reject(self, *args):
        with self.assertRaises(SystemExit) as failure:
            self.invoke(*args)
        self.assertEqual(failure.exception.code, 2)
        self.assertEqual(self.output.getvalue(), "")
        return self.error.getvalue()

    @staticmethod
    def result(cc, path="src/app.py"):
        data = report(function("fee", cc, path=path)).encode()
        return subprocess.CompletedProcess([], 0, stdout=data)

    @unittest.skipUnless(os.name == "posix", "Parent steps follow symlinks on POSIX")
    @patch("subprocess.run")
    def test_parent_of_link_resolves_to_the_selected_installation(self, run):
        prefix = self.before.parent
        release = prefix / "releases" / "latest"
        release.mkdir(parents=True)
        (release / "docs").mkdir()
        (prefix / "current").symlink_to(release / "docs", target_is_directory=True)
        scanner = release / "pyscn"
        scanner.touch(mode=0o755)
        run.side_effect = [self.result(19), self.result(20)]
        with patch.dict(os.environ, PATH=str(prefix / "current" / "..")):
            self.invoke(*self.pair)
        self.assertEqual(run.call_count, 2)
        for call in run.call_args_list:
            self.assertTrue(scanner.samefile(call.args[0][0]))

    @patch("subprocess.run")
    @patch("shutil.which", return_value="local tools/pyscn")
    def test_same_executable_and_relative_paths_for_both_roots(self, which, run):
        run.side_effect = [self.result(19), self.result(20, "src/billing.py")]
        self.invoke(*self.pair, "--rename", "src/app.py", "src/billing.py")
        self.assertIn("19 → 20", self.output.getvalue())
        self.assertNotIn("基线未见", self.output.getvalue().split("1. **")[-1])
        which.assert_called_once_with("pyscn")
        self.assertEqual(run.call_count, 2)
        self.assertEqual([c.kwargs["cwd"] for c in run.call_args_list], [self.before, self.after])
        first, second = [c.args[0] for c in run.call_args_list]
        self.assertEqual(first, second)
        self.assertEqual(Path(first[0]), Path("local tools/pyscn").absolute())
        self.assertEqual(first[-1], ".")

    @patch("subprocess.run")
    @patch("shutil.which", return_value="pyscn")
    def test_failure_reports_the_side_without_a_partial_review(self, which, run):
        for fail in (
            subprocess.TimeoutExpired("pyscn", 120),
            subprocess.CalledProcessError(1, "pyscn", stderr=b"invalid project"),
            subprocess.CompletedProcess([], 0, stdout=b"not JSON"),
            subprocess.CompletedProcess([], 0, stdout=b"{}"),
        ):
            for label, prior in (("基线", []), ("当前", [self.result(19)])):
                with self.subTest(label=label, fail=fail):
                    run.reset_mock()
                    self.error = io.StringIO()
                    run.side_effect = [*prior, fail]
                    self.assertIn(label, self.reject(*self.pair))
                    self.assertEqual(run.call_count, len(prior) + 1)

    @patch("subprocess.run")
    def test_options_rejected_before_scanning(self, run):
        for args in (
            [*self.pair, "--baseline", "before.json"],
            ["--report", "after.json", "--baseline-dir", str(self.before)],
            [*self.pair, "--baseline-path-style", "windows"],
            [*self.pair, "--report-path-style", "posix"],
            [*self.pair, "--top", "0"],
            ["--baseline-dir", str(self.before)],
        ):
            with self.subTest(args=args):
                self.reject(*args)
        run.assert_not_called()

    @patch("subprocess.run")
    @patch("shutil.which", return_value="pyscn")
    def test_check_both_roots_before_launch(self, which, run):
        self.assertIn("当前", self.reject("missing", "--baseline-dir", str(self.before)))
        self.error = io.StringIO()
        self.assertIn("基线", self.reject(str(self.after), "--baseline-dir", "missing"))
        run.assert_not_called()

    @patch("subprocess.run")
    @patch("shutil.which", return_value=None)
    def test_missing_scanner(self, which, run):
        self.assertIn("pyscn", self.reject(*self.pair))
        run.assert_not_called()
