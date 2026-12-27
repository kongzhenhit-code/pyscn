package parser

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchTupleSubject(t *testing.T) {
	for _, tt := range []struct {
		subject string
		kinds   []NodeType
	}{
		{"value,", []NodeType{NodeName}},
		{"a, b", []NodeType{NodeName, NodeName}},
		{"a, b,", []NodeType{NodeName, NodeName}},
		{"(a, b), c", []NodeType{NodeTuple, NodeName}},
		{"a, call(x, y), table[key]", []NodeType{NodeName, NodeCall, NodeSubscript}},
		{"a, b if ok else c", []NodeType{NodeName, NodeIfExp}},
		{"a, x := fetch(y)", []NodeType{NodeName, NodeNamedExpr}},
		{"a, *xs, *ys", []NodeType{NodeName, NodeStarred, NodeStarred}},
		{"*xs,", []NodeType{NodeStarred}},
		{"a, *obj.items()[i], *xs + ys", []NodeType{NodeName, NodeStarred, NodeStarred}},
		{"(a, *[v for v in xs])", []NodeType{NodeName, NodeStarred}},
		{"(a, *xs)", []NodeType{NodeName, NodeStarred}},
		{"(a, # note\n b,)", []NodeType{NodeName, NodeName}},
		{"a, \\\n    b, c,", []NodeType{NodeName, NodeName, NodeName}},
	} {
		t.Run(tt.subject, func(t *testing.T) {
			result, err := New().Parse(context.Background(), []byte("match "+tt.subject+":\n    case _: pass\n"))
			require.NoError(t, err)
			lines := strings.Split("match "+tt.subject, "\n")
			for _, tree := range []*Node{result.AST, CloneNode(result.AST), result.AST.Copy()} {
				stmt := tree.Body[0]
				require.Len(t, stmt.Body, 1)
				subject := stmt.Test
				require.NotNil(t, subject)
				require.Equal(t, NodeTuple, subject.Type)
				require.Equal(t, Location{StartLine: 1, StartCol: 6, EndLine: len(lines), EndCol: len(lines[len(lines)-1])}, subject.Location)
				require.Len(t, subject.Children, len(tt.kinds))
				for i, part := range subject.Children {
					require.Equal(t, tt.kinds[i], part.Type)
					require.Same(t, subject, part.Parent)
				}
			}
		})
	}
}

func TestMatchSingleSubject(t *testing.T) {
	for _, tt := range []struct {
		subject string
		want    NodeType
	}{
		{"value", NodeName},
		{"call(a, b)", NodeCall},
		{"[a, b]", NodeList},
		{"lambda a,b: a", NodeLambda},
		{"table[key]", NodeSubscript},
		{"x := read()", NodeNamedExpr},
	} {
		result, err := New().Parse(context.Background(), []byte("match "+tt.subject+":\n    case _: pass\n"))
		require.NoError(t, err, tt.subject)
		require.Equal(t, tt.want, result.AST.Body[0].Test.Type, tt.subject)
	}
}

func TestMatchInvalidStarredSubject(t *testing.T) {
	for _, subject := range []string{"*xs", "*f()", "(*f())", "(*xs)", "(*xs),", "a, (*xs)", "a, **xs"} {
		_, err := New().Parse(context.Background(), []byte("match "+subject+":\n    case _: pass\n"))
		require.Error(t, err, subject)
	}
}

func TestMatchUnpackCallResult(t *testing.T) {
	for _, subject := range []string{"a, *fetch(x, y)", "(a, *fetch(x, y))"} {
		src := "match " + subject + ":\n    case _: pass\n"
		result, err := New().Parse(context.Background(), []byte(src))
		require.NoError(t, err)
		star := result.AST.Body[0].Test.Children[1]
		require.Equal(t, NodeStarred, star.Type)
		require.Len(t, star.Children, 1)
		call := star.Children[0]
		require.Equal(t, NodeCall, call.Type)
		name, ok := call.Value.(*Node)
		require.True(t, ok)
		require.Equal(t, NodeName, name.Type)
		require.Equal(t, "fetch", name.Name)
		require.Len(t, call.Args, 2)
		require.Equal(t, strings.Index(src, "fetch"), call.Location.StartCol)
	}
}
