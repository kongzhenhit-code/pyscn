package service

import (
	"encoding/json"
	"os"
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
		got, scope, err := CollectPythonFilesWithInputs(reader, paths, true, selection)
		require.NoError(t, err)
		require.Equal(t, want, got)
		require.NotNil(t, scope.Inputs)
		return scope.Inputs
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

func TestResolveProjectReader(t *testing.T) {
	root := t.TempDir()
	file := createTestFile(t, root, "src/pkg/fees.py", "pass")
	paths := []string{root}
	reader := NewFileReader()
	selected := domain.PythonFileSelection{IncludePatterns: []string{"pkg/*.py"}}
	src := filepath.Join(root, "src")
	bound, resolved := ResolveProjectReader(reader, paths, src)
	require.Equal(t, src, resolved)
	require.NotSame(t, reader, bound)
	files, scope, err := CollectPythonFilesWithInputs(bound, paths, true, selected)
	require.NoError(t, err)
	require.Equal(t, []string{file}, files)
	require.NotNil(t, scope.Inputs)
	require.Equal(t, scanPathDigest("src"), scope.Inputs.Anchor)

	// Reusing the original reader must neither leak the explicit root nor
	// promote an unmarked directory to a known comparison anchor.
	inferred, resolved := ResolveProjectReader(reader, paths, "")
	require.Equal(t, root, resolved)
	files, scope, err = CollectPythonFilesWithInputs(inferred, paths, true, selected)
	require.NoError(t, err)
	require.Empty(t, files)
	require.Nil(t, scope.Inputs)

	custom := &customInputReader{reader}
	got, _ := ResolveProjectReader(custom, paths, src)
	require.Same(t, custom, got)
}

func TestScanInputsOutermostEntry(t *testing.T) {
	root := t.TempDir()
	createTestFile(t, root, ".pyscn.toml", "project_root=\"src/pkg\"\n")
	createTestFile(t, root, "src/pkg/fees.py", "pass")
	createTestFile(t, root, "other/main.py", "pass")
	t.Chdir(root)
	scan := func(paths ...string) *domain.ScanInputs {
		t.Helper()
		_, scope, err := CollectPythonFilesWithInputs(NewFileReader(), paths, true, domain.PythonFileSelection{})
		require.NoError(t, err)
		return scope.Inputs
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
		files, scope, err := CollectPythonFilesWithInputs(NewFileReader(), []string{path}, true, domain.PythonFileSelection{})
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Nil(t, scope.Inputs)
	}
	createTestFile(t, root, "requirements.txt", "")
	_, scope, err := CollectPythonFilesWithInputs(NewFileReader(), []string{root, filepath.Join(root, "missing.py")}, true, domain.PythonFileSelection{})
	require.Error(t, err)
	require.Nil(t, scope.Inputs)

	reader := &customInputReader{NewFileReader()}
	files, scope, err := CollectPythonFilesWithInputs(reader, []string{root}, true, domain.PythonFileSelection{})
	require.NoError(t, err)
	require.Equal(t, []string{"virtual.py"}, files)
	require.Nil(t, scope.Inputs)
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
	_, scope, err := CollectPythonFilesWithInputs(NewFileReader(), []string{root}, true, domain.PythonFileSelection{})
	require.NoError(t, err)
	require.NotNil(t, scope.Inputs)
	require.Equal(t, []string{scanPathDigest(".")}, scope.Inputs.Directories)
}

func TestReservedSourceDirectorySelection(t *testing.T) {
	root := t.TempDir()
	createTestFile(t, root, "requirements.txt", "")
	for _, name := range []string{
		"pkg/keep.py", "pkg/build/one.py", "pkg/build/two.py", "pkg/build/two.pyi",
		"pkg/build/private.py", "pkg/build/child/extra.py", "pkg/build/dist/inner.py",
		"pkg/venv/skip.py", "other/build/one.py", "pkg/node_modules/no.py", ".hidden/no.py",
		"pkg/.venv/no.py", "pkg/build/.private/hide.py",
	} {
		createTestFile(t, root, name, "pass")
	}
	t.Chdir(root)
	reader := NewFileReader()
	check := func(start string, recursive bool, patterns []string, want ...string) {
		t.Helper()
		got, err := reader.CollectPythonFiles([]string{start}, recursive, patterns, []string{"private.py"})
		require.NoError(t, err)
		for i := range got {
			got[i] = filepath.ToSlash(got[i])
		}
		require.ElementsMatch(t, want, got)
	}
	all := []string{"**/*.py"}
	check(".", true, all, "pkg/keep.py")
	check(".", true, []string{"*.py", "**/build/*.py", "pkg/*/*.py"}, "pkg/keep.py")
	check(".", true, []string{"**/*.py", "./pkg/build/one.py", "pkg/build/private.py"}, "pkg/keep.py", "pkg/build/one.py")
	check("pkg", true, []string{"pkg/build/**/*.py"}, "pkg/build/one.py", "pkg/build/two.py", "pkg/build/child/extra.py")
	check(".", true, []string{"pkg/build/dist/inner.py"}, "pkg/build/dist/inner.py")
	check(".", true, []string{"pkg/build/**/*.py", "pkg/build/dist/*.py"}, "pkg/build/one.py", "pkg/build/two.py", "pkg/build/child/extra.py", "pkg/build/dist/inner.py")
	check("pkg/build", true, all, "pkg/build/one.py", "pkg/build/two.py", "pkg/build/child/extra.py")
	check("pkg/build", false, all, "pkg/build/one.py", "pkg/build/two.py")
	check(".", false, []string{"pkg/build/*.py"})
	check(".", true, []string{"pkg/node_modules/*.py", ".hidden/*.py", "pkg/.venv/*.py"})
	sel := domain.PythonFileSelection{IncludePatterns: []string{"pkg/build/two.py"}}
	check(".", true, sel.ForModules().IncludePatterns, "pkg/build/two.py", "pkg/build/two.pyi")
}

func TestExplicitSourceRootAliases(t *testing.T) {
	for _, name := range []string{"build", "Build", "dist", "venv", "env"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			createTestFile(t, root, "requirements.txt", "")
			file := createTestFile(t, root, name+"/model.py", "pass")
			t.Chdir(root)
			for _, dir := range []string{name, "./" + name + "/", filepath.Dir(file)} {
				got, _, err := CollectPythonFilesWithInputs(NewFileReader(), []string{dir}, true, domain.PythonFileSelection{})
				require.NoError(t, err)
				require.Len(t, got, 1)
				abs, err := filepath.Abs(got[0])
				require.NoError(t, err)
				require.Equal(t, file, abs)
			}
			got, err := NewFileReader().CollectPythonFiles([]string{"."}, true, []string{name + "/*.py"}, nil)
			require.NoError(t, err)
			require.Equal(t, []string{filepath.Join(name, "model.py")}, got)
		})
	}
}

