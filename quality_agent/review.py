"""Read-only, local Python quality review for pyscn analyze (schema 2)."""

import argparse
import functools
import json
import ntpath
import os
import posixpath
import shutil
import subprocess
import sys
from collections import Counter
from dataclasses import asdict, dataclass
from pathlib import Path

PATH_STYLES = ("native", "posix", "windows")


@dataclass(frozen=True)
class DirectoryReport:
    """A live report source, sharing one absolute scanner path across both roots."""

    root: Path
    executable: str
    side: str

    def is_dir(self):
        return self.root.is_dir()

    def read_bytes(self):
        try:
            return scan(self)
        except (OSError, ValueError, RecursionError) as exc:
            raise ReportError(f"{self.side}目录扫描失败，{exc}") from exc


def directory_reports(before, after):
    for side, directory in (("基线", before), ("当前", after)):
        if not directory.is_dir():
            raise ReportError(f"{side}目录不存在或不可用，{directory}")
    # Relative PATH entries would otherwise resolve inside each subprocess cwd.
    scanner = shutil.which("pyscn")
    if not scanner:
        raise ReportError("未找到 pyscn，请将它加入 PATH 后再扫描两个目录")
    # Keep parent steps after symlinks to reach the installation found by which.
    executable = str(Path(scanner).absolute())
    return DirectoryReport(before, executable, "基线"), DirectoryReport(after, executable, "当前")


def reviewed_move(row, index):
    if (
        not isinstance(row, list)
        or len(row) != 5
        or row[0] != "--move-function"
        or not all(isinstance(s, str) and s.strip() and s.isprintable() for s in row[1:])
    ):
        raise ValueError(f"第 {index} 项应为 --move-function 和四个有效字符串")
    # Only the four fields are data. Never reinterpret them as CLI switches.
    return row[1:]


def read_moves(filename):
    """Read one explicitly supplied list of reviewed hint arrays."""
    path = Path(filename)
    limit = 1024 * 1024
    try:
        if not path.is_file():
            raise ValueError("找不到常规文件")
        with path.open("rb") as stream:
            raw = stream.read(limit + 1)
        if len(raw) > limit:
            raise ValueError("文件超过 1 MiB")
        rows = json.loads(raw.decode("utf-8"))
        if not isinstance(rows, list) or not rows:
            raise ValueError("需要非空 JSON 数组")
        return [reviewed_move(row, i) for i, row in enumerate(rows, 1)]
    except (OSError, ValueError, RecursionError) as exc:
        raise argparse.ArgumentTypeError(f"{path}，{exc}") from exc


def report_path(path, style):
    """Interpret separators at the source, without consulting the local filesystem."""
    if not isinstance(path, str) or not path.strip() or not path.isprintable():
        raise ValueError("文件路径不能为空或包含控制字符")
    if style == "native":
        return os.path.normpath(path)
    if style == "posix":
        return posixpath.normpath(path)
    if style == "windows":
        return ntpath.normpath(path).replace("\\", "/")
    raise ValueError(f"未知路径风格，{style}")


def record_path(original, path_style, sources):
    path = report_path(original, path_style)
    previous = sources.setdefault(path, original)
    # A leading ./ is harmless on both platforms. Distinct POSIX spellings
    # must not become occurrences of one file when interpreting Windows paths.
    if previous != original and posixpath.normpath(previous) != posixpath.normpath(original):
        raise ReportError(f"路径冲突，{previous!r} 和 {original!r} 均指向 {path!r}")
    return path


@dataclass(frozen=True)
class Function:
    path: str
    name: str
    line: int
    risk: str
    cc: int
    cognitive: int
    depth: int

    @property
    def metrics(self):
        return self.cc, self.cognitive, self.depth

    def priority(self):
        return (
            self.risk != "high",
            -self.cc,
            -self.cognitive,
            -self.depth,
            self.path,
            self.line,
            self.name,
        )

    def advice(self):
        if self.depth >= 4:
            return "先给最深的分支补测试，再用提前返回减少嵌套。"
        if self.cognitive > self.cc:
            return "把复合判断提取为有业务含义的谓词，保留原有的短路顺序。"
        return "用参数化测试覆盖各分支，再把独立的处理步骤拆成小函数。"


