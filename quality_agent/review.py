"""Read-only, local Python quality review for pyscn analyze (schema 2)."""

import argparse
import json
import os
import subprocess
from collections import Counter
from dataclasses import asdict, dataclass
from pathlib import Path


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


def definition_role(row):
    is_overload = row.get("is_overload", False)
    if not isinstance(is_overload, bool):
        raise ReportError("is_overload 必须是布尔值")
    accessor = row.get("property_role")
    if "property_role" in row and accessor not in ("getter", "setter", "deleter"):
        raise ReportError("property_role 必须为 getter、setter 或 deleter")
    if "dispatch_key" not in row:
        return is_overload, None, accessor
    key = row["dispatch_key"]
    if not isinstance(key, str):
        raise ReportError("dispatch_key 必须是字符串")
    owner, _, argument = key.partition(":")
    if not owner.isidentifier() or not all(part.isidentifier() for part in argument.split(".")):
        raise ReportError("dispatch_key 需为分派函数名和类型名，例如 render:str")
    return is_overload, key, accessor


def check_role_coverage(current, baseline):
    """Check aligned names before comparing ordinals within each role."""

    def counts(records):
        marked, plain = Counter(), Counter()
        for path, name, role, _ in records:
            bucket = plain if role == (False, None, None) else marked
            bucket[path, name] += 1
        return marked, plain

    old_marks, old_plain = counts(baseline)
    new_marks, new_plain = counts(current)
    for group in sorted(old_marks.keys() | new_marks.keys()):
        # Declaration insertions alone leave the implementation count intact.
        # If marks and ordinary definitions move in opposite directions, a
        # lost marker could instead have shifted every following occurrence.
        if old_marks[group] + old_plain[group] <= 1 and new_marks[group] + new_plain[group] <= 1:
            continue
        marked_change = new_marks[group] - old_marks[group]
        plain_change = new_plain[group] - old_plain[group]
        if marked_change * plain_change < 0:
            path, name = group
            raise ReportError(
                f"同名定义的角色标记增减与普通定义相反，无法确认对应关系，{path} {name}。"
                "请用同一版本重新扫描并核对装饰器及名称绑定"
            )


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
    return Function(os.path.normpath(path), name, line, risk, *values)


class ReportError(ValueError):
    """The input is not a complete pyscn complexity report."""


COUNT_FIELDS = ("total_functions", "functions_parsed")


def check_coverage(summary, path, row_count):
    if not isinstance(summary, dict):
        raise ReportError(f"{path} 必须是对象")
    if summary.get("skipped_files"):
        raise ReportError("分析未完成，请检查 pyscn 报告中跳过的文件")
    for key in COUNT_FIELDS:
        if key not in summary:
            continue
        count = summary[key]
        if type(count) is not int or count < 0:
            raise ReportError(f"{path}.{key} 必须是非负整数")
        if count != row_count:
            raise ReportError(
                f"{path}.{key} 为 {count}，但 complexity.functions 有 {row_count} 条记录。"
                "请用 --min-complexity 1 和 report_unchanged = true 重新生成完整报告"
            )


def function_rows(data):
    if not isinstance(data, dict) or data.get("schema_version") != 2:
        raise ReportError("需要 pyscn analyze 的 schema_version 2 报告")
    section = data.get("complexity")
    if not isinstance(section, dict):
        raise ReportError("报告缺少 complexity，请用 --select complexity 重新生成")
    if any(
        (
            data.get("failures"),
            data.get("diagnostics"),
            section.get("errors"),
            section.get("failures"),
        )
    ):
        raise ReportError("分析未完成，请检查 pyscn 报告中的错误和跳过的文件")
    rows = section.get("functions")
    if not isinstance(rows, list):
        raise ReportError("报告缺少有效的 complexity.functions 数组")
    # Both summaries count modules and functions before presentation filters.
    # Classes live in complexity.class_scopes and have their own totals.
    check_coverage(section.get("summary", {}), "complexity.summary", len(rows))
    check_coverage(data.get("summary", {}), "summary", len(rows))
    return rows


