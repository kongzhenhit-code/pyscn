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
	active := make(map[string]bool)
	for _, stmt := range scope.Body {
		if preservesScopeBindings(stmt) {
			continue
		}
		name := stmt.Name
		switch stmt.Type {
		case parser.NodeImport, parser.NodeImportFrom:
			for _, imported := range stmt.Names {
				bound := importBindingName(imported)
				if bound == "*" || bound == "property" {
					return
				}
				delete(active, bound)
			}
			for _, alias := range stmt.Children {
				bound, _ := alias.Value.(string)
				if bound == "property" {
					return
				}
				delete(active, bound)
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
			name = constantAssignmentTarget(stmt)
		}
		if name == "" || name == "property" {
			return
		}
		delete(active, name)
	}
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