def parse_function(row):
    metrics = row["metrics"]
    path, name = row["file_path"], row["name"]
    if not all(isinstance(s, str) and s.strip() and s.isprintable() for s in (path, name)):
        raise ValueError("函数名或文件路径无效")
    values = (metrics["complexity"], metrics["cognitive_complexity"], metrics["nesting_depth"])
    line, risk = row["start_line"], row["risk_level"]
    if type(line) is not int or line < 1 or risk not in ("low", "medium", "high"):
        raise ValueError("函数行号或风险等级无效")
    if any(type(v) is not int or v < 0 for v in values):
        raise ValueError("复杂度指标必须是非负整数")
    return Function(path, name, line, risk, *values)


class ReportError(ValueError):
    """The input is not a complete pyscn complexity report."""


def function_rows(data):
    if not isinstance(data, dict) or data.get("schema_version") != 2:
        raise ReportError("需要 pyscn analyze 的 schema_version 2 报告")
    section = data.get("complexity")
    if not isinstance(section, dict):
        raise ReportError("报告缺少 complexity，请用 --select complexity 重新生成")
    summary = section.get("summary", {})
    if not isinstance(summary, dict):
        raise ReportError("complexity.summary 必须是对象")
    if any(
        (
            data.get("failures"),
            data.get("diagnostics"),
            section.get("errors"),
            section.get("failures"),
            summary.get("skipped_files"),
        )
    ):
        raise ReportError("分析未完成，请检查 pyscn 报告中的错误和跳过的文件")
    rows = section.get("functions")
    if not isinstance(rows, list):
        raise ReportError("报告缺少有效的 complexity.functions 数组")
    return rows


def read_report(raw, *, path_style, matched, side=None):
    try:
        return read_matched_report(raw, path_style=path_style, matched=matched)
    except (ValueError, RecursionError) as exc:
        if side:
            raise ReportError(f"{side}报告无效，{exc}") from exc
        raise


def read_matched_report(raw, *, path_style, matched):
    # An older reader may see roles in a newer report without indexing them.
    marked = set() if matched else None
    records = parse_report(raw, path_style=path_style, marked=marked)
    if marked and marked & matched and any(len(key) == 3 for key in records):
        raise ReportError("--match-definition 需要支持该定义角色的报告读取器")
    return records


def parse_report(raw, *, path_style="native", marked=None):
    sources = {}
    functions = []
    for i, row in enumerate(function_rows(json.loads(raw))):
        try:
            if isinstance(row, dict) and "file_path" in row:
                row["file_path"] = record_path(row["file_path"], path_style, sources)
                if marked is not None and (
                    row.get("is_overload", False) is not False
                    or "dispatch_key" in row
                    or "property_role" in row
                ):
                    marked.add((row["file_path"], row.get("name")))
            if row["scope_kind"] in ("module", "class"):
                continue
            if row["scope_kind"] != "function":
                raise ReportError("未知作用域")
            functions.append(parse_function(row))
        except (KeyError, TypeError, ValueError) as exc:
            raise ReportError(f"complexity.functions[{i}] 格式错误，{exc}") from exc

    # Match repeated definitions by occurrence in the source, not by report
    # order (which can change with complexity) or by absolute line number.
    seen = Counter()
    result = {}
    for fn in sorted(functions, key=lambda f: f.line):
        seen[fn.path, fn.name] += 1
        result[fn.path, fn.name, seen[fn.path, fn.name]] = fn
    return result


