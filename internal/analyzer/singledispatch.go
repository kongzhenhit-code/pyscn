package analyzer

import (
	"maps"
	"slices"

	"github.com/ludo-technologies/pyscn/internal/parser"
)

// SingleDispatchKeys distinguishes same-named implementations registered
// with functools. BuildAll puts the module first. Track nodes by identity
// since two def _ bodies can both contain def normalize.
func SingleDispatchKeys(graphs ControlFlowGraphs) map[*CFG]string {
	if len(graphs) == 0 {
		return nil
	}
	module := cfgSourceNode(graphs[0].Graph)
	if module == nil || module.Type != parser.NodeModule {
		return nil
	}
	registrations := make(map[*parser.Node]string)
	collectDispatchRegistrations(module, importBindings{names: make(map[string]string)}, registrations)
	return functionScopeKeys(graphs, registrations)
}

// A local function belongs to its nearest marked enclosing definition.
func functionScopeKeys(graphs ControlFlowGraphs, marks map[*parser.Node]string) map[*CFG]string {
	if len(marks) == 0 {
		return nil
	}
	keys := make(map[*CFG]string)
	for _, scope := range graphs {
		node := cfgSourceNode(scope.Graph)
		if node == nil || (node.Type != parser.NodeFunctionDef && node.Type != parser.NodeAsyncFunctionDef) {
			continue
		}
		for parent := node; parent != nil; parent = parent.Parent {
			if key := marks[parent]; key != "" {
				keys[scope.Graph] = key
				break
			}
		}
	}
	return keys
}

// Track only straight-line bindings in a module or a top-level class.
// Unknown statements can rebind either the decorator or the dispatcher.
// Never infer a generic function from the spelling of .register alone.
func collectDispatchRegistrations(scope *parser.Node, imports importBindings, keys map[*parser.Node]string) {
	method := scope.Type == parser.NodeClassDef
	expected := "functools.singledispatch"
	if method {
		expected = "functools.singledispatchmethod"
	}
	dispatchers := make(map[string]bool)
	for _, stmt := range scope.Body {
		if preservesScopeBindings(stmt) {
			continue
		}
		switch stmt.Type {
		case parser.NodeImport, parser.NodeImportFrom:
			updateDispatchImports(stmt, imports.names, dispatchers)
		case parser.NodeClassDef:
			if !method {
				collectDispatchRegistrations(stmt, importBindings{names: maps.Clone(imports.names)}, keys)
			}
			delete(imports.names, stmt.Name)
			delete(dispatchers, stmt.Name)
		case parser.NodeFunctionDef, parser.NodeAsyncFunctionDef:
			expr := dispatchDecorator(stmt, method)
			if key := registrationKey(expr, stmt, method, dispatchers); key != "" {
				keys[stmt] = key
			}
			delete(dispatchers, stmt.Name)
			if expr != nil && (expr.Type == parser.NodeName || expr.Type == parser.NodeAttribute) && imports.resolveBase(expr) == expected {
				dispatchers[stmt.Name] = true
			}
			delete(imports.names, stmt.Name)
		default:
			if name := constantAssignmentTarget(stmt); name != "" {
				delete(imports.names, name)
				delete(dispatchers, name)
				continue
			}
			clear(imports.names)
			clear(dispatchers)
		}
	}
}

// A name-only annotation without a value does not rebind the target.
// The parser keeps future statements as raw tree-sitter nodes. Aliased
// imports may shadow a tracked name and must take the conservative path.
func preservesScopeBindings(stmt *parser.Node) bool {
	switch stmt.Type {
	case parser.NodeConstant, parser.NodePass:
		return true
	case parser.NodeAnnAssign:
		return stmt.Value == nil && len(stmt.Targets) == 1 &&
			stmt.Targets[0].Type == parser.NodeName && simpleAnnotation(stmt)
	case "future_import_statement":
		return stmt.Parent != nil && stmt.Parent.Type == parser.NodeModule &&
			!slices.ContainsFunc(stmt.Children, func(child *parser.Node) bool {
				return child.Type == "aliased_import"
			})
	}
	return false
}

