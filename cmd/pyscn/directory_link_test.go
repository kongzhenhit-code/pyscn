package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ludo-technologies/pyscn/domain"
	"github.com/stretchr/testify/require"
)

func TestDirectoryLinkSelection(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.WriteFile("requirements.txt", nil, 0o644))
	require.NoError(t, os.WriteFile("entry.py", []byte("def entry(): pass\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(target, "fee.py"), []byte("def fee(x): return 1 if x else 0\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(target, "types.pyi"), []byte("def rate() -> int: ...\n"), 0o644))
	if err := os.Symlink(target, "pkg"); err != nil {
		t.Skipf("cannot create directory symlink: %v", err)
	}
	t.Run("gate", func(t *testing.T) {
		var stderr bytes.Buffer
		cmd := NewCheckCmd()
		cmd.SetOut(io.Discard)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--select", "complexity", "--max-complexity", "1", "entry.py", "pkg"})
		require.Error(t, cmd.Execute())
		require.Contains(t, stderr.String(), "fee.py:1:1: fee is too complex")
	})
	for _, paths := range [][]string{{"entry.py", "pkg"}, {"pkg", "entry.py", "pkg/", "./pkg", "pkg/fee.py"}} {
		var output bytes.Buffer
		cmd := NewAnalyzeCmd()
		cmd.SetOut(&output)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"--select", "complexity,deps", "--json", "-o", "-"}, paths...))
		require.NoError(t, cmd.Execute())
		var report domain.AnalyzeResponse
		require.NoError(t, json.Unmarshal(output.Bytes(), &report))
		require.Empty(t, report.Diagnostics)
		require.Regexp(t, "^v2:[0-9a-f]{64}$", report.Complexity.FileSelectionFingerprint)
		require.ElementsMatch(t, []string{"entry.py", filepath.Join("pkg", "fee.py")}, report.Complexity.Request.Paths)
		require.Equal(t, 3, report.System.Summary.TotalModules)
	}
}