@dataclass(frozen=True)
class Renames:
    pairs: list
    source_style: str = "native"
    target_style: str = "native"
    moves: tuple = ()
    definitions: tuple = ()


@dataclass(frozen=True)
class Alignment:
    files: dict
    functions: list
    definitions: tuple = ()


def rename_map(pairs):
    paths = pairs if isinstance(pairs, Renames) else Renames(pairs)
    mapping = {}
    targets = set()
    for source, target in paths.pairs:
        if not all(p.strip() and p.isprintable() for p in (source, target)):
            raise ValueError("--rename 路径不能为空或包含控制字符")
        old = report_path(source, paths.source_style)
        new = report_path(target, paths.target_style)
        if old == new:
            raise ValueError(f"--rename 新旧路径相同，{old}")
        if old in mapping or new in targets:
            raise ValueError("--rename 必须一一对应，旧路径和新路径各自不能重复")
        mapping[old] = new
        targets.add(new)
    moves = []
    for source, old_name, target, new_name in paths.moves:
        if not all(s.strip() and s.isprintable() for s in (source, old_name, target, new_name)):
            raise ValueError("--move-function 路径和限定名不能为空或包含控制字符")
        old = report_path(source, paths.source_style), old_name
        new = report_path(target, paths.target_style), new_name
        moves.append((old, new))
    definitions = []
    for source, name, old_line, new_line in paths.definitions:
        if not all(n.isascii() and n.isdecimal() and int(n) > 0 for n in (old_line, new_line)):
            raise ValueError("--match-definition 行号必须为正整数")
        path = report_path(source, paths.source_style)
        definitions.append((path, name, int(old_line), int(new_line)))
    return Alignment(mapping, moves, tuple(definitions))


def prepare_alignment(parser, args, before, after):
    if args.explain_moves and not args.move_function:
        parser.error("--explain-moves 需要显式指定 --moves-file 或 --move-function")
    if args.rename or args.move_function or args.match_definition:
        args.rename = Renames(
            args.rename or [],
            before,
            after,
            tuple(args.move_function or ()),
            tuple(args.match_definition or ()),
        )
    try:
        return rename_map(args.rename or ())
    except ValueError as exc:
        parser.error(str(exc))


def mapped_locations(records, endpoints):
    # Keep only requested endpoints, even when comparing very large reports.
    wanted = set(endpoints)
    return {(fn.path, fn.name): fn for fn in records.values() if (fn.path, fn.name) in wanted}


def emit_evidence(args, baseline, current, plan):
    """Use the same validated records, including moves outside the ranked findings."""
    if args.explain_moves:
        # align_functions has checked that every requested endpoint is unique.
        old = mapped_locations(baseline, (source for source, _ in plan.functions))
        new = mapped_locations(current, (target for _, target in plan.functions))
        moves = [
            {"before": asdict(old[source]), "after": asdict(new[target])}
            for source, target in plan.functions
        ]
        print(json.dumps({"reviewed_moves": moves}, ensure_ascii=False), file=sys.stderr)
    if args.suggest_renames:
        if __package__:
            from .rename_hints import suggest_renames
        else:
            from rename_hints import suggest_renames
        suggest_renames(args.baseline_dir, args.directory, baseline, current, plan)


def dispatch_keys(records):
    # Without roles the key is (path, name, occurrence). A role-aware
    # reader inserts (is_overload, dispatch_key, property_role) before it.
    for key in records:
        if len(key) == 4:
            _, _, (_, dispatch, _), _ = key
            if dispatch is not None:
                yield key


