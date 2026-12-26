"""Explicit matches for conditional definitions under file and line changes."""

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


def match(old, new, name="P.read", path="src/app.py"):
    return ["--match-definition", path, name, str(old), str(new)]


class DefinitionMatchTests(unittest.TestCase):
    def compare(self, before, after, *args):
        files = {"old": report(*before).encode(), "new": report(*after).encode()}
        with (
            patch.object(Path, "read_bytes", lambda path: files[path.name]),
            redirect_stdout(io.StringIO()) as out,
        ):
            review.main(["--baseline", "old", "--report", "new", *args])
        return out.getvalue()

    def test_reorder_and_growth_follow_the_selected_lines(self):
        before = [function("P.read", 12, line=5), function("P.read", 27, line=50)]
        after = [function("P.read", 12, line=80), function("P.read", 27, line=8)]
        self.assertIn("12 → 27", self.compare(before, after))
        a, b = match(5, 80), match(50, 8)
        for args in (a + b, b + a):
            self.assertIn("共 0 个", self.compare(before, after, *args))
        output = self.compare(before, [function("P.read", 13, line=9)], *match(5, 9))
        self.assertIn("12 → 13", output)

    def test_insertion_at_the_front_preserves_existing_line(self):
        before = [function("P.read", 15, line=674)]
        after = [function("P.read", 1, line=562, risk="low"), function("P.read", 18, line=674)]
        self.assertIn("15 → 18", self.compare(before, after, *match(674, 674)))

    def test_no_positional_fallback_or_baseline_reuse_within_a_matched_family(self):
        before = [function("P.read", 30, line=5), function("P.read", 22, line=40)]
        after = [function("P.read", 18, line=7), function("P.read", 30, line=44)]
        output = self.compare(before, after, *match(5, 44))
        self.assertIn("共 1 个", output)
        self.assertIn("高风险 · 基线未见", output)
        self.assertIn("src/app.py:7", output)

    def test_nested_local_does_not_inherit_a_reused_parents_ordinal(self):
        before = [
            function("P.read", 1, line=4, risk="low"),
            function("P.read.rate", 24, line=5),
            function("P.read", 1, line=55, risk="low"),
            function("P.read.rate", 17, line=56),
            function("P.reader.rate", 18, line=99),
        ]
        after = [before[0], function("P.read.rate", 18, line=5), before[-1]]
        self.assertIn("共 0 个", self.compare(before, after))
        parent, child = match(55, 4), match(56, 5, "P.read.rate")
        out = self.compare(before, after, *parent)
        self.assertIn("高风险 · 基线未见", out)
        self.assertNotIn("P.reader.rate", out)
        for args in (child, parent + child, child + parent):
            self.assertIn("17 → 18", self.compare(before, after, *args))

    def test_original_path_uses_baseline_style_through_a_file_rename(self):
        before = [
            function("P.read", cc, line=n, path=r"src\app.py") for n, cc in [(4, 24), (8, 17)]
        ]
        after = [function("P.read", 18, line=12, path="new/app.py")]
        args = ["--baseline-path-style", "windows", "--rename", "src/app.py", "new/app.py"]
        output = self.compare(before, after, *args, *match(8, 12, path=r".\src\app.py"))
        self.assertIn("17 → 18", output)
        self.assertIn("src/app.py:8", output)
        self.assertIn("new/app.py:12", output)
        with redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            self.compare(before, after, *args, *match(8, 12, path="new/app.py"))

    def test_roles_are_checked_even_if_other_definitions_share_the_name(self):
        def records(role):
            return {
                ("a", "read", role, i): review.Function("a", "read", i, "high", 21, 0, 0)
                for i in (1, 2)
            }

        before = records((False, None, "getter"))
        for other in [(False, None, "setter"), (True, None, None), (False, "f:int", None)]:
            with self.subTest(role=other), self.assertRaisesRegex(ValueError, "--match-definition"):
                review.align_baseline(
                    records(other), before, review.Alignment({}, [], (("a", "read", 1, 2),))
                )

    def test_newer_report_markers_cannot_be_silently_ignored(self):
        before = [function("P.read", line=5), function("P.read", line=10)]
        for marker in (
            {"dispatch_key": "f:int"},
            {"property_role": "getter"},
            {"is_overload": True},
        ):
            after = [{**before[0], **marker}]
            with (
                self.subTest(marker=marker),
                redirect_stderr(io.StringIO()) as err,
                self.assertRaises(SystemExit),
            ):
                self.compare(before, after, *match(10, 5))
            self.assertIn("--match-definition", err.getvalue().split("error:")[-1])

    def test_unrelated_moves_and_roles_do_not_interfere(self):
        before = [function("P.read", 24, line=4), function("P.read", 17, line=55), function("old")]
        after = [function("P.read", 18, line=4), function("new")]
        untouched = {**function("Other.read"), "property_role": "getter"}
        move = ["--move-function", "src/app.py", "old", "src/app.py", "new"]
        out = self.compare([*before, untouched], [*after, untouched], *move, *match(55, 4))
        self.assertIn("共 1 个", out)
        self.assertIn("17 → 18", out)

    def test_missing_duplicate_invalid_and_unique_endpoints_are_rejected(self):
        x, y = (function("P.read", line=n) for n in (5, 8))
        for before, after, args in [
            ([x], [x], match(5, 5)),
            ([x, x], [y], match(5, 8)),
            ([y], [x, x], match(8, 5)),
            ([x, y], [x, y], match(5, 5) + match(5, 8)),
            ([x, y], [x, y], match(5, 8) + match(8, 8)),
            ([x, y], [x], match(3, 5)),
            ([x, y], [x], match(8, 9)),
            ([x, y], [x], match("5.0", 5)),
            ([x, y], [x], match(5, 0)),
        ]:
            with (
                self.subTest(args=args),
                redirect_stderr(io.StringIO()) as err,
                self.assertRaises(SystemExit) as exc,
            ):
                self.compare(before, after, *args)
            self.assertEqual(exc.exception.code, 2)
            self.assertIn("--match-definition", err.getvalue().split("error:")[-1])

    def test_missing_baseline_rejected_before_scanning(self):
        with (
            patch.object(review, "scan") as scan,
            redirect_stderr(io.StringIO()) as err,
            self.assertRaises(SystemExit),
        ):
            review.main([".", *match(12, 12)])
        self.assertIn("--baseline", err.getvalue().split("error:")[-1])
        scan.assert_not_called()