def parse_report(raw):
    functions = []
    data = json.loads(raw)
    for i, row in enumerate(function_rows(data)):
        try:
            if row["scope_kind"] in ("module", "class"):
                continue
            if row["scope_kind"] != "function":
                raise ReportError("未知作用域")
            functions.append((parse_function(row), definition_role(row)))
        except (KeyError, TypeError, ValueError) as exc:
            raise ReportError(f"complexity.functions[{i}] 格式错误，{exc}") from exc

    settings = comparison_settings(data["complexity"])
    # function_rows has already validated *every* supplied total against
    # the raw rows. Zero is evidence too, even if no functions remain.
    counted = any(
        key in section.get("summary", {})
        for section in (data, data["complexity"])
        for key in COUNT_FIELDS
    )
    return FunctionReport(index_functions(functions), settings, counted=counted)


RISK_THRESHOLDS = (
    "low_threshold",
    "medium_threshold",
    "cognitive_complexity_threshold",
    "nesting_depth_threshold",
)


COUNTING_RULES = {
    "cyclomatic_revision": "圈复杂度",
    "nesting_revision": "嵌套深度",
}


def counting_revisions(section):
    revisions = {}
    for key in COUNTING_RULES:
        if key not in section:
            continue
        value = section[key]
        if type(value) is not int or value < 1:
            raise ReportError(f"complexity.{key} 必须是正整数")
        revisions[key] = value
    return revisions


def _validate_setting(field, key, value):
    if key == "recursive":
        if type(value) is not bool:
            raise ReportError(f"complexity.{field}.recursive 必须是布尔值")
    elif type(value) is not int or value < 1:
        raise ReportError(f"complexity.{field}.{key} 必须是正整数")


def _merge_settings(values, field, settings):
    if not isinstance(settings, dict):
        raise ReportError(f"complexity.{field} 必须是对象")
    for key in (*RISK_THRESHOLDS, "recursive"):
        if key not in settings:
            continue
        value = settings[key]
        _validate_setting(field, key, value)
        if values.setdefault(key, value) != value:
            raise ReportError(f"complexity.config 与 complexity.request 的 {key} 不一致")


def comparison_settings(section):
    """Read the effective settings reported by pyscn, without filling in defaults."""
    values = counting_revisions(section)
    if "scan_inputs" in section:
        values["scan_inputs"] = scan_inputs(section["scan_inputs"])
    if "file_selection_fingerprint" in section:
        fingerprint = section["file_selection_fingerprint"]
        if (
            not isinstance(fingerprint, str)
            or not fingerprint.startswith(("v1:", "v2:"))
            or not _digest(fingerprint[3:])
        ):
            raise ReportError("complexity.file_selection_fingerprint 格式或版本不受支持")
        values["file_selection_fingerprint"] = fingerprint
    for field in ("config", "request"):
        _merge_settings(values, field, section.get(field, {}))
    low = values.get("low_threshold")
    medium = values.get("medium_threshold")
    if low is not None and medium is not None and low >= medium:
        raise ReportError("medium_threshold 必须大于 low_threshold")
    return values


class FunctionReport(dict):
    def __init__(self, functions, settings, *, counted=False):
        super().__init__(functions)
        self.settings = settings
        self.counted = counted


def require_counts(current, baseline):
    for side, report in (("基线", baseline), ("当前", current)):
        if report is not None and not report.counted:
            raise ReportError(
                f"{side}报告没有 total_functions 或 functions_parsed 汇总计数，"
                "无法核对函数明细条数。请用 pyscn analyze 重新生成并保留汇总"
            )


def _digest(value):
    return (
        isinstance(value, str) and len(value) == 64 and all(c in "0123456789abcdef" for c in value)
    )


