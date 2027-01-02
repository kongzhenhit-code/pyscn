"""A changed role marker must not silently shift repeated function identities."""

import io
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import review
    from .test_review import function, parse, report
else:
    import review
    from test_review import function, parse, report


class RoleCoverageTests(unittest.TestCase):
    def test_lost_and_restored_markers_are_ambiguous_in_both_directions(self):
        for marker in (
            {"property_role": "setter"},
            {"dispatch_key": "emit:int"},
            {"is_overload": True},
        ):
            plain = function("read", cc=21, line=30)
            other = function("read", cc=1, risk="low", line=3)
            tagged = parse(other | marker, plain)
            untagged = parse(other, plain)
            for new, old in ((tagged, untagged), (untagged, tagged)):
                with (
                    self.subTest(marker=marker),
                    self.assertRaisesRegex(review.ReportError, "角色.*src/app.py.*read"),
                ):
                    review.candidates(new, old)

    def test_cli_rejects_incomparable_accessors_after_file_rename(self):
        before = report(
            function("Order.units", 1, line=2, risk="low") | {"property_role": "getter"},
            function("Order.units", 24, line=6) | {"property_role": "setter"},
            function("Order.units", 19, line=40) | {"property_role": "deleter"},
        )
        after = report(
            function("Order.units", 1, line=3, path="new.py", risk="low"),
            function("Order.units", 20, line=7, path="new.py"),
        )
        files = {"old.json": before, "new.json": after}
        with (
            patch.object(Path, "read_bytes", lambda p: files[p.name].encode()),
            redirect_stdout(io.StringIO()) as out,
            redirect_stderr(io.StringIO()) as err,
            self.assertRaises(SystemExit) as exc,
        ):
            review.main(
                [
                    "--baseline",
                    "old.json",
                    "--report",
                    "new.json",
                    "--rename",
                    "src/app.py",
                    "new.py",
                ]
            )
        self.assertEqual(exc.exception.code, 2)
        self.assertEqual(out.getvalue(), "")
        self.assertIn("new.py", err.getvalue())
        self.assertIn("Order.units", err.getvalue())

    def test_role_changes_in_other_files_and_names_are_independent(self):
        a = function("read", 21)
        b = function("read", 22, path="other.py")
        sig = function("read", 1, risk="low", line=2) | {"is_overload": True}
        old = parse(a, b, sig)
        added = function("read", 12, path="other.py", line=40)
        second = function("write", 13, line=50)
        current = parse(a, b, added, second)
        self.assertEqual(len(review.candidates(current, old)), 2)
        self.assertEqual(len(review.candidates(current, None)), 4)

    def test_adding_or_removing_a_role_alone_preserves_ordinary_implementation(self):
        impl = function("read", 21, line=40)
        declaration = function("read", 1, risk="low", line=1) | {"is_overload": True}
        tagged = parse(impl, declaration)
        ordinary = parse(impl)
        self.assertEqual(review.candidates(ordinary, tagged), [])
        self.assertEqual(review.candidates(tagged, ordinary), [])
        self.assertEqual(len(review.candidates(tagged, parse())), 1)