def dispatch_moves(records, owners):
    """Relabel registrations and their local helpers, never unmarked definitions."""
    handlers = list(dispatch_keys(records))
    if not handlers:
        return {}
    names = {key[:2] for key in records}
    roots = {
        (path, name, dispatch) for path, name, (_, dispatch, _), _ in handlers if "." not in name
    }
    moves = {}
    for key in handlers:
        path, name, (overload, dispatch, accessor), occurrence = key
        owner, argument = dispatch.split(":", 1)
        root, dot, tail = name.partition(".")
        module = path, owner
        method = path, f"{root}.{owner}"
        if module not in owners and (not dot or method not in owners):
            continue
        # A module-level handler and its helpers carry the same dispatch key.
        # A method instead has a class prefix, absent from the dispatch key.
        at_module = (path, root, dispatch) in roots
        if dot and at_module and method in names:
            raise ValueError(f"--move-function 分派器作用域不明确，{path} {name}")
        source = module if at_module else method
        if source not in owners:
            continue
        target_path, target_name = owners[source]
        scope, _, new_owner = target_name.rpartition(".")
        if source[1].count(".") != target_name.count(".") or occurrence != 1:
            raise ValueError(f"--move-function 分派作用域不兼容或注册重复，{path} {name}")
        target_role = overload, f"{new_owner}:{argument}", accessor
        target_handler = name if at_module else f"{scope}.{tail}"
        moves[key] = target_path, target_handler, target_role, occurrence
    return moves


def align_dispatch(current, baseline, mapping):
    owners = {old[:2]: new[:2] for old, new in mapping.items()}
    before = dispatch_moves(baseline, owners)
    after = dispatch_moves(current, {new: old for old, new in owners.items()})
    if before.keys() & mapping.keys() or after.keys() & set(mapping.values()):
        raise ValueError("--move-function 分派器与注册处理函数的映射冲突")
    if (after.keys() & baseline.keys()) - before.keys():
        raise ValueError("--move-function 分派处理函数与未映射定义冲突")
    for source, target in before.items():
        if target in current and after.get(target) != source:
            raise ValueError("--move-function 分派处理函数的作用域冲突")
    # Relabel removed registrations as well: a new dispatcher may reuse the
    # old name without inheriting any of the old handler's baseline metrics.
    mapping.update(before)
    aligned = {mapping.get(key, key): fn for key, fn in baseline.items()}
    if len(aligned) != len(baseline):
        raise ValueError("--move-function 多个定义映射到同一分派处理函数")
    return aligned


def align_baseline(current, baseline, alignment):
    if alignment.files:
        baseline = align_files(current, baseline, alignment.files)
    aligned = baseline
    if alignment.functions:
        aligned = align_functions(current, baseline, alignment.functions)
    if alignment.definitions:
        aligned = align_definitions(current, baseline, aligned, alignment.definitions)
    return aligned


def definition_lines(records):
    """Index original locations, keeping ambiguous lines unusable."""
    lines = {}
    for key, fn in records.items():
        line = fn.path, fn.name, fn.line
        lines[line] = None if line in lines else key
    return lines


def align_definitions(current, baseline, aligned, definitions):
    """Match selected occurrences without reusing the remaining ordinals."""
    before, after = definition_lines(baseline), definition_lines(current)
    repeated = {k[:-1] for records in (baseline, current) for k in records if k[-1] > 1}
    pairs, used = {}, set()
    for path, name, old_line, new_line in definitions:
        source = before.get((path, name, old_line))
        # The baseline key already reflects --rename, the stored location does not.
        target = source and after.get((source[0], name, new_line))
        if not source or not target:
            raise ValueError(
                f"--match-definition 行号未唯一定位定义，{path} {name} {old_line} → {new_line}"
            )
        # All components except the occurrence (including any role) must agree.
        if source[:-1] != target[:-1] or source[:-1] not in repeated:
            raise ValueError(f"--match-definition 需要同一角色的重名定义，{path} {name}")
        if source in used or target in pairs:
            raise ValueError(f"--match-definition 不能重复使用定义，{path} {name}")
        used.add(source)
        pairs[target] = baseline[source]

    groups = {key[:-1] for key in used}
    parents = {key[:2] for key in used}
    for key in baseline.keys() | aligned.keys():
        if key[:-1] in groups and aligned.get(key) is not baseline.get(key):
            raise ValueError(f"--match-definition 与 --move-function 冲突，{key[0]} {key[1]}")

    # Child ordinals are independent of their parents. Never infer a local
    # function's identity from the position of a matched parent.
    for key, fn in aligned.items():
        if key[:-1] in groups:
            continue
        path, name = key[:2]
        parent = name.rpartition(".")[0]
        while parent and (path, parent) not in parents:
            parent = parent.rpartition(".")[0]
        if not parent or baseline.get(key) is not fn:
            pairs[key] = fn
    return pairs


