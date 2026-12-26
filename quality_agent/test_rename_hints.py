"""Exercise rename evidence through the paired directory command."""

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


class RenameHintsTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.before, self.after = (Path(tmp.name, side) for side in ("base", "current"))
        self.before.mkdir()
        self.after.mkdir()
        self.args = [str(self.after), "--baseline-dir", str(self.before)]
        self.old = function("cost", path="app.py", line=1)
        self.new = function("price", path="app.py", line=2)
        self.raw = "def cost(n):\n    return 0 if n < 0 else n + 1\n"
        self.renamed = "\n" + self.raw.replace("cost", "price")

    def invoke(self, before, after, *options):
        stdout, stderr = io.StringIO(), io.StringIO()
        with (
            patch("shutil.which", return_value="pyscn"),
            patch.object(review, "scan", side_effect=[report(*before), report(*after)]) as scan,
            redirect_stdout(stdout),
            redirect_stderr(stderr),
        ):
            status = review.main([*self.args, *options])
        self.assertEqual(scan.call_count, 2)
        return status, stdout.getvalue(), stderr.getvalue()

    def write(self, old, new):
        (self.before / self.old["file_path"]).write_text(old, encoding="utf-8")
        (self.after / self.new["file_path"]).write_text(new, encoding="utf-8")

    def test_same_review_until_user_confirms_suggestion(self):
        self.write(self.raw, self.renamed.replace("+ 1", "+1  # format"))
        old, new = [self.old], [self.new]
        plain = self.invoke(old, new)
        hinted = self.invoke(old, new, "--suggest-renames")
        self.assertEqual(plain[:2], hinted[:2])
        self.assertIn("基线未见", hinted[1].split("1. **")[-1])
        self.assertEqual(plain[2], "")
        self.assertIn("app.py:1 → app.py:2", hinted[2])
        argv = json.loads(hinted[2][hinted[2].index("[") :])
        self.assertEqual(argv, ["--move-function", "app.py", "cost", "app.py", "price"])
        _, text, hints = self.invoke(old, new, "--suggest-renames", *argv)
        self.assertIn("共 0 个", text)
        self.assertEqual(hints, "")

    def test_file_move_and_async_method(self):
        self.old.update(file_path="old file.py", name="Cart.cost", start_line=2)
        self.new.update(name="Cart.price", start_line=2)
        code = "class Cart:\n    async def cost(self, n): return 0 if n < 0 else n + 1\n"
        self.write(code, code.replace("cost", "price"))
        args = "--suggest-renames", "--rename", "old file.py", "app.py"
        _, _, hints = self.invoke([self.old], [self.new], *args)
        self.assertIn(
            '["--move-function", "old file.py", "Cart.cost", "app.py", "Cart.price"]', hints
        )

    def test_method_changes_owner_context(self):
        self.old.update(name="Cart.cost", start_line=3)
        self.new.update(name="Cart.price", start_line=3)
        old = "@register\nclass Cart(Base):\n    def cost(self, n): return 0 if n < 0 else n + 1\n"
        new = old.replace("cost", "price")
        for source in (new.replace("@register", "@other"), new.replace("Base", "Changed")):
            with self.subTest(source=source):
                self.write(old, source)
                self.assertEqual(self.invoke([self.old], [self.new], "--suggest-renames")[2], "")

    def test_missing_or_ambiguous_evidence(self):
        for replacement in (
            self.renamed.replace("+ 1", "- 1"),
            self.renamed.replace("price(n)", "price(n: int)"),
            self.renamed.replace("\n", "@decorated\n", 1),
            self.renamed + self.raw,
            self.renamed + self.renamed.replace("price", "other"),
            self.renamed + self.renamed.replace("+ 1", "+ 2"),
            self.renamed + "if debug:\n    def check(n): return 0 if n < 0 else n + 1\n",
            self.renamed + "if debug:\n    def cost(n): return n\n",
            self.renamed + "cost = price\n",
            self.renamed + "if flag:\n    price = fallback\n",
            self.renamed + "from fees import default as cost\n",
            self.renamed.lstrip(),
            "def price(\n",
        ):
            with self.subTest(replacement=replacement):
                self.write(self.raw, replacement)
                self.assertEqual(self.invoke([self.old], [self.new], "--suggest-renames")[2], "")

    def test_duplicate_report_and_low_risk_are_excluded(self):
        self.write(self.raw, self.renamed)
        for rows in ([self.new, self.new], [dict(self.new, risk_level="low")]):
            self.assertEqual(self.invoke([self.old], rows, "--suggest-renames")[2], "")

    def test_no_source_or_outside_root(self):
        self.write(self.raw, self.renamed)
        (self.before / "app.py").rename(self.before.parent / "other.py")
        for path in ("app.py", "../other.py", str(self.before.parent / "other.py")):
            self.old["file_path"] = path
            options = ["--rename", path, "app.py"] if path != "app.py" else []
            result = self.invoke([self.old], [self.new], "--suggest-renames", *options)
            self.assertEqual(result[2], "")

    def test_archived_reports_have_no_corresponding_checkout(self):
        error = io.StringIO()
        with self.assertRaises(SystemExit) as exc, redirect_stderr(error):
            review.main(["--report", "a.json", "--baseline", "b.json", "--suggest-renames"])
        self.assertEqual(exc.exception.code, 2)
        self.assertIn("--baseline-dir", error.getvalue())

    def test_only_confirmed_parent_unlocks_a_second_hint(self):
        old = "def cost(arg):\n    def fee(n): return 0 if n < 0 else n + 1\n    return fee(arg)\n"
        new = "\n" + old.replace("cost", "price").replace("    def", "    # fees\n    def")
        self.write(old, new)
        before = [self.old, function("cost.fee", path="app.py", line=2)]
        after = [self.new, function("price.fee", path="app.py", line=4)]
        parent = ["--move-function", "app.py", "cost", "app.py", "price"]
        child = ["--move-function", "app.py", "cost.fee", "app.py", "price.fee"]
        _, _, hints = self.invoke(before, after, "--suggest-renames")
        self.assertNotIn("cost.fee", hints)
        self.assertIn(json.dumps(parent), hints)
        plain = self.invoke(before, after, *parent)
        hinted = self.invoke(before, after, "--suggest-renames", *parent)
        self.assertEqual(hinted[:2], plain[:2])
        self.assertIn("app.py:2 → app.py:4", hinted[2])
        self.assertIn(json.dumps(child), hinted[2])
        _, text, hints = self.invoke(before, after, "--suggest-renames", *parent, *child)
        self.assertIn("共 0 个", text)
        self.assertEqual(hints, "")

    def test_same_named_parent_moves_between_files(self):
        self.new.update(name="cost", file_path="billing.py")
        code = "def cost(x):\n    async def local(v): return v or x\n    return local(x)\n"
        self.write(code, "\n" + code)
        _, _, hints = self.invoke(
            [self.old, function("cost.local", path="app.py", line=2)],
            [self.new, function("cost.local", path="billing.py", line=3)],
            "--move-function",
            "app.py",
            "cost",
            "billing.py",
            "cost",
            "--suggest-renames",
        )
        self.assertIn(
            '["--move-function", "app.py", "cost.local", "billing.py", "cost.local"]', hints
        )

    def test_cross_file_reuse_even_when_no_functions_remain(self):
        self.new.update(file_path="billing.py")
        code = "def cost(x):\n    def fee(n): return n or x\n    return fee(x)\n"
        self.write(code, "\n" + code.replace("cost", "price"))
        for path, content in (
            (self.after / "app.py", "cost = imported\n"),
            (self.before / "billing.py", "from other import price\n"),
            (self.before / "billing.py", "def incomplete(\n"),
        ):
            with self.subTest(path=path):
                path.write_text(content, encoding="utf-8")
                _, _, hints = self.invoke(
                    [self.old, function("cost.fee", path="app.py", line=2)],
                    [self.new, function("price.fee", path="billing.py", line=3)],
                    "--move-function",
                    "app.py",
                    "cost",
                    "billing.py",
                    "price",
                    "--suggest-renames",
                )
                path.unlink()
                self.assertEqual(hints, "")

    def test_no_hint_for_ambiguous_or_changed_local_context(self):
        code = "def cost(x):\n    def fee(n): return n or x\n    return fee(x)\n"
        target = "\n" + code.replace("cost", "price")
        cases = [
            (code, target.replace("or x", "or 0")),
            (code, target.replace("price(x)", "price(x=0)")),
            (code, target.replace("return fee(x)", "return fee(1)")),
            (code, target + "cost = price\n"),
        ]
        for extra in (
            "    fee = other\n",
            "    def clone(n): return n or x\n",
            "    if cond:\n        def fee(n): return n\n",
            "    global fee\n",
            "    match x:\n        case {**fee}: pass\n",
            "    try: pass\n    except Exception as fee: pass\n",
        ):
            cases.append((code + extra, target + extra))
        for old, new in cases:
            with self.subTest(new=new):
                self.write(old, new)
                _, _, hints = self.invoke(
                    [self.old, function("cost.fee", path="app.py", line=2)],
                    [self.new, function("price.fee", path="app.py", line=3)],
                    "--move-function",
                    "app.py",
                    "cost",
                    "app.py",
                    "price",
                    "--suggest-renames",
                )
                self.assertEqual(hints, "")