func TestScanInputAliasUsesFirstSelectedPath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	createTestFile(t, root, "requirements.txt", "")
	relative := filepath.Join("pkg", "cost.py")
	absolute := createTestFile(t, root, relative, "def cost(): return 1\n")
	private := createTestFile(t, root, "ignored.py", "pass")
	createTestFile(t, root, "cost.py", "pass")
	selection := domain.PythonFileSelection{ExcludePatterns: []string{"ignored.py"}}
	for _, tt := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"directory first", []string{".", absolute}, relative},
		{"absolute directory first", []string{root, relative}, absolute},
		{"nested directories", []string{"pkg", root, absolute}, relative},
		{"relative file first", []string{relative, absolute}, relative},
		{"absolute file first", []string{absolute, relative, "."}, absolute},
		{"path containing dot", []string{"./pkg/./cost.py", absolute}, relative},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths := append(tt.paths, private)
			files, scope, err := CollectPythonFilesWithInputs(NewFileReader(), paths, true, selection)
			require.NoError(t, err)
			require.NotNil(t, scope.Inputs)
			require.ElementsMatch(t, []string{scanPathDigest(relative), scanPathDigest("ignored.py")}, scope.Inputs.Files)
			if tt.want == relative {
				require.Empty(t, scope.Inputs.FileAliases)
			} else {
				require.Equal(t, map[string]string{scanPathDigest(tt.want): scanPathDigest(relative)}, scope.Inputs.FileAliases)
			}
			// Recording aliases leaves the public collection result unchanged.
			want, err := NewFileReader().CollectPythonFiles(paths, true, selection.IncludePatterns, selection.ExcludePatterns)
			require.NoError(t, err)
			require.Equal(t, want, files)
		})
	}
}

func TestDirectoryEntryPath(t *testing.T) {
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	require.Equal(t, root, directoryEntryPath(root))
	for _, path := range []string{".", "..", "active", "../active", "redirect/../active"} {
		require.Equal(t, filepath.FromSlash(path), directoryEntryPath(filepath.FromSlash(path+"/././/")))
	}
}

func TestExplicitDirectoryLinkFingerprint(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	t.Chdir(root)
	createTestFile(t, root, "entry.py", "pass")
	createTestFile(t, root, "dist/lib.py", "pass")
	createTestFile(t, target, "inner/fee.py", "pass")
	if err := os.Symlink(target, "active"); err != nil {
		t.Skipf("cannot create directory links: %v", err)
	}
	require.NoError(t, os.Symlink("active", "build"))
	require.NoError(t, os.Symlink("entry.py", "file.py"))
	selection := domain.PythonFileSelection{}
	scan := func(paths ...string) ScanScope {
		t.Helper()
		_, scope, err := CollectPythonFilesWithInputs(NewFileReader(), paths, true, selection)
		require.NoError(t, err)
		return scope
	}
	// Lock the link policy for empty rule lists on both v1 and v2 base digests.
	const linked = "v2:cbd18caff0b9f395565ee5f56ea9af9d4619babd92244f5718618e644c4b62f8"
	const linkedBuild = "v2:228bb8f37aaa9666fc61c5cf41c2d00804cc194c40e95037a05b66f24f50be2d"
	// The policy is known even when the root has no project marker.
	require.Nil(t, scan("active").Inputs)
	require.Equal(t, linked, scan("active").Fingerprint)
	createTestFile(t, root, "requirements.txt", "")
	base := scan("entry.py", "active")
	require.NotNil(t, base.Inputs)
	for _, path := range []string{"active", "./active", "active/", "active///", "active/./", filepath.Join(root, "active")} {
		scope := scan(path, "entry.py")
		require.Equal(t, linked, scope.Fingerprint, path)
		require.Equal(t, base.Inputs, scope.Inputs, path)
	}
	require.Equal(t, linked, scan("active", "active/", "entry.py").Fingerprint)
	require.Equal(t, linkedBuild, scan("build").Fingerprint)
	require.Equal(t, linkedBuild, scan("active", "dist").Fingerprint)
	require.Equal(t, selection.Fingerprint(true), scan("dist").Fingerprint)
	require.Equal(t, selection.Fingerprint(false), scan(".", "entry.py", "file.py", "active/inner").Fingerprint)
	selection.ExcludePatterns = []string{"active/**"}
	require.NotEqual(t, linked, scan("entry.py", "active").Fingerprint)
}
