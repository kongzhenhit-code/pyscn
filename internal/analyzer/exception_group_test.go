package analyzer

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExceptionGroupComplexity(t *testing.T) {
	const source = `def handle(run, report):
    try:
        run()
    except* ValueError as batch:
        for error in batch.exceptions:
            if error.args:
                report(error)
    except* OSError as group:
        report([e.errno for e in group.exceptions if e.errno])
`
	star := calculateFunctionComplexityForSource(t, source, "handle")
	ordinary := calculateFunctionComplexityForSource(t, strings.ReplaceAll(source, "except*", "except"), "handle")
	require.Equal(t, 7, ordinary.Complexity)
	require.Equal(t, 2, star.ExceptionHandlers)
	require.Equal(t, 1, star.LoopStatements)
	require.Equal(t, 1, star.IfStatements)
	require.Equal(t, ordinary.Complexity, star.Complexity)
	require.Equal(t, ordinary.CognitiveComplexity, star.CognitiveComplexity)
	require.Equal(t, 3, star.NestingDepth)
	require.Equal(t, 6, star.DeepestNestingLine)
}

func TestExceptionGroupScopes(t *testing.T) {
	source := `def outer(run):
    try:
        run()
    except* (A, B):
        def inner(x):
            if x:
                return x
    else:
        ok()
    finally:
        cleanup()
`
	outer := calculateFunctionComplexityForSource(t, source, "outer")
	require.Equal(t, 2, outer.Complexity)
	require.Equal(t, 1, outer.NestingDepth)
	inner := calculateFunctionComplexityForSource(t, source, "outer.inner")
	require.Equal(t, 2, inner.Complexity)
}

func TestExceptionGroupHandlerOrder(t *testing.T) {
	// Distinct subgroups may run any ordered subset of the three handlers.
	// Ordinary except arms remain mutually exclusive. Only success runs else.
	const source = `try:
    run()
except* A:
    first()
except* B:
    second()
except* C:
    third()
else:
    success()
finally:
    cleanup()
`
	for _, tc := range []struct {
		keyword string
		want    []string
	}{
		{"except*", []string{"ok", "1", "2", "3", "12", "13", "23", "123"}},
		{"except", []string{"ok", "1", "2", "3"}},
	} {
		t.Run(tc.keyword, func(t *testing.T) {
			tree := parseSource(t, strings.ReplaceAll(source, "except*", tc.keyword))
			cfg, err := NewCFGBuilder().Build(tree)
			require.NoError(t, err)
			var paths []string
			var visit func(*BasicBlock, string, int)
			visit = func(block *BasicBlock, path string, depth int) {
				require.Less(t, depth, 20, "cycle in straight-line handler sequence")
				switch {
				case strings.HasPrefix(block.Label, LabelFinallyBlock+"_"):
					paths = append(paths, path)
					return
				case strings.HasPrefix(block.Label, LabelTryElse+"_"):
					path += "ok"
				case strings.HasPrefix(block.Label, LabelExceptBlock+"_"):
					number, _, _ := strings.Cut(strings.TrimPrefix(block.Label, LabelExceptBlock+"_"), "_")
					path += number
				}
				for _, edge := range block.Successors {
					visit(edge.To, path, depth+1)
				}
			}
			visit(cfg.Entry, "", 0)
			require.ElementsMatch(t, tc.want, paths)
		})
	}
}

func TestExceptionGroupHeaderDecision(t *testing.T) {
	for _, keyword := range []string{"except", "except*"} {
		source := "def handle():\n    try:\n        run()\n    " + keyword + " (A if flag else B) as err:\n        log(err)\n"
		require.Equal(t, 3, calculateFunctionComplexityForSource(t, source, "handle").Complexity, keyword)
	}
}

func TestExceptionGroupRaiseDoesNotReenterHandlers(t *testing.T) {
	tree := parseSource(t, `try:
    run()
except* A:
    raise
except* B:
    recover()
`)
	cfg, err := NewCFGBuilder().Build(tree)
	require.NoError(t, err)
	var first, second *BasicBlock
	for _, block := range cfg.Blocks {
		if strings.HasPrefix(block.Label, LabelExceptBlock+"_1_") {
			first = block
		}
		if strings.HasPrefix(block.Label, LabelExceptBlock+"_2_") {
			second = block
		}
	}
	require.NotNil(t, first)
	require.NotNil(t, second)
	seen := map[*BasicBlock]bool{}
	var visit func(*BasicBlock)
	visit = func(block *BasicBlock) {
		if seen[block] {
			return
		}
		seen[block] = true
		for _, edge := range block.Successors {
			require.NotSame(t, first, edge.To)
			visit(edge.To)
		}
	}
	visit(first)
	require.True(t, seen[second])
	require.True(t, seen[cfg.Exit])
}
