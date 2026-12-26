package analyzer

import (
	"context"
	"testing"

	"github.com/ludo-technologies/pyscn/internal/parser"
)

func TestCalculateMaxNestingDepth_NilNode(t *testing.T) {
	result := CalculateMaxNestingDepth(nil)

	if result.MaxDepth != 0 {
		t.Errorf("Expected max depth 0 for nil node, got %d", result.MaxDepth)
	}
}

func TestCalculateMaxNestingDepth_SimpleFunction(t *testing.T) {
	// Create a simple function with no nesting
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "simple_func",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   3,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeReturn,
				Location: parser.Location{
					StartLine: 2,
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 0 {
		t.Errorf("Expected max depth 0 for simple function, got %d", result.MaxDepth)
	}
	if result.FunctionName != "simple_func" {
		t.Errorf("Expected function name 'simple_func', got '%s'", result.FunctionName)
	}
}

func TestCalculateMaxNestingDepth_SingleIfStatement(t *testing.T) {
	// Create a function with a single if statement (depth 1)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "func_with_if",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   5,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeIf,
				Location: parser.Location{
					StartLine: 2,
				},
				Body: []*parser.Node{
					{
						Type: parser.NodeReturn,
						Location: parser.Location{
							StartLine: 3,
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 1 {
		t.Errorf("Expected max depth 1 for single if statement, got %d", result.MaxDepth)
	}
	if result.DeepestNestingLine != 2 {
		t.Errorf("Expected deepest nesting at line 2, got %d", result.DeepestNestingLine)
	}
}

func TestCalculateMaxNestingDepth_NestedIfStatements(t *testing.T) {
	// Create a function with nested if statements (depth 3)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "nested_ifs",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   10,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeIf,
				Location: parser.Location{
					StartLine: 2,
				},
				Body: []*parser.Node{
					{
						Type: parser.NodeIf,
						Location: parser.Location{
							StartLine: 3,
						},
						Body: []*parser.Node{
							{
								Type: parser.NodeIf,
								Location: parser.Location{
									StartLine: 4,
								},
								Body: []*parser.Node{
									{
										Type: parser.NodeReturn,
										Location: parser.Location{
											StartLine: 5,
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 3 {
		t.Errorf("Expected max depth 3 for nested if statements, got %d", result.MaxDepth)
	}
	if result.DeepestNestingLine != 4 {
		t.Errorf("Expected deepest nesting at line 4, got %d", result.DeepestNestingLine)
	}
}

func TestCalculateMaxNestingDepth_ForAndWhileLoop(t *testing.T) {
	// Create a function with for loop nested inside while loop (depth 2)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "nested_loops",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   8,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeWhile,
				Location: parser.Location{
					StartLine: 2,
				},
				Body: []*parser.Node{
					{
						Type: parser.NodeFor,
						Location: parser.Location{
							StartLine: 3,
						},
						Body: []*parser.Node{
							{
								Type: parser.NodePass,
								Location: parser.Location{
									StartLine: 4,
								},
							},
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 2 {
		t.Errorf("Expected max depth 2 for nested loops, got %d", result.MaxDepth)
	}
}

func TestCalculateMaxNestingDepth_TryExcept(t *testing.T) {
	// Create a function with try-except (depth 1: the handler is an arm of the try)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "try_except_func",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   8,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeTry,
				Location: parser.Location{
					StartLine: 2,
				},
				Body: []*parser.Node{
					{
						Type: parser.NodePass,
						Location: parser.Location{
							StartLine: 3,
						},
					},
				},
				Handlers: []*parser.Node{
					{
						Type: parser.NodeExceptHandler,
						Location: parser.Location{
							StartLine: 4,
						},
						Body: []*parser.Node{
							{
								Type: parser.NodePass,
								Location: parser.Location{
									StartLine: 5,
								},
							},
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	// The except handler is an arm of the try, not one more level.
	if result.MaxDepth != 1 {
		t.Errorf("Expected max depth 1 for try-except, got %d", result.MaxDepth)
	}
}

// Regression test for issue #891: code in an except block must sit at the same
// depth as code in the try, else and finally blocks of the same statement.
func TestCalculateMaxNestingDepth_TryArmsShareDepth(t *testing.T) {
	source := `def a_try_body(x):
    try:
        if x:
            x.go()
    except ValueError:
        pass


def b_except_body(x):
    try:
        x.go()
    except ValueError:
        if x:
            x.stop()


def c_else_body(x):
    try:
        x.go()
    except ValueError:
        pass
    else:
        if x:
            x.stop()


def d_finally_body(x):
    try:
        x.go()
    finally:
        if x:
            x.stop()
`

	p := parser.New()
	parseResult, err := p.Parse(context.Background(), []byte(source))
	if err != nil {
		t.Fatalf("Failed to parse source: %v", err)
	}

	wantDeepestLine := map[string]int{
		"a_try_body":     3,
		"b_except_body":  13,
		"c_else_body":    23,
		"d_finally_body": 31,
	}

	seen := 0
	for _, stmt := range parseResult.AST.Body {
		wantLine, ok := wantDeepestLine[stmt.Name]
		if stmt.Type != parser.NodeFunctionDef || !ok {
			continue
		}
		seen++

		result := CalculateMaxNestingDepth(stmt)
		if result.MaxDepth != 2 {
			t.Errorf("%s: expected max depth 2, got %d", stmt.Name, result.MaxDepth)
		}
		if result.DeepestNestingLine != wantLine {
			t.Errorf("%s: expected deepest nesting line %d, got %d", stmt.Name, wantLine, result.DeepestNestingLine)
		}
	}
	if seen != len(wantDeepestLine) {
		t.Fatalf("Expected %d functions in parsed AST, found %d", len(wantDeepestLine), seen)
	}
}

func TestCalculateMaxNestingDepth_WithStatement(t *testing.T) {
	// Create a function with nested with statements (depth 2)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "with_func",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   6,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeWith,
				Location: parser.Location{
					StartLine: 2,
				},
				Body: []*parser.Node{
					{
						Type: parser.NodeWith,
						Location: parser.Location{
							StartLine: 3,
						},
						Body: []*parser.Node{
							{
								Type: parser.NodePass,
								Location: parser.Location{
									StartLine: 4,
								},
							},
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 2 {
		t.Errorf("Expected max depth 2 for nested with statements, got %d", result.MaxDepth)
	}
}

func TestCalculateMaxNestingDepth_ComplexNesting(t *testing.T) {
	// Create a function with complex nesting: if > for > while > try (depth 4)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "complex_func",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   15,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeIf,
				Location: parser.Location{
					StartLine: 2,
				},
				Body: []*parser.Node{
					{
						Type: parser.NodeFor,
						Location: parser.Location{
							StartLine: 3,
						},
						Body: []*parser.Node{
							{
								Type: parser.NodeWhile,
								Location: parser.Location{
									StartLine: 4,
								},
								Body: []*parser.Node{
									{
										Type: parser.NodeTry,
										Location: parser.Location{
											StartLine: 5,
										},
										Body: []*parser.Node{
											{
												Type: parser.NodePass,
												Location: parser.Location{
													StartLine: 6,
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 4 {
		t.Errorf("Expected max depth 4 for complex nesting, got %d", result.MaxDepth)
	}
}

func TestCalculateMaxNestingDepth_ListComprehension(t *testing.T) {
	// Create a function with list comprehension (depth 1)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "comprehension_func",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   3,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeReturn,
				Location: parser.Location{
					StartLine: 2,
				},
				Children: []*parser.Node{
					{
						Type: parser.NodeListComp,
						Location: parser.Location{
							StartLine: 2,
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 1 {
		t.Errorf("Expected max depth 1 for list comprehension, got %d", result.MaxDepth)
	}
}

func TestCalculateMaxNestingDepth_LambdaExpression(t *testing.T) {
	// Create a function with lambda expression (depth 1)
	funcNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "lambda_func",
		Location: parser.Location{
			StartLine: 1,
			EndLine:   3,
		},
		Body: []*parser.Node{
			{
				Type: parser.NodeReturn,
				Location: parser.Location{
					StartLine: 2,
				},
				Children: []*parser.Node{
					{
						Type: parser.NodeLambda,
						Location: parser.Location{
							StartLine: 2,
						},
					},
				},
			},
		},
	}

	result := CalculateMaxNestingDepth(funcNode)

	if result.MaxDepth != 1 {
		t.Errorf("Expected max depth 1 for lambda expression, got %d", result.MaxDepth)
	}
}

func TestCalculateMaxNestingDepth_StopsAtNestedScopes(t *testing.T) {
	functionNode := &parser.Node{
		Type: parser.NodeFunctionDef,
		Name: "outer",
		Body: []*parser.Node{{
			Type: parser.NodeClassDef,
			Name: "Config",
			Body: []*parser.Node{{
				Type: parser.NodeIf,
				Body: []*parser.Node{{Type: parser.NodeWhile}},
			}},
		}},
	}

	result := CalculateMaxNestingDepth(functionNode)
	if result.MaxDepth != 0 {
		t.Fatalf("outer nesting depth = %d, want 0", result.MaxDepth)
	}
}

// Regression test for issue #728: a flat if/elif chain must not count each
// elif arm as one more nesting level. The AST builder chains elif arms through
// Orelse, so the arms are structurally nested even though the source is flat.
func TestCalculateMaxNestingDepth_ElifChainStaysFlat(t *testing.T) {
	source := `def dispatch(kind):
    if kind == "a":
        return 1
    elif kind == "b":
        return 2
    elif kind == "c":
        return 3
    elif kind == "d":
        return 4
    elif kind == "e":
        if kind:
            return 5
    else:
        return 6
    raise NotImplementedError
`

	p := parser.New()
	parseResult, err := p.Parse(context.Background(), []byte(source))
	if err != nil {
		t.Fatalf("Failed to parse source: %v", err)
	}

	var funcNode *parser.Node
	for _, stmt := range parseResult.AST.Body {
		if stmt.Type == parser.NodeFunctionDef && stmt.Name == "dispatch" {
			funcNode = stmt
		}
	}
	if funcNode == nil {
		t.Fatal("Function 'dispatch' not found in parsed AST")
	}

	result := CalculateMaxNestingDepth(funcNode)

	// The only real nesting is the if inside the last elif arm (depth 2).
	if result.MaxDepth != 2 {
		t.Errorf("Expected max depth 2 for flat elif chain with one nested if, got %d", result.MaxDepth)
	}
}

func TestIsNestingNode(t *testing.T) {
	tests := []struct {
		name     string
		nodeType parser.NodeType
		expected bool
	}{
		{"If statement", parser.NodeIf, true},
		{"For loop", parser.NodeFor, true},
		{"While loop", parser.NodeWhile, true},
		{"With statement", parser.NodeWith, true},
		{"Try statement", parser.NodeTry, true},
		{"Except handler", parser.NodeExceptHandler, false},
		{"Lambda", parser.NodeLambda, true},
		{"List comprehension", parser.NodeListComp, true},
		{"Dict comprehension", parser.NodeDictComp, true},
		{"Nested function", parser.NodeFunctionDef, false},
		{"Nested class", parser.NodeClassDef, false},
		{"Async function", parser.NodeAsyncFunctionDef, false},
		{"Return statement", parser.NodeReturn, false},
		{"Pass statement", parser.NodePass, false},
		{"Assign statement", parser.NodeAssign, false},
		{"Else clause", parser.NodeElseClause, false},
		{"Elif clause", parser.NodeElifClause, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := &parser.Node{Type: tt.nodeType}
			result := isNestingNode(node)
			if result != tt.expected {
				t.Errorf("isNestingNode(%s) = %v, expected %v", tt.nodeType, result, tt.expected)
			}
		})
	}
}

func TestNestingDepthParsedExpressions(t *testing.T) {
	tests := []struct {
		name, body  string
		depth, line int
	}{
		{"ordinary", "return list(xs)", 0, 0},
		{"return", "return [x for x in xs]", 1, 2},
		{"assignment", "out = {str(x): x for x in xs}", 1, 2},
		{"argument", "return list(x for x in xs)", 1, 2},
		{"keyword", "return dict(result={x for x in xs})", 1, 2},
		{"attribute", "return [x for x in xs].count(0)", 1, 2},
		{"lambda body", "return lambda: [x for x in xs]", 2, 2},
		{"left operand", "return [x for x in xs] + []", 1, 2},
		{"right operand", "return [] + [x for x in xs]", 1, 2},
		{"dictionary unpacking", "return {**{x: list(v for v in x) for x in xs}}", 2, 2},
		{"multiple clauses", "return [x for row in xs if row for x in row if x]", 1, 2},
		{"if test", "if any(x for x in xs):\n        pass", 1, 2},
		{"for iterator", "for item in list(x for x in xs):\n        pass", 1, 2},
		{"loop body", "for row in xs:\n        collect(result=[v for v in row])", 2, 3},
		{"elif conditions", "if xs:\n        pass\n    elif [a for a in xs]:\n        pass\n    elif any(x for x in xs):\n        pass", 1, 2},
		{"nested elif condition", "if xs:\n        if xs[0]:\n            pass\n        elif any(x for x in xs):\n            pass", 2, 3},
		{"elif nested body", "if xs:\n        pass\n    elif [x for x in xs]:\n        if xs:\n            return lambda: xs", 3, 6},
		{"explicit if in else", "if xs:\n        pass\n    else:\n        if any(x for x in xs):\n            pass", 2, 5},
		{"elif tied header", "if xs:\n        pass\n    elif [[x for x in row] for row in xs]:\n        return lambda: xs", 2, 4},
		{"elif body", "if xs:\n        pass\n    elif not xs:\n        return lambda: xs", 2, 5},
		{"except body", "try:\n        pass\n    except Exception:\n        return [x for x in xs]", 2, 5},
		// A filter may be visited before the element even though it appears later.
		{"equal depth", "return [\n        [v for v in row]\n        for row in xs\n        if any(v for v in row)\n    ]", 2, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scope := parseSource(t, "def f(xs):\n    "+tc.body+"\n").Body[0]
			got := CalculateMaxNestingDepth(scope)
			if got.MaxDepth != tc.depth || got.DeepestNestingLine != tc.line {
				t.Fatalf("depth %d at line %d, want %d at line %d", got.MaxDepth, got.DeepestNestingLine, tc.depth, tc.line)
			}
		})
	}
}

func TestNestingDepthParsedScopeBoundaries(t *testing.T) {
	root := parseSource(t, `def outer(xs):
    def inner():
        return [x for x in xs]
    async def fetch():
        return lambda: list(x for x in xs)
    class Values:
        items = {x for x in xs}
    return inner()
`)
	outer := root.Body[0]
	for scope, want := range map[*parser.Node]int{
		root: 0, outer: 0, outer.Body[0]: 1, outer.Body[1]: 2, outer.Body[2]: 1,
	} {
		if got := CalculateMaxNestingDepth(scope); got.MaxDepth != want {
			t.Errorf("%s: depth %d, want %d", scope, got.MaxDepth, want)
		}
	}
}

func TestNestingDepthAliasedHeader(t *testing.T) {
	scope := parseSource(t, `def f(xs):
    if [x for x in xs]:
        pass
    for x in [y for y in xs]:
        pass
`).Body[0]
	// A structural child can also be exposed through a generic slot.
	branch, loop := scope.Body[0], scope.Body[1]
	branch.Children = append(branch.Children, branch.Test)
	loop.Children = append(loop.Children, loop.Iter)
	if got := CalculateMaxNestingDepth(scope); got.MaxDepth != 1 || got.DeepestNestingLine != 2 {
		t.Fatalf("aliased headers changed the depth: %+v", got)
	}
}
