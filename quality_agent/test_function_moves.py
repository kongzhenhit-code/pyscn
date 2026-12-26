"""Explicit, simultaneous alignment under file splitting and identifier changes."""

import io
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


def move(old, new, source="src/app.py", target="src/app.py"):
    return ["--move-function", source, old, target, new]


class FunctionMoveTests(unittest.TestCase):
    def compare(self, before, after, *options):
        files = {"a": report(*before).encode(), "b": report(*after).encode()}
        with (
            patch.object(Path, "read_bytes", lambda path: files[path.name]),
            redirect_stdout(io.StringIO()) as output,
        ):
            review.main(["--baseline", "a", "--report", "b", *options])
        return output.getvalue()

    def test_split_one_file_without_moving_its_remaining_functions(self):
        before = [function("a"), function("C.b"), function("stay")]
        after = [
            function("read", path="io.py"),
            function("D.b", 14, path="model.py"),
            function("stay"),
            function("new"),
        ]
        out = self.compare(
            before,
            after,
            *move("a", "read", target="io.py"),
            *move("C.b", "D.b", target="model.py"),
        )
        self.assertIn("共 2 个", out)
        self.assertIn("12 → 14", out)
        self.assertIn("D.b", out)
        self.assertIn("C.b", out)
        self.assertIn("new", out)
        self.assertNotIn("read", out)
        self.assertNotIn("stay", out)

    def test_same_file_rename_reports_original_qualified_name(self):
        before = [function("A.old", 20)]
        after = [function("A.new", 21)]
        out = self.compare(before, after, *move("A.old", "A.new"))
        self.assertIn("20 → 21", out)
        self.assertIn("A.old", out)
        self.assertIn("A.new", out)
        self.assertIn("基线未见", self.compare(before, after).split("1. **")[1])

    def test_simultaneous_handoff_preserves_regression_in_either_order(self):
        before = [function("current", 24), function("preview", 20)]
        after = [function("legacy", 1, risk="low"), function("current", 21)]
        a, b = move("current", "legacy"), move("preview", "current")
        for order in (a + b, b + a):
            out = self.compare(before, after, *order)
            self.assertIn("20 → 21", out)
            self.assertIn("preview", out)
            self.assertNotIn("legacy", out)

    def test_reused_parent_cannot_silently_pair_unrelated_local_functions(self):
        before = [
            function("current"),
            function("preview"),
            function("current.price", 24),
            function("preview.price", 20),
            function("current_extra.price", 22),
        ]
        after = [
            function("legacy"),
            function("current"),
            function("legacy.price", 1, risk="low"),
            function("current.price", 21),
            function("current_extra.price", 22),
        ]
        parents = move("current", "legacy") + move("preview", "current")
        with redirect_stderr(io.StringIO()) as error, self.assertRaises(SystemExit) as failure:
            self.compare(before, after, *parents)
        self.assertEqual(failure.exception.code, 2)
        self.assertIn("current.price", error.getvalue().split("error:")[-1])
        children = move("current.price", "legacy.price") + move("preview.price", "current.price")
        out = self.compare(before, after, *parents, *children)
        self.assertIn("20 → 21", out)
        self.assertNotIn("current_extra.price", out)

    def test_cycle(self):
        before = [function("a", 10), function("b", 11), function("c", 12)]
        after = [function("b", 10), function("c", 11), function("a", 12)]
        out = self.compare(before, after, *move("a", "b"), *move("b", "c"), *move("c", "a"))
        self.assertIn("共 0 个", out)

    def test_whole_file_rename_and_path_styles_use_original_paths(self):
        before = [
            function("old", path=r"src\app.py"),
            function("stay", path=r"src\app.py"),
        ]
        after = [
            function("new", path="pkg/new.py"),
            function("stay", path="pkg/new.py"),
        ]
        out = self.compare(
            before,
            after,
            "--baseline-path-style",
            "windows",
            "--report-path-style",
            "posix",
            "--rename",
            "src/app.py",
            "pkg/new.py",
            *move("old", "new", r".\src\app.py", "pkg/./new.py"),
        )
        self.assertIn("共 0 个", out)

    def test_reject_unknown_ambiguous_or_partial_mappings(self):
        a, b, c = function("a"), function("b"), function("c")
        ab, bc = move("a", "b"), move("b", "c")
        for before, after, args in (
            ([a], [b], move("a", "c")),
            ([a], [b], move("c", "b")),
            ([a, a], [b], ab),
            ([a], [b, b], ab),
            ([a, b], [b, c], ab),
            ([a, b], [b, c], bc),
            ([a], [b, c], ab + move("a", "c", "./src/app.py")),
            ([a, b], [c], bc + move("a", "c", target="./src/app.py")),
            ([a], [a], move("a", "a")),
            ([a], [b], move("a", "b\n")),
        ):
            with (
                self.subTest(args=args, before=len(before), after=len(after)),
                redirect_stderr(io.StringIO()) as error,
                self.assertRaises(SystemExit) as failure,
            ):
                self.compare(before, after, *args)
            self.assertEqual(failure.exception.code, 2)
            self.assertIn("--move-function", error.getvalue().split("error:")[-1])

    def test_missing_baseline_rejected_before_scan(self):
        with (
            patch.object(review, "scan") as scan,
            redirect_stderr(io.StringIO()) as error,
            self.assertRaises(SystemExit) as failure,
        ):
            review.main([".", *move("a", "b")])
        self.assertEqual(failure.exception.code, 2)
        self.assertIn("--baseline", error.getvalue().split("error:")[-1])
        scan.assert_not_called()
