package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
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

	// Explicit configuration controls the filter root as well as the snapshot.
	require.NoError(t, os.WriteFile("ci.toml", []byte("project_root=\".\"\n"), 0o644))
	for _, dir := range []string{"a", "b"} {
		require.NoError(t, os.WriteFile(".pyscn.toml", []byte("project_root=\""+dir+"\"\n"), 0o644))
		require.Equal(t, &inputs{1, digest(dir), []string{digest("..")}, []string{}, nil},
			scan("."))
		require.Nil(t, scan("main.py"))
		require.Equal(t, root, scan("--config", "ci.toml", "."))
		require.Equal(t, &inputs{1, digest("."), []string{}, []string{digest("main.py")}, nil},
			scan("--config", "ci.toml", "main.py"))
	}
}

func TestConfiguredProjectRootSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll("src/pkg", 0o755))
	require.NoError(t, os.Mkdir("ci", 0o755))
	write := func(name, contents string) {
		t.Helper()
		require.NoError(t, os.WriteFile(name, []byte(contents), 0o644))
	}
	write("requirements.txt", "")
	write("src/entry.py", "def start(): return 1\n")
	write("src/pkg/logic_test.py", "def run(x): return 1 if x else 2\n")
	write("src/pkg/types.pyi", "def signature(x: int) -> int: ...\n")
	write("src/pkg/generated.py", "def skip(): return 0\n")

	// A wrong root still selects entry.py and can silently pass the gate.
	for _, tc := range []struct {
		name, root, include, exclude string
		wantLogic                    bool
	}{
		{"include", "../src", "pkg/*.py", "pkg/generated.py", true},
		{"exclude", "../src", "**/*.py", "pkg/*.py", false},
		{"infer without root", "", "src/pkg/*.py", "src/pkg/generated.py", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fmt.Sprintf("[analysis]\ninclude_patterns = [\"entry.py\", %q]\nexclude_patterns = [%q]\n", tc.include, tc.exclude)
			if tc.root != "" {
				cfg = fmt.Sprintf("project_root = %q\n", tc.root) + cfg
			}
			write("ci/audit.toml", cfg)
			t.Run("analyze", func(t *testing.T) {
				var output bytes.Buffer
				cmd := NewAnalyzeCmd()
				cmd.SetOut(&output)
				cmd.SetErr(io.Discard)
				cmd.SetArgs([]string{"--select", "complexity,deps", "--config", "ci/audit.toml", "--json", "-o", "-", "."})
				require.NoError(t, cmd.Execute())
				var report domain.AnalyzeResponse
				require.NoError(t, json.Unmarshal(output.Bytes(), &report))
				require.NotNil(t, report.Complexity)
				require.NotNil(t, report.Complexity.Request)
				require.NotNil(t, report.System)
				require.NotNil(t, report.System.DependencyAnalysis)
				paths := []string{filepath.Join("src", "entry.py")}
				modules := []string{"entry"}
				if tc.wantLogic {
					paths = append(paths, filepath.Join("src", "pkg", "logic_test.py"))
					modules = append(modules, "pkg.logic_test", "pkg.types")
				}
				require.ElementsMatch(t, paths, report.Complexity.Request.Paths)
				require.ElementsMatch(t, modules, slices.Collect(maps.Keys(report.System.DependencyAnalysis.ModuleMetrics)))
			})
			t.Run("check", func(t *testing.T) {
				var stderr bytes.Buffer
				cmd := NewCheckCmd()
				cmd.SetErr(&stderr)
				cmd.SetOut(io.Discard)
				cmd.SetArgs([]string{"--select", "complexity", "--max-complexity", "1", "--config", "ci/audit.toml", "."})
				err := cmd.Execute()
				if tc.wantLogic {
					require.Error(t, err)
					require.Contains(t, stderr.String(), "logic_test.py:1:1: run is too complex")
				} else {
					require.NoError(t, err)
				}
			})
		})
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

