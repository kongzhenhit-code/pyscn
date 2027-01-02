package domain

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFileSelectionFingerprintCanonicalization(t *testing.T) {
	selection := PythonFileSelection{
		IncludePatterns: []string{"src/**/*.py", "./**/*.py", "**/*.py"},
		ExcludePatterns: []string{"generated.py", "**/private/**", "./generated.py"},
	}
	include := slices.Clone(selection.IncludePatterns)
	exclude := slices.Clone(selection.ExcludePatterns)

	// Lock v1 to the digest of [["**/*.py","src/**/*.py"],["**/private/**","generated.py"]].
	const want = "v1:eaec2db87ed478bdc92087edf0843829ae3c1dcf97c7e1efc782c91df00e3923"
	require.Equal(t, want, selection.Fingerprint(false))
	require.Equal(t, include, selection.IncludePatterns)
	require.Equal(t, exclude, selection.ExcludePatterns)
	require.Equal(t, PythonFileSelection{}.Fingerprint(false),
		PythonFileSelection{IncludePatterns: []string{}, ExcludePatterns: []string{}}.Fingerprint(false))
}

func TestFileSelectionFingerprintSeparatesRules(t *testing.T) {
	selection := func(include, exclude []string) string {
		return PythonFileSelection{IncludePatterns: include, ExcludePatterns: exclude}.Fingerprint(false)
	}
	require.NotEqual(t, selection([]string{"a.py"}, nil), selection(nil, []string{"a.py"}))
	require.NotEqual(t, selection([]string{"a.py,b.py"}, nil), selection([]string{"a.py", "b.py"}, nil))
	require.NotEqual(t, selection([]string{"src/a.py"}, nil), selection([]string{`src\a.py`}, nil))
	require.NotEqual(t, selection([]string{"././a.py"}, nil), selection([]string{"./a.py"}, nil))
}

func TestComplexityOmitsUnknownFileSelection(t *testing.T) {
	var legacy ComplexityResponse
	require.NoError(t, json.Unmarshal([]byte(`{"functions":[]}`), &legacy))
	raw, err := json.Marshal(legacy)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "file_selection_fingerprint")
	require.NotContains(t, string(raw), "scan_inputs")
}

func TestNamedDirectoryRules(t *testing.T) {
	s := PythonFileSelection{IncludePatterns: []string{
		"**/*.py", "a/**/build/*.py", "*/env/**", "./build/first.py", "./build/env/*.py",
		"build/sub/**/*.py", "a/dist/**", "build", "builds/file.py",
	}}
	require.Equal(t, map[string][]string{
		"build":     {"./build/first.py", "./build/env/*.py", "build/sub/**/*.py"},
		"build/env": {"./build/env/*.py"},
		"a/dist":    {"a/dist/**"},
	}, s.NamedDirectoryRules())
	require.Regexp(t, "^v2:", s.Fingerprint(false))
	regular := PythonFileSelection{IncludePatterns: []string{"**/*.py", "**/build/first.py", "*/env/**", "pkg/builds/file.py"}}
	require.Empty(t, regular.NamedDirectoryRules())
	require.Regexp(t, "^v1:", regular.Fingerprint(false))
	require.Equal(t, "v2:"+regular.Fingerprint(false)[3:], regular.Fingerprint(true))
}
