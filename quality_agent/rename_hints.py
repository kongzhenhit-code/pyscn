"""Advisory evidence only. Never change the records used for comparison."""

import ast
import json
import sys
import warnings
from collections import Counter, defaultdict
from copy import copy
from functools import lru_cache
from pathlib import Path

FUNCTIONS = (ast.FunctionDef, ast.AsyncFunctionDef)


def bound_names(node):
    """Some Python bindings use strings instead of Name nodes."""
    if isinstance(node, ast.Global | ast.Nonlocal):
        return node.names
    if isinstance(node, ast.ExceptHandler | ast.MatchAs | ast.MatchStar):
        return (node.name,) if node.name else ()
    if isinstance(node, ast.MatchMapping) and node.rest:
        return (node.rest,)
    if isinstance(node, ast.alias):
        return (node.asname or node.name.split(".")[0],)
    if isinstance(node, ast.Name) and isinstance(node.ctx, ast.Store | ast.Del):
        return (node.id,)
    return ()


def bindings(body):
    """Include conditional alternatives and rebinding, without entering nested scopes."""
    pending = list(body)
    while pending:
        node = pending.pop()
        if isinstance(node, (*FUNCTIONS, ast.ClassDef)):
            yield node.name, node
        elif not isinstance(node, ast.Lambda | ast.comprehension):
            for name in bound_names(node):
                yield name, node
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
            header = copy(node)
            header.body = []
            scope_index(node.body, name + ".", names, shapes, ast.dump(header))
        if not isinstance(node, FUNCTIONS) or node.decorator_list:
            continue
        # Keep the signature, async marker and body. Strip only the name
        # from a copy so the original tree can still be checked for helpers.
        declaration = copy(node)
        declaration.name = ""
        key = class_header, ast.dump(declaration)
        # Branch-only definitions are never suggestions but may make an
        # otherwise plausible match ambiguous.
        if node not in direct or key in shapes or counts[name] != 1:
            shapes[key] = None
        else:
            shapes[key] = owner + name, node


def source_index(root, path):
    relative = Path(path)
    if relative.anchor or ".." in relative.parts or path.startswith("-"):
        return None, {}
    try:
        root = root.resolve(strict=True)
        source = (root / relative).resolve(strict=True)
        if not source.is_relative_to(root) or not source.is_file():
            return None, {}
        with warnings.catch_warnings():
            warnings.simplefilter("ignore", SyntaxWarning)
            tree = ast.parse(source.read_bytes(), type_comments=True)
        names, shapes = set(), {}
        scope_index(tree.body, "", names, shapes)
        return names, shapes
    except FileNotFoundError:
        # A file absent on the opposite side cannot reuse a moved name.
        return set(), {}
    except (OSError, SyntaxError, ValueError, RuntimeError, LookupError, OverflowError):
        # A checkout may use newer grammar, or change after the scan.
        return None, {}


def by_file(records):
    files = defaultdict(dict)
    for fn in records.values():
        group = files[fn.path]
        group[fn.name] = None if fn.name in group else fn
    return files


def local_lines(parent):
    """Only direct, unique helpers of an already matched declaration."""
    shapes = {}
    scope_index(parent.body, parent.name + ".", set(), shapes)
    parameters = {arg.arg for arg in ast.walk(parent.args) if isinstance(arg, ast.arg)}
    return {
        child.name: child.lineno
        for _, child in filter(None, shapes.values())
        if child.name not in parameters
    }


def located(group, name, line):
    return group.get(name) is not None and group[name].line == line


def matches(left_index, right_index, old, new):
    old_names, old_shapes = left_index
    new_names, new_shapes = right_index
    for key, entry in old_shapes.items():
        match = new_shapes.get(key)
        if not entry or not match:
            continue
        (a, left), (b, right) = entry, match
        if a != b and (a in new_names or a in new or b in old_names or b in old):
            continue
        if located(old, a, left.lineno) and located(new, b, right.lineno):
            yield a, left, b, right


def helper_pairs(old, new, a, left, b, right):
    # The parent bodies have already matched. Positions can still change.
    first, second = local_lines(left), local_lines(right)
    for name, line in first.items():
        source, destination = f"{a}.{name}", f"{b}.{name}"
        if (
            name in second
            and located(old, source, line)
            and located(new, destination, second[name])
        ):
            yield old[source], new[destination]


def reused(index, name):
    names, _ = index
    return names is None or name in names


def file_pairs(previous, present, plan):
    """Check explicit moves and files with both removals and new review findings."""
    files = {(path, plan.files.get(path, path)) for path in previous}
    parents = {(source[0], target[0]) for source, target in plan.functions}
    for path, target in sorted(files | parents):
        old, new = previous[path], present.get(target, {})
        if (path, target) in parents or (
            old.keys() - new.keys()
            and any(fn and fn.risk != "low" and name not in old for name, fn in new.items())
        ):
            yield path, target, old, new, (path, target) in files


def candidates(before, after, previous, present, plan):
    # Limit retained syntax trees to the two paired files and their former
    # locations when a declaration crosses files.
    index = lru_cache(maxsize=4)(source_index)
    moves = set(plan.functions)
    for path, target, old, new, paired in file_pairs(previous, present, plan):
        left_index, right_index = index(before, path), index(after, target)
        for a, left, b, right in matches(left_index, right_index, old, new):
            if ((path, a), (target, b)) in moves:
                # An explicit parent move authorizes suggestions, never an
                # automatic match. Even files without functions can rebind it.
                if path != target and (
                    reused(index(after, path), a) or reused(index(before, target), b)
                ):
                    continue
                yield from helper_pairs(old, new, a, left, b, right)
            elif paired and a != b:
                yield old[a], new[b]


def suggest_renames(before, after, baseline, current, plan):
    used = {endpoint for pair in plan.functions for endpoint in pair}
    for left, right in candidates(before, after, by_file(baseline), by_file(current), plan):
        if (
            right.risk == "low"
            or (left.path, left.name) in used
            or (right.path, right.name) in used
        ):
            continue
        argv = ["--move-function", left.path, left.name, right.path, right.name]
        print(
            f"可能改名（仅供核对，未应用） {left.path}:{left.line} → {right.path}:{right.line}  "
            + json.dumps(argv, ensure_ascii=False),
            file=sys.stderr,
        )