func TestExplicitFileSelectionWarnings(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("pkg", 0o755))
	for _, name := range []string{"entry.py", "pkg/logic_test.py", "pkg/source.py", "pkg/stub.pyi", "pkg/stub_test.pyi", "readme.txt"} {
		require.NoError(t, os.WriteFile(name, []byte("def run(): return 1\n"), 0o644))
	}
	const excluded = `skipping explicit input "pkg/logic_test.py": matched exclude_patterns rule "*_test.py"`
	const unmatched = `skipping explicit input "pkg/stub.pyi": no matching include_patterns rule`
	for _, tt := range []struct {
		name            string
		args            []string
		config, warning string
		check, fail     bool
	}{
		{name: "all excluded", args: []string{"--select", "complexity", "pkg/logic_test.py"}, warning: excluded, fail: true},
		{name: "mixed", args: []string{"--select", "complexity", "entry.py", "pkg/logic_test.py", "./pkg/logic_test.py"}, warning: excluded},
		{name: "directory", args: []string{"--select", "complexity", "."}},
		{name: "not Python", args: []string{"--select", "complexity", "entry.py", "readme.txt"}},
		{name: "implementation only", args: []string{"--select", "complexity", "entry.py", "pkg/stub.pyi"}, warning: unmatched},
		{name: "module stub", args: []string{"--select", "complexity,deps", "entry.py", "pkg/stub.pyi"}},
		{name: "module exclusion", args: []string{"--select", "deps", "entry.py", "pkg/stub_test.pyi"}, warning: `skipping explicit input "pkg/stub_test.pyi": matched exclude_patterns rule "*_test.pyi"`},
		{name: "module-specific exclusion", args: []string{"--select", "deps", "entry.py", "pkg/stub_test.pyi"}, config: `include_patterns = ["**/*.py", "**/*.pyi"]`, warning: `skipping explicit input "pkg/stub_test.pyi" in module analysis: matched exclude_patterns rule "*_test.pyi"`},
		{name: "mixed module-specific exclusion", args: []string{"--select", "complexity,deps", "entry.py", "pkg/stub_test.pyi"}, config: `include_patterns = ["**/*.py", "**/*.pyi"]`, warning: `skipping explicit input "pkg/stub_test.pyi" in module analysis: matched exclude_patterns rule "*_test.pyi"`},
		{name: "custom include", args: []string{"--select", "complexity", "entry.py", "pkg/source.py"}, config: `include_patterns = ["entry.py"]`, warning: `skipping explicit input "pkg/source.py": no matching include_patterns rule`},
		{name: "custom exclusion", args: []string{"--select", "complexity", "entry.py", "pkg/source.py"}, config: `exclude_patterns = ["pkg/*.py", "private-filter/**"]`, warning: `skipping explicit input "pkg/source.py": matched exclude_patterns rule "pkg/*.py"`},
		{name: "check", check: true, args: []string{"--select", "complexity", "entry.py", "pkg/logic_test.py"}, warning: excluded},
		{name: "check quiet", check: true, args: []string{"--select", "complexity", "--quiet", "entry.py", "pkg/logic_test.py"}},
		{name: "check empty", check: true, args: []string{"--select", "complexity", "pkg/logic_test.py"}, warning: excluded, fail: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(".pyscn.toml", []byte("[analysis]\n"+tt.config+"\n"), 0o644))
			cmd := NewAnalyzeCmd()
			args := tt.args
			if tt.check {
				cmd = NewCheckCmd()
			} else {
				args = append([]string{"--json", "--output", "-"}, args...)
			}
			var stdout, stderr bytes.Buffer
			cmd.SetArgs(args)
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			err := cmd.Execute()
			if tt.fail {
				require.Error(t, err)
				require.Contains(t, stderr.String(), "no Python files found")
			} else {
				require.NoError(t, err)
				if !tt.check {
					require.True(t, json.Valid(stdout.Bytes()), stdout.String())
				}
			}
			require.NotContains(t, stdout.String(), "skipping explicit input")
			require.NotContains(t, stderr.String(), "private-filter")
			if tt.warning == "" {
				require.NotContains(t, stderr.String(), "skipping explicit input")
			} else {
				require.Contains(t, stderr.String(), tt.warning)
				require.Equal(t, 1, bytes.Count(stderr.Bytes(), []byte("skipping explicit input")))
			}
		})
	}
}

func TestAnalyzeOverlappingFileAlias(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.Mkdir("pkg", 0o755))
	require.NoError(t, os.WriteFile("requirements.txt", nil, 0o644))
	relative := filepath.Join("pkg", "cost.py")
	absolute := filepath.Join(root, relative)
	require.NoError(t, os.WriteFile(relative, []byte("def cost(): return 1\n"), 0o644))
	digest := func(path string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.ToSlash(path)))) }
	for _, paths := range [][]string{{".", absolute}, {root, relative}, {relative, absolute}, {absolute, "pkg", "."}} {
		var output bytes.Buffer
		cmd := NewAnalyzeCmd()
		cmd.SetOut(&output)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"--select", "complexity,deps", "--json", "-o", "-"}, paths...))
		require.NoError(t, cmd.Execute())
		var report struct {
			Complexity struct {
				Inputs    *domain.ScanInputs `json:"scan_inputs"`
				Functions []struct {
					Path string `json:"file_path"`
				} `json:"functions"`
			} `json:"complexity"`
		}
		require.NoError(t, json.Unmarshal(output.Bytes(), &report))
		inputs := report.Complexity.Inputs
		require.NotNil(t, inputs)
		require.Equal(t, []string{digest(relative)}, inputs.Files)
		require.Len(t, report.Complexity.Functions, 2)
		for _, fn := range report.Complexity.Functions {
			if alias := digest(filepath.Clean(fn.Path)); alias != digest(relative) {
				require.Equal(t, map[string]string{alias: digest(relative)}, inputs.FileAliases, paths)
			} else {
				require.Empty(t, inputs.FileAliases, paths)
			}
		}
	}
}
