package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"testing"

	"github.com/ludo-technologies/pyscn/domain"
	"github.com/stretchr/testify/require"
)

func TestAnalyzeFileSelectionFingerprint(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"entry.py", "pricing.py"} {
		require.NoError(t, os.WriteFile(name, []byte("def value(): return 1\n"), 0o644))
	}
	scan := func(target string, wantPaths ...string) string {
		t.Helper()
		var stdout bytes.Buffer
		cmd := NewAnalyzeCmd()
		cmd.SetOut(&stdout)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"--select", "complexity", "--json", "--output", "-", target})
		require.NoError(t, cmd.Execute())
		require.NotContains(t, stdout.String(), "private-filter")
		var result struct {
			SchemaVersion int `json:"schema_version"`
			Complexity    struct {
				Fingerprint string                   `json:"file_selection_fingerprint"`
				Request     domain.ComplexityRequest `json:"request"`
			} `json:"complexity"`
		}
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &result))
		require.Equal(t, 2, result.SchemaVersion)
		require.ElementsMatch(t, wantPaths, result.Complexity.Request.Paths)
		require.Regexp(t, "^v1:[0-9a-f]{64}$", result.Complexity.Fingerprint)
		return result.Complexity.Fingerprint
	}
	configure := func(patterns string) {
		t.Helper()
		require.NoError(t, os.WriteFile(".pyscn.toml", []byte("[analysis]\n"+patterns+"\n"), 0o644))
	}
	defaults := scan(".", "entry.py", "pricing.py")
	require.Equal(t, defaults, scan("entry.py", "entry.py"))
	configure(`exclude_patterns = ["pricing.py", "private-filter/**"]`)
	excluded := scan(".", "entry.py")
	require.NotEqual(t, defaults, excluded)
	require.Equal(t, excluded, scan("entry.py", "entry.py"))
	configure(`include_patterns = ["entry.py"]`)
	included := scan(".", "entry.py")
	require.NotEqual(t, defaults, included)
	require.NotEqual(t, excluded, included)

	// A file disappearing with the original rules is not a policy change.
	require.NoError(t, os.Remove(".pyscn.toml"))
	require.NoError(t, os.Remove("pricing.py"))
	require.Equal(t, defaults, scan(".", "entry.py"))
}