def scan_inputs(record):
    """Validate v1 entry hashes even when only one side supplies a manifest."""
    invalid = "complexity.scan_inputs 扫描入口清单格式或版本不受支持"
    if not isinstance(record, dict) or record.keys() - {
        "version",
        "anchor",
        "directories",
        "files",
        "file_aliases",
    }:
        raise ReportError(invalid)
    if (
        type(record.get("version")) is not int
        or record["version"] != 1
        or not _digest(record.get("anchor"))
    ):
        raise ReportError(invalid)
    for field in ("directories", "files"):
        hashes = record.get(field)
        if (
            not isinstance(hashes, list)
            or not all(map(_digest, hashes))
            or hashes != sorted(set(hashes))
        ):
            raise ReportError(invalid)
    files = set(record["files"])
    directories = set(record["directories"])
    if not (files or directories) or files & directories:
        raise ReportError(invalid)
    aliases = record.get("file_aliases", {})
    if not isinstance(aliases, dict) or any(
        not _digest(key) or not _digest(value) or value not in files or key == value
        for key, value in aliases.items()
    ):
        raise ReportError(invalid)
    return record


def _entry_hash(path):
    import hashlib

    return hashlib.sha256(path.replace(os.sep, "/").encode("utf-8")).hexdigest()


def _entry_names(inputs):
    # An aliased entry's root-relative name might be a *different* file
    # discovered inside a directory. Trust only its known caller spellings.
    # A spelling can itself equal another entry hash. Resolve it just once.
    aliases = inputs.get("file_aliases", {})
    direct = set(inputs["files"]) - set(aliases.values())
    return {key: key for key in direct} | aliases


def check_inputs(before, after, alignment):
    error = "基线与当前报告的扫描入口或筛选根位置不同，请核对显式文件、目录和改名映射后重新扫描"
    if before["anchor"] != after["anchor"] or before["directories"] != after["directories"]:
        raise ReportError(error)
    sources, targets = set(before["files"]), set(after["files"])
    if len(sources) != len(targets):
        raise ReportError(error)

    # Only whole-file moves can relabel an explicit input. A function record
    # discovered inside a directory does not by itself establish an entry.
    mapping = alignment if isinstance(alignment, dict) else alignment.files
    old_names, new_names = _entry_names(before), _entry_names(after)
    moves = {}
    for source, target in mapping.items():
        old = old_names.get(_entry_hash(source))
        new = new_names.get(_entry_hash(target))
        if (old is None) != (new is None):
            raise ReportError(error)
        if old is not None and moves.setdefault(old, new) != new:
            raise ReportError(error)
    if {moves.get(key, key) for key in sources} != targets:
        raise ReportError(error)


def check_counting_rules(before, after):
    # Each metric can evolve independently. Keep pairs of unmarked legacy reports readable.
    for key, name in COUNTING_RULES.items():
        if before.get(key) != after.get(key):
            old, new = before.get(key, "未标记"), after.get(key, "未标记")
            raise ReportError(
                f"无法确认两份报告的{name}计数规则一致，{key} {old} → {new}。"
                "请用同一版本的 pyscn 重新扫描两个版本的代码"
            )


def check_settings(current, baseline, renames=()):
    if not isinstance(current, FunctionReport) or not isinstance(baseline, FunctionReport):
        return
    before, after = baseline.settings, current.settings
    check_counting_rules(before, after)
    if "scan_inputs" in before and "scan_inputs" in after:
        alignment = rename_map(renames) if renames else {}
        check_inputs(before["scan_inputs"], after["scan_inputs"], alignment)
    scope = "file_selection_fingerprint"
    # Version 2 enables explicit source directories that older scans may silently skip.
    old_scope, new_scope = before.get(scope, ""), after.get(scope, "")
    known_pair = scope in before and scope in after
    if old_scope != new_scope and (
        known_pair or old_scope.startswith("v2:") or new_scope.startswith("v2:")
    ):
        raise ReportError(
            "基线与当前报告的文件筛选规则不同，请用相同的包含和排除规则重新扫描两个版本"
        )
    if "recursive" in before and "recursive" in after and before["recursive"] != after["recursive"]:
        old, new = str(before["recursive"]).lower(), str(after["recursive"]).lower()
        raise ReportError(
            f"基线与当前报告的递归设置不同，recursive {old} → {new}。请用相同递归设置重新扫描两个版本"
        )
    changes = [
        f"{key} {before[key]} → {after[key]}"
        for key in RISK_THRESHOLDS
        if key in before and key in after and before[key] != after[key]
    ]
    if changes:
        raise ReportError(
            f"基线与当前报告的风险阈值不一致，{'，'.join(changes)}。请用相同阈值重新扫描两个版本"
        )


