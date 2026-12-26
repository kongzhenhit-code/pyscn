"""Advisory evidence only. Never change the records used for comparison."""

import ast
import json
import sys
import warnings
from collections import Counter, defaultdict
from pathlib import Path

FUNCTIONS = (ast.FunctionDef, ast.AsyncFunctionDef)


def bindings(body):
    """Include conditional alternatives and rebinding, without entering nested scopes."""
    pending = list(body)
    while pending:
        node = pending.pop()
        if isinstance(node, (*FUNCTIONS, ast.ClassDef)):
            yield node.name, node
        elif isinstance(node, ast.alias):
            yield node.asname or node.name.split(".")[0], node
        elif isinstance(node, ast.Name) and isinstance(node.ctx, ast.Store | ast.Del):
            yield node.id, node
        elif not isinstance(node, ast.Lambda | ast.comprehension):
            pending.extend(ast.iter_child_nodes(node))


def scope_index(body, owner, names, shapes, class_header=None):
    direct = set(body)
    nodes = list(bindings(body))
    counts = Counter(name for name, _ in nodes)
    names.update(owner + name for name in counts)
    for name, node in nodes:
        if node in direct and isinstance(node, ast.ClassDef) and not owner and counts[name] == 1:
            # Keep class decorators, base expressions and type parameters in
            # the match, but ignore unrelated edits to other methods.
            members, node.body = node.body, []
            scope_index(members, name + ".", names, shapes, ast.dump(node))
        if not isinstance(node, FUNCTIONS) or node.decorator_list:
            continue
        # The tree is private to this pass. Keep the entire signature, async
        # marker and body. Only the declaration name and locations may differ.
        node.name = ""
        key = class_header, ast.dump(node)
        # Branch-only definitions are never suggestions but may make an
        # otherwise plausible match ambiguous.
        if node not in direct or key in shapes or counts[name] != 1:
            shapes[key] = None
        else:
            shapes[key] = owner + name, node.lineno


def source_index(root, path):
    relative = Path(path)
    if relative.anchor or ".." in relative.parts or path.startswith("-"):
        return set(), {}
    try:
        root = root.resolve(strict=True)
        source = (root / relative).resolve(strict=True)
        if not source.is_relative_to(root) or not source.is_file():
            return set(), {}
        with warnings.catch_warnings():
            warnings.simplefilter("ignore", SyntaxWarning)
            tree = ast.parse(source.read_bytes(), type_comments=True)
        names, shapes = set(), {}
        scope_index(tree.body, "", names, shapes)
        return names, shapes
    except (OSError, SyntaxError, ValueError, RuntimeError, LookupError, OverflowError):
        # A checkout may use newer grammar, or change after the scan.
        return set(), {}


def by_file(records):
    files = defaultdict(dict)
    for fn in records.values():
        group = files[fn.path]
        group[fn.name] = None if fn.name in group else fn
    return files


def suggest_renames(before, after, baseline, current, plan):
    previous, present = by_file(baseline), by_file(current)
    used = {endpoint for pair in plan.functions for endpoint in pair}
    for path, old in sorted(previous.items()):
        target = plan.files.get(path, path)
        new = present.get(target, {})
        added = {n for n, fn in new.items() if fn and fn.risk != "low" and n not in old}
        if not added or not old.keys() - new.keys():
            continue
        old_names, old_shapes = source_index(before, path)
        new_names, new_shapes = source_index(after, target)
        for key, entry in old_shapes.items():
            match = new_shapes.get(key)
            if not entry or not match:
                continue
            (a, line), (b, next_line) = entry, match
            if a in new_names or a in new or b in old_names or b not in added:
                continue
            if (path, a) in used or (target, b) in used:
                continue
            if not old.get(a) or old[a].line != line or new[b].line != next_line:
                continue
            argv = ["--move-function", path, a, target, b]
            print(
                f"可能改名（仅供核对，未应用） {path}:{line} → {target}:{next_line}  "
                + json.dumps(argv, ensure_ascii=False),
                file=sys.stderr,
            )
