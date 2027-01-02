"""Inspect the explicit correspondences that passed the comparison checks."""

import io
import json
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import review
    from .test_function_moves import move
    from .test_review import function, report
else:
    import review
    from test_function_moves import move
    from test_review import function, report


class MoveEvidenceTests(unittest.TestCase):
    def invoke(self, before, after, *args):
        documents = {"a": report(*before).encode(), "b": report(*after).encode()}
        with (
            patch.object(
                Path, "read_bytes", autospec=True, side_effect=lambda p: documents[p.name]
            ) as read,
            redirect_stdout(io.StringIO()) as stdout,
            redirect_stderr(io.StringIO()) as stderr,
        ):
            status = review.main(["--baseline", "a", "--report", "b", *args])
        self.assertEqual(read.call_count, 2)
        return status, stdout.getvalue(), stderr.getvalue()

    def test_keeps_unchanged_low_and_hidden_functions_in_argument_order(self):
        old = [function("left"), function("center"), function("right", 2, risk="low")]
        new = [
            function("top", cc=28),
            function("a", line=31),
            function("b", cc=14),
            function("c", 1, risk="low"),
        ]
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory, "checked.json")
            path.write_text(json.dumps([move("right", "c")]), encoding="utf-8")
            args = [
                "--top",
                "1",
                *move("center", "b"),
                "--moves-file",
                str(path),
                *move("left", "a"),
            ]
            plain = self.invoke(old, new, *args)
            inspected = self.invoke(old, new, *args, "--explain-moves")
        self.assertEqual(plain[:2], inspected[:2])
        self.assertEqual(plain[2], "")
        self.assertIn("列出 1 个", inspected[1])
        evidence = json.loads(inspected[2])["reviewed_moves"]
        self.assertEqual([r["before"]["name"] for r in evidence], ["center", "right", "left"])
        self.assertEqual([r["after"]["cc"] for r in evidence], [14, 1, 12])
        self.assertEqual(evidence[1]["after"]["risk"], "low")
        self.assertEqual(
            evidence[2]["after"],
            {
                "path": "src/app.py",
                "name": "a",
                "line": 31,
                "risk": "high",
                "cc": 12,
                "cognitive": 10,
                "depth": 2,
            },
        )

    def test_source_locations_survive_path_translation_and_file_rename(self):
        old = [function("旧名", path=r"src\old.py", line=82)]
        new = [function("新名", path="./lib/app.py", line=9)]
        _, _, text = self.invoke(
            old,
            new,
            "--baseline-path-style",
            "windows",
            "--report-path-style",
            "posix",
            "--rename",
            "src/old.py",
            "lib/app.py",
            *move("旧名", "新名", "src/old.py", "lib/app.py"),
            "--explain-moves",
        )
        (item,) = json.loads(text)["reviewed_moves"]
        self.assertEqual(item["before"]["path"], "src/old.py")
        self.assertEqual(item["after"]["path"], "lib/app.py")
        self.assertEqual(item["before"]["line"], 82)
        self.assertEqual(item["after"]["name"], "新名")

    def test_directory_evidence_precedes_separate_unconfirmed_hints(self):
        with tempfile.TemporaryDirectory() as directory:
            before, after = (Path(directory, side) for side in ("before", "after"))
            reports = []
            for root, first, second in ((before, "f", "g"), (after, "fee", "count")):
                root.mkdir()
                (root / "p.py").write_text(
                    f"def {first}(): return 1\ndef {second}(): return 2\n", encoding="utf-8"
                )
                reports.append(
                    report(
                        function(first, path="p.py", line=1), function(second, path="p.py", line=2)
                    )
                )
            with (
                patch("shutil.which", return_value="pyscn"),
                patch.object(review, "scan", side_effect=reports) as scan,
                redirect_stdout(io.StringIO()) as out,
                redirect_stderr(io.StringIO()) as err,
            ):
                review.main(
                    [
                        str(after),
                        "--baseline-dir",
                        str(before),
                        "--suggest-renames",
                        "--explain-moves",
                        *move("f", "fee", "p.py", "p.py"),
                    ]
                )
        self.assertEqual(scan.call_count, 2)
        evidence, suggestion = err.getvalue().splitlines()
        (item,) = json.loads(evidence)["reviewed_moves"]
        self.assertEqual(item["after"]["name"], "fee")
        self.assertIn(json.dumps(move("g", "count", "p.py", "p.py")), suggestion)
        self.assertIn("基线未见", out.getvalue())

    def test_no_evidence_on_missing_or_invalid_alignment(self):
        for options in ([], move("missing", "price"), move("cost", "price") * 2):
            with (
                self.subTest(options=options),
                self.assertRaises(SystemExit) as err,
                redirect_stdout(io.StringIO()) as out,
                redirect_stderr(io.StringIO()) as diagnostic,
                patch.object(
                    Path,
                    "read_bytes",
                    side_effect=[
                        report(function("cost")).encode(),
                        report(function("price")).encode(),
                    ],
                ),
            ):
                review.main(["--baseline", "a", "--report", "b", "--explain-moves", *options])
            self.assertEqual(err.exception.code, 2)
            self.assertEqual(out.getvalue(), "")
            self.assertNotIn("reviewed_moves", diagnostic.getvalue())
