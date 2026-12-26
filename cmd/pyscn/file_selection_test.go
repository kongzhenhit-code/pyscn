package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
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

func TestAnalyzeScanInputs(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"a", "b", ".hidden"} {
		require.NoError(t, os.Mkdir(dir, 0o755))
	}
	for _, name := range []string{"main.py", "a/run.py", ".hidden/extra.py"} {
		require.NoError(t, os.WriteFile(name, []byte("def run(): return 1\n"), 0o644))
	}
	require.NoError(t, os.WriteFile("requirements.txt", nil, 0o644))

	type inputs struct {
		Version     int
		Anchor      string
		Directories []string
		Files       []string
		Aliases     map[string]string `json:"file_aliases"`
	}
	scan := func(targets ...string) *inputs {
		t.Helper()
		var stdout bytes.Buffer
		cmd := NewAnalyzeCmd()
		cmd.SetOut(&stdout)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"--select", "complexity", "--json", "--output", "-"}, targets...))
		require.NoError(t, cmd.Execute())
		var result struct {
			Complexity struct {
				Inputs *inputs `json:"scan_inputs"`
			} `json:"complexity"`
		}
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &result))
		return result.Complexity.Inputs
	}
	digest := func(path string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(path))) }
	root := &inputs{1, digest("."), []string{digest(".")}, []string{}, nil}
	require.Equal(t, root, scan("."))
	require.Equal(t, &inputs{1, digest("."), []string{digest("a")}, []string{}, nil}, scan("a"))
	listed := []string{digest("main.py"), digest("a/run.py")}
	slices.Sort(listed)
	require.Equal(t, &inputs{1, digest("."), []string{}, listed, nil}, scan("main.py", "a/run.py"))
	require.Equal(t, &inputs{1, digest("."), []string{digest(".")}, []string{digest(".hidden/extra.py")}, nil},
		scan(".", ".hidden/extra.py"))
	require.NoError(t, os.WriteFile("a/requirements.txt", nil, 0o644))
	require.Equal(t, &inputs{1, digest("."), []string{}, []string{digest("run.py")},
		map[string]string{digest("a/run.py"): digest("run.py")}}, scan("./a/run.py"))
	require.NoError(t, os.Remove("a/run.py"))
	require.Equal(t, root, scan("."))

	// The reader discovers its own filter root, even when the snapshot uses --config.
	require.NoError(t, os.WriteFile("ci.toml", []byte("project_root=\".\"\n"), 0o644))
	for _, dir := range []string{"a", "b"} {
		require.NoError(t, os.WriteFile(".pyscn.toml", []byte("project_root=\""+dir+"\"\n"), 0o644))
		require.Equal(t, &inputs{1, digest(dir), []string{digest("..")}, []string{}, nil},
			scan("--config", "ci.toml", "."))
		require.Nil(t, scan("--config", "ci.toml", "main.py"))
	}
}

func TestExplicitBuildSourceFingerprint(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("build", 0755))
	for _, path := range []string{"keep.py", "build/source.py", "build/extra.py", "requirements.txt"} {
		require.NoError(t, os.WriteFile(path, []byte("def f(): return 1\n"), 0644))
	}
	scan := func(target string, want int) string {
		t.Helper()
		cmd := NewAnalyzeCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"--select", "complexity", "--json", "-o", "-", target})
		require.NoError(t, cmd.Execute())
		var report struct {
			Complexity struct {
				Fingerprint string                   `json:"file_selection_fingerprint"`
				Request     domain.ComplexityRequest `json:"request"`
			} `json:"complexity"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &report))
		require.Len(t, report.Complexity.Request.Paths, want)
		return report.Complexity.Fingerprint
	}
	base := scan(".", 1)
	require.Regexp(t, "^v1:[0-9a-f]{64}$", base)
	explicit := scan("build", 2)
	require.Equal(t, "v2:"+base[3:], explicit)
	require.Equal(t, explicit, scan("./build/", 2))
	require.NoError(t, os.Chdir("build"))
	require.Equal(t, explicit, scan(".", 2))
	require.NoError(t, os.Chdir(".."))
	configure := func(pattern string) {
		settings := fmt.Sprintf("[analysis]\ninclude_patterns = [\"**/*.py\", %q]\n", pattern)
		require.NoError(t, os.WriteFile(".pyscn.toml", []byte(settings), 0644))
	}
	configure("build/source.py")
	named := scan(".", 2)
	require.Regexp(t, "^v2:[0-9a-f]{64}$", named)
	configure("./build/source.py")
	require.Equal(t, named, scan(".", 2))
	require.NoError(t, os.Remove("build/source.py"))
	require.Equal(t, named, scan(".", 1))
	configure("**/build/source.py")
	require.Regexp(t, "^v1:[0-9a-f]{64}$", scan(".", 1))
}

func TestBuildNamedFileDoesNotOptIn(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"keep.py", "build", "requirements.txt"} {
		require.NoError(t, os.WriteFile(name, []byte("pass\n"), 0644))
	}
	var out bytes.Buffer
	cmd := NewAnalyzeCmd()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--select", "complexity", "--json", "-o", "-", ".", "build"})
	require.NoError(t, cmd.Execute())
	var report struct {
		Complexity struct {
			Fingerprint string `json:"file_selection_fingerprint"`
		} `json:"complexity"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Regexp(t, "^v1:", report.Complexity.Fingerprint)
}