def index_functions(functions):
    # Match repeated definitions by occurrence in the source, not by report
    # order (which can change with complexity) or by absolute line number.
    # Count each explicitly identified role separately. Unmarked definitions
    # keep their original ordering.
    seen = Counter()
    result = {}
    for fn, role in sorted(functions, key=lambda item: item[0].line):
        identity = fn.path, fn.name, role
        seen[identity] += 1
        result[(*identity, seen[identity])] = fn
    return result


def rename_map(pairs):
    mapping = {}
    targets = set()
    for source, target in pairs:
        if not all(p.strip() and p.isprintable() for p in (source, target)):
            raise ValueError("--rename 路径不能为空或包含控制字符")
        old, new = os.path.normpath(source), os.path.normpath(target)
        if old == new:
            raise ValueError(f"--rename 新旧路径相同，{old}")
        if old in mapping or new in targets:
            raise ValueError("--rename 必须一一对应，旧路径和新路径各自不能重复")
        mapping[old] = new
        targets.add(new)
    return mapping


def align_baseline(current, baseline, mapping):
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
        (mapping.get(path, path), name, role, occurrence): fn
        for (path, name, role, occurrence), fn in baseline.items()
    }


def candidates(current, baseline):
    check_settings(current, baseline)
    ranked = []
    if baseline is not None:
        check_role_coverage(current, baseline)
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
    if old and old.path != fn.path:
        origin = f"   原位置 `{old.path.replace('`', 'ˋ')}:{old.line}`。\n"
    return (
        f"{i}. **{label}**  `{location}`\n"
        f"{origin}"
        f"   圈复杂度 {values[0]}，认知复杂度 {values[1]}，嵌套深度 {values[2]}。\n"
        f"   {fn.advice()}"
    )


def rank_changes(current, baseline, renames):
    if renames:
        if baseline is None:
            raise ValueError("--rename 需要同时指定 --baseline")
        from collections.abc import Iterator

        if isinstance(renames, Iterator):
            renames = tuple(renames)
        check_settings(current, baseline, renames)
        baseline = align_baseline(current, baseline, rename_map(renames))
    return candidates(current, baseline)


def gate_result(ranked, threshold):
    """Apply a threshold to the full ranking, independently of display limits."""
    if threshold is None:
        return None
    matched = sum(threshold == "medium" or fn.risk == "high" for fn, _ in ranked)
    return {"threshold": threshold, "matched": matched, "passed": matched == 0}


def machine_review(current, comparing, ranked, top, gate):
    return {
        "review_version": 1,
        "compared_to_baseline": comparing,
        "total_functions": len(current),
        "total_findings": len(ranked),
        "gate": gate,
        "findings": [
            {
                "change": "increased" if old else "unmatched" if comparing else "current",
                "current": asdict(fn),
                "baseline": asdict(old) if old else None,
                "advice": fn.advice(),
            }
            for fn, old in ranked[:top]
        ],
    }


def review(current, baseline=None, top=5, renames=()):
    ranked = rank_changes(current, baseline, renames)
    return markdown(current, baseline, ranked, top)


def markdown(current, baseline, ranked, top):
    scope = "中高风险函数" if baseline is None else "基线未见或指标上升的中高风险函数"
    lines = [
        "# Python 代码质量评审",
        "",
        f"报告含 {len(current)} 个函数。{scope}共 {len(ranked)} 个，列出 {min(top, len(ranked))} 个。",
    ]
    for i, (fn, old) in enumerate(ranked[:top], 1):
        lines.extend(["", format_entry(i, fn, old, baseline is not None)])
    return "\n".join(lines)