func simpleAnnotation(stmt *parser.Node) bool {
	if len(stmt.Children) != 1 {
		return false
	}
	annotation := stmt.Children[0]
	if annotation.Type == parser.NodeTypeNode && len(annotation.Children) == 1 {
		annotation = annotation.Children[0]
	}
	return annotation.Type == parser.NodeName || annotation.Type == parser.NodeConstant
}

// A literal assigned to a single name shadows only that name. Annotations
// may execute code, so accept only a plain name or a literal there too.
func constantAssignmentTarget(stmt *parser.Node) string {
	if stmt.Type != parser.NodeAssign && stmt.Type != parser.NodeAnnAssign {
		return ""
	}
	if len(stmt.Targets) != 1 || stmt.Targets[0].Type != parser.NodeName {
		return ""
	}
	if value := nodeValue(stmt); value == nil || value.Type != parser.NodeConstant {
		return ""
	}
	if stmt.Type == parser.NodeAnnAssign && !simpleAnnotation(stmt) {
		return ""
	}
	return stmt.Targets[0].Name
}

func updateDispatchImports(stmt *parser.Node, names map[string]string, dispatchers map[string]bool) {
	if stmt.Level != 0 || slices.Contains(stmt.Names, "*") {
		clear(names)
		clear(dispatchers)
		return
	}
	// Skip unrelated imports unless they could shadow a known name.
	if len(names) == 0 && len(dispatchers) == 0 && stmt.Module != "functools" && !slices.Contains(stmt.Names, "functools") {
		return
	}
	for name, target := range collectImportBindings(stmt).names {
		delete(dispatchers, name)
		delete(names, name)
		switch target {
		case "functools", "functools.singledispatch", "functools.singledispatchmethod":
			names[name] = target
		}
	}
}

func dispatchDecorator(fn *parser.Node, method bool) *parser.Node {
	if len(fn.Decorator) == 2 && method {
		inner := nodeValue(fn.Decorator[1])
		if inner != nil && inner.Type == parser.NodeName && inner.Name == "classmethod" {
			return nodeValue(fn.Decorator[0])
		}
	}
	if len(fn.Decorator) != 1 {
		return nil
	}
	return nodeValue(fn.Decorator[0])
}

func registrationKey(expr, fn *parser.Node, method bool, dispatchers map[string]bool) string {
	if expr == nil {
		return ""
	}
	register := expr
	if expr.Type == parser.NodeCall {
		register = nodeValue(expr)
	}
	owner := nodeValue(register)
	if register == nil || register.Type != parser.NodeAttribute || register.Name != "register" ||
		owner == nil || owner.Type != parser.NodeName || !dispatchers[owner.Name] {
		return ""
	}
	typ := dispatchType(expr, fn, method)
	if typ == nil {
		return ""
	}
	// Do not flatten unions, generics, calls or forward references into
	// a single type. A qualified type must have a simple module name.
	if typ.Type == parser.NodeAttribute {
		if base := nodeValue(typ); base == nil || base.Type != parser.NodeName {
			return ""
		}
	} else if typ.Type != parser.NodeName {
		return ""
	}
	return owner.Name + ":" + decoratorQualifiedName(typ)
}

func dispatchType(expr, fn *parser.Node, method bool) *parser.Node {
	if expr.Type == parser.NodeCall {
		// An explicit dispatch type takes precedence over annotations.
		if len(expr.Args) != 1 || len(expr.Keywords) != 0 {
			return nil
		}
		return expr.Args[0]
	}
	args := fn.Args
	if method {
		if len(args) == 0 || (args[0].Name != "self" && args[0].Name != "cls") || args[0].Right != nil {
			return nil
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return nil
	}
	typ := args[0].Right
	if typ != nil && typ.Type == parser.NodeTypeNode && len(typ.Children) == 1 {
		return typ.Children[0]
	}
	return typ
}
