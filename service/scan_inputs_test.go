package service

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ludo-technologies/pyscn/domain"
	"github.com/stretchr/testify/require"
)

func TestCollectPythonFilesWithInputs(t *testing.T) {
	root := t.TempDir()
	createTestFile(t, root, "requirements.txt", "")
	createTestFile(t, root, "src/fees.py", "pass")
	createTestFile(t, root, "src/private.py", "pass")
	t.Chdir(root)

	reader := NewFileReader()
	selection := domain.PythonFileSelection{ExcludePatterns: []string{"private.py"}}
	scan := func(paths ...string) *domain.ScanInputs {
		t.Helper()
		want, err := reader.CollectPythonFiles(paths, true, selection.IncludePatterns, selection.ExcludePatterns)
		require.NoError(t, err)
		got, inputs, err := CollectPythonFilesWithInputs(reader, paths, true, selection)
		require.NoError(t, err)
		require.Equal(t, want, got)
		require.NotNil(t, inputs)
		return inputs
	}

	base := scan(".", "src", "src/fees.py")
	require.Equal(t, base, scan("./src/fees.py", "src/", "./", "./src", "src/fees.py", "requirements.txt"))
	require.Len(t, base.Directories, 2)
	require.True(t, slices.IsSorted(base.Directories))
	require.Equal(t, []string{scanPathDigest("src/fees.py")}, base.Files)
	require.Empty(t, base.FileAliases)

	fees, err := filepath.Abs("src/fees.py")
	require.NoError(t, err)
	private, err := filepath.Abs("src/private.py")
	require.NoError(t, err)
	inputs := scan(fees, private)
	require.Equal(t, map[string]string{scanPathDigest(fees): scanPathDigest("src/fees.py")}, inputs.FileAliases)
	raw, err := json.Marshal(inputs)
	require.NoError(t, err)
	require.NotContains(t, string(raw), root)
	require.NotContains(t, string(raw), "private.py")
}

func TestScanInputsOutermostEntry(t *testing.T) {
	root := t.TempDir()
	createTestFile(t, root, ".pyscn.toml", "project_root=\"src/pkg\"\n")
	createTestFile(t, root, "src/pkg/fees.py", "pass")
	createTestFile(t, root, "other/main.py", "pass")
	t.Chdir(root)
	scan := func(paths ...string) *domain.ScanInputs {
		t.Helper()
		_, inputs, err := CollectPythonFilesWithInputs(NewFileReader(), paths, true, domain.PythonFileSelection{})
		require.NoError(t, err)
		return inputs
	}
	inputs := scan(".", "src", "src/pkg")
	require.NotNil(t, inputs)
	require.Equal(t, scanPathDigest("src/pkg"), inputs.Anchor)
	require.Equal(t, inputs, scan("src/pkg", "src", "."))
	require.Nil(t, scan("src/pkg", "other"))
	require.Nil(t, scan(".", "other/main.py"))
}

func TestScanInputsUnknown(t *testing.T) {
	root := t.TempDir()
	createTestFile(t, root, "src/fees.py", "pass")
	for _, path := range []string{root, filepath.Join(root, "src")} {
		files, inputs, err := CollectPythonFilesWithInputs(NewFileReader(), []string{path}, true, domain.PythonFileSelection{})
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Nil(t, inputs)
	}
	createTestFile(t, root, "requirements.txt", "")
	_, inputs, err := CollectPythonFilesWithInputs(NewFileReader(), []string{root, filepath.Join(root, "missing.py")}, true, domain.PythonFileSelection{})
	require.Error(t, err)
	require.Nil(t, inputs)

	reader := &customInputReader{NewFileReader()}
	files, inputs, err := CollectPythonFilesWithInputs(reader, []string{root}, true, domain.PythonFileSelection{})
	require.NoError(t, err)
	require.Equal(t, []string{"virtual.py"}, files)
	require.Nil(t, inputs)
}

type customInputReader struct{ *FileReaderImpl }

func (r *customInputReader) CollectPythonFiles([]string, bool, []string, []string) ([]string, error) {
	return []string{"virtual.py"}, nil
}

func TestScanInputsPackageAtConfigRoot(t *testing.T) {
	root := t.TempDir()
	createTestFile(t, root, ".pyscn.toml", "[analysis]\n")
	createTestFile(t, root, "pkg/__init__.py", "")
	createTestFile(t, root, "pkg/main.py", "pass")
	_, inputs, err := CollectPythonFilesWithInputs(NewFileReader(), []string{root}, true, domain.PythonFileSelection{})
	require.NoError(t, err)
	require.NotNil(t, inputs)
	require.Equal(t, []string{scanPathDigest(".")}, inputs.Directories)
}