def run_scan(directory, *options):
    command = ["pyscn", "analyze", "--select", "complexity", "--min-complexity", "1"]
    command.extend([*options, "--json", "--output", "-", "."])
    try:
        return subprocess.run(
            command, cwd=directory, capture_output=True, check=True, timeout=120
        ).stdout
    except FileNotFoundError as exc:
        raise ValueError("未找到 pyscn，请将它加入 PATH 或用 --report 读取报告") from exc
    except subprocess.TimeoutExpired as exc:
        raise ValueError("pyscn 扫描超过 120 秒，可改用 --report 读取报告") from exc
    except subprocess.CalledProcessError as exc:
        details = exc.stderr.decode(errors="replace").strip()[:500]
        if "--report-unchanged" in options:
            raise ValueError(
                "无法补全圈复杂度为 1 的记录，请使用支持 --report-unchanged 的 pyscn"
                f" 或在项目中设置 report_unchanged = true。{details}"
            ) from exc
        raise ValueError(f"pyscn 运行失败（退出码 {exc.returncode}）{details}") from exc


def hidden_simple_scopes(raw):
    match json.loads(raw):
        case {
            "schema_version": 2,
            "complexity": {
                "config": {"report_unchanged": False},
                "summary": {"total_functions": total},
                "functions": list() as rows,
            },
        }:
            return type(total) is int and total > len(rows)
    return False


def scan(directory):
    if not directory.is_dir():
        raise ValueError(f"目录不存在或不可用，{directory}")
    raw = run_scan(directory)
    # Older scanners lack --report-unchanged. Request it only when the
    # project filter actually hid scopes, preserving all other settings.
    if hidden_simple_scopes(raw):
        raw = run_scan(directory, "--report-unchanged")
        if hidden_simple_scopes(raw):
            raise ReportError("pyscn 仍隐藏了圈复杂度为 1 的记录，请设置 report_unchanged = true")
    return raw


def emit_review(args, current, baseline, ranked, gate):
    if args.json:
        result = machine_review(current, baseline is not None, ranked, args.top, gate)
        print(json.dumps(result, ensure_ascii=False, indent=2))
    else:
        print(markdown(current, baseline, ranked, args.top))
        if gate is not None:
            verdict = "通过" if gate["passed"] else "未通过"
            print(
                f"\n质量检查{verdict}。达到 {args.fail_on} 风险阈值的建议共 {gate['matched']} 项。"
            )
    return 1 if gate and not gate["passed"] else 0


def main(argv=None):
    parser = argparse.ArgumentParser(description="按重构优先级评审 Python 函数复杂度")
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("directory", nargs="?", type=Path, help="使用已安装的 pyscn 扫描该目录")
    source.add_argument("--report", type=Path, help="读取已有的 pyscn analyze JSON 报告")
    parser.add_argument("--baseline", type=Path, help="基线报告，使用相同的扫描根目录和选项")
    parser.add_argument(
        "--rename",
        action="append",
        nargs=2,
        metavar=("OLD", "NEW"),
        help="指定基线报告与当前报告中的文件改名路径，可重复使用",
    )
    parser.add_argument("--top", type=int, default=5, help="最多展示几条建议，默认 5")
    parser.add_argument("--json", action="store_true", help="输出适合自动化处理的评审 JSON")
    parser.add_argument(
        "--require-counts", action="store_true", help="要求每份报告提供用于核对明细条数的汇总计数"
    )
    parser.add_argument(
        "--fail-on", choices=("medium", "high"), help="有建议达到该风险等级时退出码为 1"
    )
    args = parser.parse_args(argv)
    if args.top < 1:
        parser.error("--top 必须为正整数")
    if args.rename and not args.baseline:
        parser.error("--rename 需要同时指定 --baseline")
    try:
        baseline = parse_report(args.baseline.read_bytes()) if args.baseline else None
        raw = args.report.read_bytes() if args.report else scan(args.directory)
        current = parse_report(raw)
        if args.require_counts:
            require_counts(current, baseline)
        ranked = rank_changes(current, baseline, args.rename)
        gate = gate_result(ranked, args.fail_on)
        return emit_review(args, current, baseline, ranked, gate)
    except (OSError, ValueError, RecursionError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    raise SystemExit(main())
