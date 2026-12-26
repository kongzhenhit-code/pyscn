"""Reviewed function mappings share the same matching rules as inline flags."""

import io
import json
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


class ReviewedMovesTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        old, new = self.root / "base.json", self.root / "current.json"
        old.write_text(report(function("cost"), function("cost.fee")), encoding="utf-8")
        new.write_text(report(function("price"), function("price.fee", cc=14)), encoding="utf-8")
        self.args = ["--baseline", str(old), "--report", str(new)]
        self.parent = ["--move-function", "src/app.py", "cost", "src/app.py", "price"]
        self.child = ["--move-function", "src/app.py", "cost.fee", "src/app.py", "price.fee"]

    def save(self, content, filename="核对 表.json"):
        path = self.root / filename
        path.write_bytes(content if isinstance(content, bytes) else json.dumps(content).encode())
        return ["--moves-file", str(path)]

    def invoke(self, *options):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            result = review.main([*self.args, *options])
        self.assertEqual(err.getvalue(), "")
        return result, out.getvalue()

    def reject(self, *options):
        out, err = io.StringIO(), io.StringIO()
        with self.assertRaises(SystemExit) as ex, redirect_stdout(out), redirect_stderr(err):
            review.main([*self.args, *options])
        self.assertEqual(ex.exception.code, 2)
        self.assertEqual(out.getvalue(), "")
        self.assertNotIn("Traceback", err.getvalue())
        return err.getvalue().splitlines()[-1]

    def test_partial_approval_and_regression_after_complete_approval(self):
        expected = self.invoke(*self.parent, *self.child)
        self.assertIn("圈复杂度 12 → 14", expected[1])
        both = self.save([self.parent, self.child])
        self.assertEqual(expected, self.invoke(*both))
        parent = self.save([self.parent])
        self.assertIn("基线未见", self.invoke(*parent)[1])
        self.assertEqual(expected, self.invoke(*parent, *self.child))
        child = self.save([self.child], "helpers.json")
        self.assertEqual(expected, self.invoke(*child, *parent))

    def test_paths_are_interpreted_by_report_style(self):
        moves = self.save([[self.parent[0], r"src\app.py", *self.parent[2:]]])
        self.assertEqual(
            self.invoke(*self.parent),
            self.invoke("--baseline-path-style", "windows", "--report-path-style", "posix", *moves),
        )

    def test_repeated_or_stale_endpoints_never_partially_applied(self):
        saved = self.save([self.parent])
        self.reject(*saved, *self.parent)
        self.reject(*saved, *saved)
        self.reject(*self.save([self.parent, [*self.child[:-1], "missing"]]))

    def test_bad_input_fails_before_scanning(self):
        self.args = [str(self.root), "--baseline-dir", str(self.root)]
        with patch("shutil.which", return_value="pyscn"), patch.object(review, "scan") as scan:
            for bad in (
                b"\xff",
                b"not JSON",
                b"[" * 1500 + b"]" * 1500,
                [],
                {},
                self.parent,
                [None],
                [["--top", "2", *self.parent[2:]]],
                [self.parent, self.child[1:]],
                [[*self.parent, "extra"]],
                *([self.parent, [*self.child[:-1], field]] for field in (42, {}, "  ", "a\nb")),
            ):
                with self.subTest(bad=str(bad)[:80]):
                    self.assertIn("--moves-file", self.reject(*self.save(bad)))
            scan.assert_not_called()

    def test_no_implicit_map_and_no_unbounded_read(self):
        self.reject("--moves-file", str(self.root / "missing.json"))
        self.reject("--moves-file", str(self.root))
        raw = json.dumps([self.parent]).encode().ljust(1024 * 1024)
        self.assertEqual(self.invoke(*self.parent), self.invoke(*self.save(raw)))
        self.reject(*self.save(raw + b" "))
        self.args = self.args[2:]
        self.assertIn("--baseline", self.reject(*self.save([self.parent])))
