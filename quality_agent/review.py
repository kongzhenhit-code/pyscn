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


def check_coverage(summary, path, row_count):
    if not isinstance(summary, dict):
        raise ReportError(f"{path} 必须是对象")
    if summary.get("skipped_files"):
        raise ReportError("分析未完成，请检查 pyscn 报告中跳过的文件")
    for key in ("total_functions", "functions_parsed"):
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
    for i, row in enumerate(function_rows(json.loads(raw))):
        try:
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
        ranked = rank_changes(current, baseline, args.rename)
        gate = gate_result(ranked, args.fail_on)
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
    except (OSError, ValueError, RecursionError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    raise SystemExit(main())
