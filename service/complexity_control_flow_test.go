package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ludo-technologies/pyscn/domain"
	"github.com/stretchr/testify/require"
)

func TestControlFlowRevision(t *testing.T) {
	ctx := context.Background()
	path := createTestFile(t, t.TempDir(), "pick.py", `def pick(rows, default):
    for row in rows:
        if row.active:
            break
    else:
        if default:
            return default
        return None
    return row
`)
	service := NewComplexityService()
	req := newDefaultComplexityRequest(path)
	normal, err := service.Analyze(ctx, req)
	require.NoError(t, err)
	snapshot := BuildProjectSnapshot(ctx, req.Paths)
	req.MinComplexity = 10
	hidden, err := service.AnalyzeSnapshot(ctx, snapshot, req)
	require.NoError(t, err)
	require.Empty(t, hidden.Functions)

	for _, result := range []*domain.ComplexityResponse{normal, hidden} {
		require.Equal(t, 4, result.Summary.MaxComplexity)
		serialized, err := json.Marshal(domain.AnalyzeResponse{SchemaVersion: domain.AnalyzeSchemaVersion, Complexity: result})
		require.NoError(t, err)
		var got struct {
			Complexity struct {
				Revision int `json:"cyclomatic_revision"`
			} `json:"complexity"`
		}
		require.NoError(t, json.Unmarshal(serialized, &got))
		require.Equal(t, 7, got.Complexity.Revision)
	}
}

func TestLegacyControlFlowRevisionIsUnknown(t *testing.T) {
	var old domain.ComplexityResponse
	require.NoError(t, json.Unmarshal([]byte(`{"version":"dev","functions":[]}`), &old))
	raw, err := json.Marshal(old)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "cyclomatic_revision")
	ctx := context.Background()
	empty, err := NewComplexityService().AnalyzeSnapshot(ctx, BuildProjectSnapshot(ctx, nil), newDefaultComplexityRequest())
	require.NoError(t, err)
	raw, err = json.Marshal(empty)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "cyclomatic_revision")
}