def align_functions(current, baseline, functions):
    # Resolve the old endpoint in the original report, but check collisions
    # in the namespace after file renames. Match a definition only once.
    original, previous, present = {}, {}, {}
    for key, fn in baseline.items():
        original.setdefault((fn.path, fn.name), []).append(key)
        previous.setdefault(key[:2], set()).add(key)
    for key in current:
        present.setdefault(key[:2], set()).add(key)
    mapping, targets = {}, set()
    for old, new in functions:
        if len(original.get(old, ())) != 1 or len(present.get(new, ())) != 1:
            raise ValueError(f"--move-function 两端必须各有且仅有一个定义，{old} → {new}")
        (source,) = original[old]
        (target,) = present[new]
        if source[:2] == target[:2] or source in mapping or target in targets:
            raise ValueError(f"--move-function 映射重复或位置未变，{old} → {new}")
        if source[2:] != target[2:]:
            raise ValueError(f"--move-function 定义角色不一致，{old} → {new}")
        mapping[source] = target
        targets.add(target)

    # Swaps and chains must be complete. Otherwise a moved definition could
    # hide a different function that still owns its source or destination.
    for source, target in mapping.items():
        if (
            previous.get(target[:2], set()) - mapping.keys()
            or present.get(source[:2], set()) - targets
        ):
            raise ValueError(f"--move-function 与未映射函数冲突，{source[:2]} → {target[:2]}")
    # A reused parent name does not imply that its same-named local helper
    # stayed put. Do not silently compare helpers from different parents.
    moved = {key[:2] for key in mapping.keys() | targets}
    for key in baseline.keys() & current.keys():
        if key in mapping or key in targets:
            continue
        path, name = key[:2]
        parent = name.rpartition(".")[0]
        while parent:
            if (path, parent) in moved:
                raise ValueError(
                    f"--move-function 外层名称已复用，请明确映射局部函数 {path} {name}"
                )
            parent = parent.rpartition(".")[0]
    return align_dispatch(current, baseline, mapping)


def align_files(current, baseline, mapping):
    # Apply all pairs simultaneously: a swap is valid, an implicit collision
    # with an unmapped file is not. Keep original locations for the report.
    before = {fn.path for fn in baseline.values()}
    after = {fn.path for fn in current.values()}
    sources, targets = set(mapping), set(mapping.values())
    if missing := sources - before:
        raise ValueError(f"--rename 基线报告中没有该文件的函数记录，{min(missing)}")
    if missing := targets - after:
        raise ValueError(f"--rename 当前报告中没有该文件的函数记录，{min(missing)}")
    conflicts = (targets & (before - sources)) | (sources & (after - targets))
    if conflicts:
        raise ValueError(f"--rename 与未映射文件冲突，{min(conflicts)}")
    return {
        (mapping.get(path, path), name, occurrence): fn
        for (path, name, occurrence), fn in baseline.items()
    }


def candidates(current, baseline):
    ranked = []
    for key, fn in current.items():
        if fn.risk == "low":
            continue
        old = baseline.get(key) if baseline is not None else None
        if old and not any(a > b for a, b in zip(fn.metrics, old.metrics)):
            continue
        ranked.append((fn, old))
    return sorted(ranked, key=lambda pair: pair[0].priority())


