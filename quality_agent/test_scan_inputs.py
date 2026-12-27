"""Check declared scan roots independently of functions that survived filtering."""

import hashlib
import io
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import review
    from .test_review import function
    from .test_thresholds import report
else:
    import review
    from test_review import function
    from test_thresholds import report


def digest(path):
    return hashlib.sha256(path.encode("utf-8")).hexdigest()


def manifest(dirs=(), files=(), anchor=".", aliases=()):
    result = {
        "version": 1,
        "anchor": digest(anchor),
        "directories": sorted(map(digest, dirs)),
        "files": sorted(map(digest, files)),
    }
    if aliases:
        result["file_aliases"] = {digest(key): digest(value) for key, value in aliases}
    return result


def scan(inputs, *paths):
    return report(*(function("fee", path=p) for p in paths), scan_inputs=inputs)


class InputTests(unittest.TestCase):
    def run_cli(self, old, new, *args, rejected=False):
        files = {"before": old, "after": new}
        with (
            patch.object(Path, "read_bytes", lambda path: files[path.name]),
            redirect_stdout(io.StringIO()) as out,
            redirect_stderr(io.StringIO()) as error,
        ):
            argv = ["--report", "after", "--baseline", "before", *args]
            if rejected:
                with self.assertRaises(SystemExit) as exc:
                    review.main(argv)
                self.assertEqual(exc.exception.code, 2)
                self.assertEqual(out.getvalue(), "")
                self.assertNotIn(digest("."), error.getvalue())
                self.assertIn("扫描入口", error.getvalue())
            else:
                review.main(argv)
                self.assertIn("共 0 个", out.getvalue())
                self.assertEqual(error.getvalue(), "")

    def test_scope_drift_even_with_no_reported_functions(self):
        for change in (
            manifest(["src"]),
            manifest(["."], anchor="project"),
            manifest([".", "lib"]),
            manifest(["."], ["hidden.py"]),
            manifest(files=["app.py"]),
        ):
            with self.subTest(change=change):
                self.run_cli(scan(manifest(["."])), scan(change), rejected=True)

    def test_directory_deletion_and_missing_historical_inputs(self):
        current = scan(manifest(["src"]))
        old = scan(manifest(["src"]), "src/dropped.py")
        self.run_cli(old, current)
        self.run_cli(report(), current)
        self.run_cli(old, report())

    def test_explicit_rename_with_internal_directory_changes(self):
        old = scan(manifest(["src"], ["旧文件.py"]), "旧文件.py", "src/f.py")
        new = scan(manifest(["src"], ["新文件.py"]), "新文件.py", "src/g.py")
        self.run_cli(
            old,
            new,
            "--rename",
            "./旧文件.py",
            "新文件.py",
            "--rename",
            "src/f.py",
            "src/g.py",
        )
        self.run_cli(old, new, rejected=True)

    def test_shrink_and_entry_kind_changes_cannot_hide_behind_rename(self):
        old = scan(manifest(["src"], ["a.py", "z.py"]), "a.py")
        for target in (
            manifest(["src"], ["b.py"]),
            manifest(["lib"], ["b.py", "z.py"]),
            manifest(["src"], ["c.py", "z.py"]),
        ):
            self.run_cli(old, scan(target, "b.py"), "--rename", "a.py", "b.py", rejected=True)
        # A directory-only file cannot replace a separately selected file.
        self.run_cli(
            scan(manifest(["src"]), "src/a.py"),
            scan(manifest(["src"], ["b.py"]), "b.py"),
            "--rename",
            "src/a.py",
            "b.py",
            rejected=True,
        )

    def test_alias_precedence_exactly_one_hop_and_multiple_spellings(self):
        before = manifest(
            files=["a.py", "old/a.py"],
            aliases=[
                ("old/a.py", "a.py"),
                ("old/old/a.py", "old/a.py"),
                ("/tmp/old/a.py", "a.py"),
            ],
        )
        after = manifest(files=["b.py", "old/a.py"], aliases=[("new/b.py", "b.py")])
        self.run_cli(
            scan(before, "old/a.py"),
            scan(after, "new/b.py"),
            "--rename",
            "old/a.py",
            "new/b.py",
        )
        self.run_cli(
            scan(before, "/tmp/old/a.py"),
            scan(after, "new/b.py"),
            "--rename",
            "/tmp/old/a.py",
            "new/b.py",
        )
        changed = manifest(files=["a.py", "b.py"], aliases=[("new/b.py", "b.py")])
        self.run_cli(
            scan(before, "old/old/a.py"),
            scan(changed, "new/b.py"),
            "--rename",
            "old/old/a.py",
            "new/b.py",
        )

    def test_aliases_do_not_change_scope_or_imply_suffix_matching(self):
        old = scan(manifest(files=["a.py"], aliases=[("one/a.py", "a.py")]))
        new = scan(manifest(files=["a.py"], aliases=[("two/a.py", "a.py")]))
        self.run_cli(old, new)
        self.run_cli(
            scan(manifest(files=["a.py"]), "other/a.py"),
            scan(manifest(files=["b.py"]), "other/b.py"),
            "--rename",
            "other/a.py",
            "other/b.py",
            rejected=True,
        )

    def test_reject_invalid_input_even_without_a_baseline(self):
        good = manifest(["."], ["helper.py"])
        invalid = [None, [], {}, manifest(), manifest(["src"], ["src"])]
        for key in good:
            invalid.append({k: v for k, v in good.items() if k != key})
        for version in [True, 1.0, 2, "1"]:
            invalid.append(dict(good, version=version))
        for bad in [
            False,
            None,
            1,
            [],
            "X" * 64,
            "F" * 64,
            "0" * 63,
            "1" * 65,
            "0" * 63 + "\n",
        ]:
            invalid.extend(
                [
                    dict(good, anchor=bad),
                    dict(good, files=[bad]),
                    dict(good, directories=[bad]),
                ]
            )
        for bad in [None, "bad", [digest(".")] * 2, ["f" * 64, "a" * 64]]:
            invalid.append(dict(good, directories=bad))
        for bad in [
            None,
            [],
            {"bad": digest("helper.py")},
            {digest("x"): []},
            {digest("x"): digest("stray.py")},
            {digest("helper.py"): digest("helper.py")},
        ]:
            invalid.append(dict(good, file_aliases=bad))
        for value in invalid:
            with (
                self.subTest(value=value),
                self.assertRaisesRegex(review.ReportError, "scan_inputs"),
            ):
                review.parse_report(scan(value))
        self.run_cli(report(), scan(None), rejected=True)

    def test_swaps_are_simultaneous_and_an_unmapped_input_cannot_be_overwritten(self):
        entries = manifest(files=["a.py", "b.py"])
        same = scan(entries, "a.py", "b.py")
        self.run_cli(same, same, "--rename", "a.py", "b.py", "--rename", "b.py", "a.py")
        # No function row for the other selected file on either side.
        new = manifest(files=["b.py", "c.py"])
        self.run_cli(
            scan(entries, "a.py"), scan(new, "b.py"), "--rename", "a.py", "b.py", rejected=True
        )

    def test_aliases_must_not_split_one_selected_file(self):
        old = manifest(files=["a.py", "b.py"], aliases=[("repo/a.py", "a.py")])
        new = manifest(files=["b.py", "c.py"])
        self.run_cli(
            scan(old, "a.py", "repo/a.py"),
            scan(new, "b.py", "c.py"),
            "--rename",
            "a.py",
            "b.py",
            "--rename",
            "repo/a.py",
            "c.py",
            rejected=True,
        )

    def test_explicit_mapping_preserves_a_real_increase(self):
        old = manifest(files=["app.py"], aliases=[("repo/app.py", "app.py")])
        new = manifest(files=["next.py"], aliases=[("repo/next.py", "next.py")])
        baseline = review.parse_report(
            report(function("fee", 19, path="repo/app.py"), scan_inputs=old)
        )
        current = review.parse_report(
            report(function("fee", 20, path="repo/next.py"), scan_inputs=new)
        )
        out = review.review(current, baseline, renames=[("repo/app.py", "repo/next.py")])
        self.assertIn("19 → 20", out)

    def test_a_directory_match_cannot_impersonate_a_shadowed_entry(self):
        old = manifest(["."], ["pkg/a.py"], aliases=[("pkg/pkg/a.py", "pkg/a.py")])
        new = manifest(["."], ["pkg/b.py"], aliases=[("pkg/pkg/b.py", "pkg/b.py")])
        self.run_cli(
            scan(old, "pkg/a.py"),
            scan(new, "pkg/b.py"),
            "--rename",
            "pkg/a.py",
            "pkg/b.py",
            rejected=True,
        )
        self.run_cli(
            scan(old, "pkg/a.py"), scan(old, "pkg/b.py"), "--rename", "pkg/a.py", "pkg/b.py"
        )
        self.run_cli(
            scan(old, "pkg/pkg/a.py"),
            scan(new, "pkg/pkg/b.py"),
            "--rename",
            "pkg/pkg/a.py",
            "pkg/pkg/b.py",
        )
        self.run_cli(
            scan(old, "pkg/a.py"),
            scan(new, "pkg/pkg/b.py"),
            "--rename",
            "pkg/a.py",
            "pkg/pkg/b.py",
            rejected=True,
        )

    def test_relative_and_absolute_aliases_for_one_entry(self):
        old = manifest(files=["f.py"], aliases=[("root/f.py", "f.py"), ("/tmp/root/f.py", "f.py")])
        new = manifest(files=["g.py"], aliases=[("root/g.py", "g.py"), ("/tmp/root/g.py", "g.py")])
        for a, b in (("root/f.py", "root/g.py"), ("/tmp/root/f.py", "/tmp/root/g.py")):
            self.run_cli(scan(old, a), scan(new, b), "--rename", a, b)
        self.run_cli(
            scan(old, "f.py"), scan(new, "g.py"), "--rename", "f.py", "g.py", rejected=True
        )

    def test_rename_iterator_aligns_functions_after_checking_inputs(self):
        old = review.parse_report(scan(manifest(files=["f.py"]), "f.py"))
        new = review.parse_report(scan(manifest(files=["g.py"]), "g.py"))
        result = review.review(new, old, renames=iter([("f.py", "g.py")]))
        self.assertIn("共 0 个", result)
