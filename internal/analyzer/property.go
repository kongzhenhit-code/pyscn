package analyzer

import "github.com/ludo-technologies/pyscn/internal/parser"

// PropertyRoles identifies accessors in top-level classes and their local
// functions. A method named "setter" or a bare @x.setter is insufficient.
func PropertyRoles(graphs ControlFlowGraphs) map[*CFG]string {
	if len(graphs) == 0 {
		return nil
	}
	module := cfgSourceNode(graphs[0].Graph)
	if module == nil || module.Type != parser.NodeModule {
		return nil
	}
	roles := make(map[*parser.Node]string)
	collectPropertyRoles(module, roles)
	return functionScopeKeys(graphs, roles)
}

// Follow straight-line bindings until "property" is shadowed or a
// statement could change bindings in ways we cannot resolve.
func collectPropertyRoles(scope *parser.Node, roles map[*parser.Node]string) {
	inClass := scope.Type == parser.NodeClassDef
	moduleNameAvailable := !inClass
	active := make(map[string]bool)
	imports := importBindings{names: make(map[string]string)}
	for _, stmt := range scope.Body {
		if preservesScopeBindings(stmt) {
			continue
		}
		if hasDefinitionBinding(stmt) {
			return
		}
		name := stmt.Name
		switch stmt.Type {
		case parser.NodeImport, parser.NodeImportFrom:
			for _, bound := range propertyImportNames(stmt) {
				if bound == "*" || bound == "property" {
					return
				}
				if bound == "__name__" {
					moduleNameAvailable = false
				}
				delete(active, bound)
				delete(imports.names, bound)
			}
			if !inClass && stmt.Level == 0 {
				recordPropertyImports(stmt, imports)
			}
			continue
		case parser.NodeClassDef:
			if !inClass {
				collectPropertyRoles(stmt, roles)
			}
		case parser.NodeFunctionDef, parser.NodeAsyncFunctionDef:
			if inClass && name != "property" {
				if role := propertyAccessorRole(stmt, active[name]); role != "" {
					roles[stmt] = role
					active[name] = true
					continue
				}
			}
		default:
			if !inClass && importOnlyTypeGuard(stmt, imports) {
				continue
			}
			name = constantAssignmentTarget(stmt)
			if name == "" && moduleNameAvailable {
				name = moduleLoggerTarget(stmt, imports)
			}
		}
		if name == "" || name == "property" {
			return
		}
		if name == "__name__" {
			moduleNameAvailable = false
		}
		delete(active, name)
		delete(imports.names, name)
	}
}

// Decorators, bases and parameter defaults execute in the enclosing scope.
// Do not confuse a named expression there with a local one in a method body.
func hasDefinitionBinding(stmt *parser.Node) bool {
	switch stmt.Type {
	case parser.NodeClassDef, parser.NodeFunctionDef, parser.NodeAsyncFunctionDef:
		header := *stmt
		header.Body = nil
		return len(header.FindByType(parser.NodeNamedExpr)) != 0
	}
	return false
}

// Check both original and aliased names, including relative imports that
// cannot establish a standard-library binding.
func propertyImportNames(stmt *parser.Node) []string {
	names := make([]string, 0, len(stmt.Names)+len(stmt.Children))
	for _, imported := range stmt.Names {
		names = append(names, importBindingName(imported))
	}
	for _, alias := range stmt.Children {
		if name, ok := alias.Value.(string); ok {
			names = append(names, name)
		}
	}
	return names
}

func recordPropertyImports(stmt *parser.Node, imports importBindings) {
	bindings := collectImportBindings(stmt)
	if len(bindings.names) != len(stmt.Names) {
		return // Multiple imports may have bound the same local name.
	}
	for local, qualified := range bindings.names {
		switch qualified {
		case "typing", "typing.TYPE_CHECKING", "logging":
			imports.names[local] = qualified
		}
	}
}

func importOnlyTypeGuard(stmt *parser.Node, imports importBindings) bool {
	if stmt.Type != parser.NodeIf || len(stmt.Orelse) != 0 || stmt.Test == nil ||
		(stmt.Test.Type != parser.NodeName && stmt.Test.Type != parser.NodeAttribute) ||
		imports.resolveBase(stmt.Test) != "typing.TYPE_CHECKING" {
		return false
	}
	for _, child := range stmt.Body {
		if child.Type != parser.NodeImport && child.Type != parser.NodeImportFrom {
			return false
		}
		for _, bound := range propertyImportNames(child) {
			if bound == "*" || bound == "property" || bound == "__name__" || imports.names[bound] != "" {
				return false
			}
		}
	}
	return true
}

// Recognize only the standard name = logging.getLogger(__name__) idiom.
func moduleLoggerTarget(stmt *parser.Node, imports importBindings) string {
	if stmt.Type != parser.NodeAssign || len(stmt.Targets) != 1 || stmt.Targets[0].Type != parser.NodeName {
		return ""
	}
	call := nodeValue(stmt)
	if call == nil || call.Type != parser.NodeCall || len(call.Keywords) != 0 || len(call.Args) != 1 ||
		call.Args[0].Type != parser.NodeName || call.Args[0].Name != "__name__" {
		return ""
	}
	callee := nodeValue(call)
	if callee == nil || callee.Type != parser.NodeAttribute || imports.resolveBase(callee) != "logging.getLogger" {
		return ""
	}
	return stmt.Targets[0].Name
}

func propertyAccessorRole(fn *parser.Node, active bool) string {
	if len(fn.Decorator) != 1 {
		return ""
	}
	expr := nodeValue(fn.Decorator[0])
	if expr == nil {
		return ""
	}
	if expr.Type == parser.NodeName && expr.Name == "property" {
		return "getter"
	}
	owner := nodeValue(expr)
	if !active || expr.Type != parser.NodeAttribute || owner == nil || owner.Type != parser.NodeName || owner.Name != fn.Name {
		return ""
	}
	switch expr.Name {
	case "getter", "setter", "deleter":
		return expr.Name
	}
	return ""
}
