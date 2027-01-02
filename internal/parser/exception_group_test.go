package parser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseExceptionGroupHandlers(t *testing.T) {
	result, err := New().Parse(context.Background(), []byte(`try:
    work()
except* errors.Invalid as batch:  # one group
    report(batch)
except* (KeyError, IndexError):
    pass
`))
	require.NoError(t, err)
	for _, tree := range []*Node{result.AST, CloneNode(result.AST), result.AST.Copy()} {
		stmt := tree.Body[0]
		require.True(t, stmt.IsTryStar)
		require.Len(t, stmt.Handlers, 2)
		first := stmt.Handlers[0]
		require.Equal(t, "batch", first.Name)
		require.Equal(t, "errors.Invalid", exprText(first.Value.(*Node)))
		require.Len(t, first.Body, 1)
		require.Equal(t, 4, first.Body[0].Location.StartLine)
		require.Equal(t, NodeTuple, stmt.Handlers[1].Value.(*Node).Type)
	}
}

func TestExceptionGroupHeaderValidation(t *testing.T) {
	for _, header := range []string{"except*:", "except* A, B as group:", "except* A,,B:"} {
		_, err := New().Parse(context.Background(), []byte("try:\n    run()\n"+header+"\n    pass\n"))
		require.Error(t, err, header)
	}
}

func TestExceptionGroupBracketlessTypes(t *testing.T) {
	result, err := New().Parse(context.Background(), []byte("try:\n    work()\nexcept* A, B, C:\n    pass\n"))
	require.NoError(t, err)
	stmt := result.AST.Body[0]
	require.Len(t, stmt.Handlers, 1)
	types := stmt.Handlers[0].Value.(*Node)
	require.Equal(t, NodeTuple, types.Type)
	require.Len(t, types.Children, 3)
	for i, name := range []string{"A", "B", "C"} {
		require.Equal(t, name, types.Children[i].Name)
	}
}

func TestExceptionGroupSeparateStar(t *testing.T) {
	src := "try:\n    run()\nexcept * ValueError as errors:\n    pass\nexcept * OSError:\n    pass\n"
	p := New()
	result, err := p.Parse(context.Background(), []byte(src))
	require.NoError(t, err)
	stmt := result.AST.Body[0]
	require.True(t, stmt.IsTryStar)
	require.Equal(t, "errors", stmt.Handlers[0].Name)
	require.Equal(t, "ValueError", stmt.Handlers[0].Value.(*Node).Name)
	require.Equal(t, "OSError", stmt.Handlers[1].Value.(*Node).Name)
	for _, mixed := range []string{"except ValueError:\n    pass\nexcept * OSError:", "except * ValueError:\n    pass\nexcept OSError:"} {
		_, err := p.Parse(context.Background(), []byte("try:\n    run()\n"+mixed+"\n    pass\n"))
		require.Error(t, err)
	}
}
