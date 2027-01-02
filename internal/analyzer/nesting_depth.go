package analyzer

import (
	"github.com/ludo-technologies/pyscn/internal/parser"
)

// NestingDepthResult holds maximum nesting depth and metadata for an execution scope.
type NestingDepthResult struct {
	// Maximum nesting depth found in the function
	MaxDepth int

	// Historical function/method metadata fields.
	FunctionName string
	StartLine    int
	EndLine      int

	// Location of deepest nesting (line number)
	DeepestNestingLine int
}

// CalculateMaxNestingDepth traverses one owned execution scope and tracks depth
// through its nested control structures.
func CalculateMaxNestingDepth(scopeNode *parser.Node) *NestingDepthResult {
	if scopeNode == nil {
		return &NestingDepthResult{
			MaxDepth: 0,
		}
	}

	result := &NestingDepthResult{
		FunctionName: scopeNode.Name,
		StartLine:    scopeNode.Location.StartLine,
		EndLine:      scopeNode.Location.EndLine,
		MaxDepth:     0,
	}

	// Traverse the body directly so the owning scope is not counted as nesting.
	for _, stmt := range scopeNode.Body {
		traverseForNesting(stmt, 0, result)
	}

	return result
}

// traverseForNesting recursively traverses the AST to find maximum nesting depth
func traverseForNesting(node *parser.Node, currentDepth int, result *NestingDepthResult) {
	if node == nil {
		return
	}
	if node.Type == parser.NodeFunctionDef || node.Type == parser.NodeAsyncFunctionDef || node.Type == parser.NodeClassDef {
		return
	}

	depth := currentDepth
	if isNestingNode(node) {
		depth++
		// Structural order need not follow source order (e.g. the element
		// and filters of a comprehension). Prefer the earliest line on ties.
		line := node.Location.StartLine
		earlier := line > 0 && (result.DeepestNestingLine == 0 || line < result.DeepestNestingLine)
		if depth > result.MaxDepth || (depth == result.MaxDepth && earlier) {
			result.MaxDepth = depth
			result.DeepestNestingLine = line
		}
	}

	// Use the same deduplicated children as other AST metrics, including
	// expressions in Value, arguments, keywords and operator operands.
	for _, child := range node.GetChildren() {
		childDepth := depth
		if child == node.Test || child == node.Iter {
			// A condition or iterable isn't nested in the body it controls.
			childDepth = currentDepth
			// An elif is reached via Orelse at the body's depth, but
			// its test belongs at the same depth as the original if test.
			if node.Type == parser.NodeElifClause && childDepth > 0 {
				childDepth--
			}
		}
		traverseForNesting(child, childDepth, result)
	}
}

// isNestingNode determines if a node type increases nesting depth
func isNestingNode(node *parser.Node) bool {
	if node == nil {
		return false
	}

	switch node.Type {
	case parser.NodeIf, parser.NodeFor, parser.NodeAsyncFor, parser.NodeWhile, parser.NodeWith, parser.NodeAsyncWith, parser.NodeTry, parser.NodeMatch, parser.NodeMatchCase,
		parser.NodeLambda, parser.NodeListComp, parser.NodeSetComp, parser.NodeDictComp, parser.NodeGeneratorExp:
		// These nodes increase nesting depth
		return true
	case parser.NodeElifClause, parser.NodeElseClause:
		// elif/else arms don't add nesting; they're at the same level as the
		// parent if. The AST builder chains elif arms through Orelse, so
		// counting them would inflate depth by one per arm (issue #728).
		return false
	case parser.NodeExceptHandler:
		// An except handler is an arm of its try, at the same level as the
		// try, else and finally bodies. Counting it would put handler code
		// one level deeper than its siblings (issue #891).
		return false
	default:
		return false
	}
}

// isComprehensionNode checks if a node is a comprehension type
func isComprehensionNode(node *parser.Node) bool {
	if node == nil {
		return false
	}

	switch node.Type {
	case parser.NodeListComp, parser.NodeSetComp, parser.NodeDictComp, parser.NodeGeneratorExp:
		return true
	default:
		return false
	}
}
