"""Function moves with optional singledispatch roles on schema 2 definitions."""

import unittest
from collections import Counter

if __package__:
    from . import review
else:
    import review


def records(*rows):
    """Build role-aware identities independently of the installed report reader."""
    seen = Counter()
    result = {}
    for line, (name, cc, dispatch) in enumerate(rows, 1):
        role = (False, dispatch, None)
        prefix = ("app.py", name, role)
        seen[prefix] += 1
        risk = "low" if cc < 10 else "medium" if cc < 20 else "high"
        result[(*prefix, seen[prefix])] = review.Function("app.py", name, line, risk, cc, 0, 0)
    return result


def changes(before, after, *moves):
    pairs = [(("app.py", old), ("app.py", new)) for old, new in moves]
    aligned = review.align_baseline(after, before, review.Alignment({}, pairs))
    return [
        (fn.name, old.cc if old else None, fn.cc) for fn, old in review.candidates(after, aligned)
    ]


class DispatchMoveTests(unittest.TestCase):
    def test_missing_marker_cannot_be_inferred_from_the_handler_name(self):
        before = records(("read", 1, None), ("_", 24, None))
        after = records(("load", 1, None), ("_", 21, "load:str"))
        self.assertEqual(changes(before, after, ("read", "load")), [("_", None, 21)])

    def test_dispatcher_handoff_is_simultaneous_and_preserves_real_increase(self):
        before = records(
            ("current", 1, None),
            ("preview", 1, None),
            ("_", 24, "current:str"),
            ("_", 20, "preview:str"),
        )
        after = records(
            ("legacy", 1, None),
            ("current", 1, None),
            ("_", 21, "current:str"),
            ("_", 1, "legacy:str"),
        )
        moves = (("current", "legacy"), ("preview", "current"))
        for order in (moves, moves[::-1]):
            self.assertEqual(changes(before, after, *order), [("_", 20, 21)])

    def test_renamed_method_does_not_relabel_other_classes_or_module(self):
        unchanged = [
            ("render", 1, None),
            ("_", 16, "render:str"),
            ("_.normalize", 15, "render:str"),
            ("Other.render", 1, None),
            ("Other._", 17, "render:str"),
        ]
        before = records(
            *unchanged,
            ("View.render", 1, None),
            ("View._", 20, "render:str"),
            ("View._.normalize", 12, "render:str"),
            ("View._", 25, "render:int"),
        )
        after = records(
            *unchanged,
            ("View.draw", 1, None),
            ("View._", 19, "draw:int"),
            ("View._", 20, "draw:str"),
            ("View._.normalize", 13, "draw:str"),
        )
        self.assertEqual(
            changes(before, after, ("View.render", "View.draw")),
            [("View._.normalize", 12, 13)],
        )

    def test_removed_registration_cannot_claim_a_new_handler_under_reused_owner(self):
        before = records(
            ("current", 1, None),
            ("preview", 1, None),
            ("_", 29, "current:bytes"),
            ("_", 20, "preview:pkg.Event"),
        )
        after = records(
            ("legacy", 1, None),
            ("current", 1, None),
            ("_", 21, "current:bytes"),
            ("_", 20, "current:pkg.Event"),
        )
        self.assertEqual(
            changes(before, after, ("current", "legacy"), ("preview", "current")),
            [("_", None, 21)],
        )

    def test_only_same_handler_and_type_can_match(self):
        before = records(
            ("read", 1, None),
            ("text", 22, "read:str"),
            ("parse", 22, "read:models.X"),
            ("_", 22, "read:int"),
            ("_.check", 17, "read:int"),
        )
        after = records(
            ("load", 1, None),
            ("text", 22, "load:str"),
            ("parse", 22, "load:other.X"),
            ("number", 22, "load:int"),
            ("number.check", 17, "load:int"),
        )
        self.assertCountEqual(
            changes(before, after, ("read", "load")),
            [("parse", None, 22), ("number", None, 22), ("number.check", None, 17)],
        )

    def test_duplicate_handler_and_conflicting_explicit_moves_are_rejected(self):
        handler = ("_", 22, "read:str")
        before = records(("read", 1, None), handler)
        after = records(("load", 1, None), ("_", 22, "load:str"))
        duplicate = records(("read", 1, None), handler, handler)
        for left, right, move in [
            (duplicate, after, ("read", "load")),
            (after, duplicate, ("load", "read")),
        ]:
            with self.assertRaisesRegex(ValueError, "--move-function"):
                changes(left, right, move)
        with self.assertRaisesRegex(ValueError, "--move-function"):
            changes(before, after, ("read", "load"), ("_", "_"))

    def test_ambiguous_registration_scope_is_rejected(self):
        # The same prefix identifies a module handler and a possible class.
        before = records(
            ("read", 1, None),
            ("Box", 12, "read:str"),
            ("Box.read", 1, None),
            ("Box.parse", 22, "read:str"),
        )
        after = records(("load", 1, None), ("Box", 12, "load:str"))
        with self.assertRaisesRegex(ValueError, "--move-function"):
            changes(before, after, ("read", "load"))

    def test_module_helpers_and_class_handlers_cannot_silently_exchange_roles(self):
        # Old Box.parse is a method, new Box.parse is a local function of Box.
        before = records(
            ("read", 1, None),
            ("preview", 1, None),
            ("Box.read", 1, None),
            ("Box.parse", 24, "read:str"),
        )
        after = records(
            ("legacy", 1, None),
            ("read", 1, None),
            ("Box", 1, "read:str"),
            ("Box.parse", 21, "read:str"),
        )
        with self.assertRaisesRegex(ValueError, "--move-function"):
            changes(before, after, ("read", "legacy"), ("preview", "read"))

    def test_class_move_preserves_handler_scope_but_conversion_to_method_is_rejected(self):
        before = records(("File.read", 1, None), ("File._", 20, "read:bytes"))
        after = records(("Stream.load", 1, None), ("Stream._", 21, "load:bytes"))
        self.assertEqual(
            changes(before, after, ("File.read", "Stream.load")), [("Stream._", 20, 21)]
        )
        module = records(("read", 1, None), ("_", 20, "read:bytes"))
        with self.assertRaisesRegex(ValueError, "--move-function"):
            changes(module, after, ("read", "Stream.load"))

    def test_handler_moves_cannot_override_a_dispatcher_swap(self):
        before = records(("read", 1, None), ("load", 1, None), ("text", 21, "read:str"))
        after = records(("read", 1, None), ("load", 1, None), ("parse", 18, "read:str"))
        with self.assertRaisesRegex(ValueError, "--move-function"):
            changes(before, after, ("read", "load"), ("load", "read"), ("text", "parse"))