def format_entry(i, fn, old, comparing):
    level = "高" if fn.risk == "high" else "中"
    label = f"{level}风险"
    values = [str(n) for n in fn.metrics]
    if old:
        label += " · 指标上升"
        values = [f"{b} → {a}" if a != b else str(a) for a, b in zip(fn.metrics, old.metrics)]
    elif comparing:
        label += " · 基线未见"
    location = f"{fn.path}:{fn.line}  {fn.name}".replace("`", "ˋ")
    origin = ""
    if old and (old.path, old.name) != (fn.path, fn.name):
        name = f"  `{old.name.replace('`', 'ˋ')}`" if old.name != fn.name else ""
        origin = f"   原位置 `{old.path.replace('`', 'ˋ')}:{old.line}`{name}。\n"
    return (
        f"{i}. **{label}**  `{location}`\n"
        f"{origin}"
        f"   圈复杂度 {values[0]}，认知复杂度 {values[1]}，嵌套深度 {values[2]}。\n"
        f"   {fn.advice()}"
    )


def review(current, baseline=None, top=5, renames=()):
    if renames:
        if baseline is None:
            raise ValueError("--rename 需要同时指定 --baseline")
        baseline = align_baseline(current, baseline, rename_map(renames))
    ranked = candidates(current, baseline)
    scope = "中高风险函数" if baseline is None else "基线未见或指标上升的中高风险函数"
    lines = [
        "# Python 代码质量评审",
        "",
        f"报告含 {len(current)} 个函数。{scope}共 {len(ranked)} 个，列出 {min(top, len(ranked))} 个。",
    ]
    for i, (fn, old) in enumerate(ranked[:top], 1):
        lines.extend(["", format_entry(i, fn, old, baseline is not None)])
    return "\n".join(lines)


def scan(directory):
    if not directory.is_dir():
        raise ValueError(f"目录不存在或不可用，{directory}")
    command = ["pyscn", "analyze", "--select", "complexity", "--json", "--output", "-", "."]
    try:
        if isinstance(directory, DirectoryReport):
            command[0], directory = directory.executable, directory.root
        return subprocess.run(
            command, cwd=directory, capture_output=True, check=True, timeout=120
        ).stdout
    except FileNotFoundError as exc:
        raise ValueError("未找到 pyscn，请将它加入 PATH 或用 --report 读取报告") from exc
    except subprocess.TimeoutExpired as exc:
        raise ValueError("pyscn 扫描超过 120 秒，可改用 --report 读取报告") from exc
    except subprocess.CalledProcessError as exc:
        details = exc.stderr.decode(errors="replace").strip()[:500]
        raise ValueError(f"pyscn 运行失败（退出码 {exc.returncode}）{details}") from exc


def main(argv=None):
    parser = argparse.ArgumentParser(description="按重构优先级评审 Python 函数复杂度")
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("directory", nargs="?", type=Path, help="使用已安装的 pyscn 扫描该目录")
    source.add_argument("--report", type=Path, help="读取已有的 pyscn analyze JSON 报告")
    reference = parser.add_mutually_exclusive_group()
    reference.add_argument("--baseline", type=Path, help="基线报告，使用相同的扫描根目录和选项")
    reference.add_argument(
        "--baseline-dir", type=Path, help="使用同一 pyscn 分别扫描基线目录和当前目录"
    )
    parser.add_argument(
        "--suggest-renames",
        action="store_true",
        help="用两个目录中的源码提示可能的函数改名，输出到标准错误，不应用映射",
    )
    parser.add_argument(
        "--report-path-style", choices=PATH_STYLES, help="当前报告中的路径风格，默认 native"
    )
    parser.add_argument(
        "--baseline-path-style", choices=PATH_STYLES, help="基线报告中的路径风格，默认 native"
    )
    parser.add_argument(
        "--match-definition",
        action="append",
        nargs=4,
        metavar=("BASE_FILE", "QUALNAME", "OLD_LINE", "NEW_LINE"),
        help="用基线文件、函数限定名和两份报告中的起始行号配对同名定义，可重复使用",
    )
    parser.add_argument(
        "--move-function",
        action="append",
        nargs=4,
        metavar=("OLD_FILE", "OLD_NAME", "NEW_FILE", "NEW_NAME"),
        help="按两份报告中的文件路径和函数限定名跟踪移动或改名，可重复使用",
    )
    parser.add_argument(
        "--explain-moves",
        action="store_true",
        help="在标准错误输出每条显式函数映射的两端位置与复杂度（JSON）",
    )
    parser.add_argument(
        "--moves-file",
        action="extend",
        dest="move_function",
        type=read_moves,
        metavar="PATH",
        help="读取人工核对的 --move-function 参数数组列表（JSON），可重复使用",
    )
    parser.add_argument(
        "--rename",
        action="append",
        nargs=2,
        metavar=("OLD", "NEW"),
        help="指定基线报告与当前报告中的文件改名路径，可重复使用",
    )
    parser.add_argument("--top", type=int, default=5, help="最多展示几条建议，默认 5")
    args = parser.parse_args(argv)
    if args.top < 1:
        parser.error("--top 必须为正整数")
    if args.baseline_dir:
        if args.report or args.report_path_style or args.baseline_path_style:
            parser.error("--baseline-dir 需要当前目录，不能同时指定报告或报告路径风格")
        try:
            args.baseline, args.report = directory_reports(args.baseline_dir, args.directory)
        except (OSError, ValueError) as exc:
            parser.error(str(exc))
    if args.suggest_renames and not args.baseline_dir:
        parser.error("--suggest-renames 需要同时指定 --baseline-dir")
    if args.rename and not args.baseline:
        parser.error("--rename 需要同时指定 --baseline 或 --baseline-dir")
    if args.report_path_style and not args.report:
        parser.error("--report-path-style 需要同时指定 --report")
    if args.baseline_path_style and not args.baseline:
        parser.error("--baseline-path-style 需要同时指定 --baseline")
    if args.move_function and not args.baseline:
        parser.error("--move-function 或 --moves-file 需要同时指定 --baseline 或 --baseline-dir")
    if args.match_definition and not args.baseline:
        parser.error("--match-definition 需要同时指定 --baseline 或 --baseline-dir")
    before = args.baseline_path_style or "native"
    after = args.report_path_style or "native"
    # Once either side requests a portable comparison, use the same output
    # separator for a native scan too, including when running on Windows.
    if (before, after) != ("native", "native"):
        native = "windows" if os.name == "nt" else "posix"
        before = native if before == "native" else before
        after = native if after == "native" else after
    plan = prepare_alignment(parser, args, before, after)
    old_names = {(path, name) for path, name, _, _ in plan.definitions}
    new_names = {(plan.files.get(path, path), name) for path, name in old_names}
    # Reuse exactly the records that passed the review, without another scan.
    reports = []

    def load(raw, *, path_style, matched, side):
        records = read_report(raw, path_style=path_style, matched=matched, side=side)
        reports.append(records)
        return records

    result = run_review(
        parser,
        args,
        functools.partial(
            load,
            path_style=before,
            matched=old_names,
            side="基线" if args.baseline_dir else None,
        ),
        functools.partial(
            load,
            path_style=after,
            matched=new_names,
            side="当前" if args.baseline_dir else None,
        ),
    )
    if args.explain_moves or args.suggest_renames:
        emit_evidence(args, *reports, plan)
    return result


def run_review(parser, args, parse_baseline, parse_report):
    try:
        baseline = parse_baseline(args.baseline.read_bytes()) if args.baseline else None
        raw = args.report.read_bytes() if args.report else scan(args.directory)
        print(review(parse_report(raw), baseline, args.top, renames=args.rename))
    except (OSError, ValueError, RecursionError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
