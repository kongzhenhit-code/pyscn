package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExplicitDirectoryLink(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	createTestFile(t, root, "requirements.txt", "")
	createTestFile(t, root, "keep.py", "pass")
	createTestFile(t, target, "main.py", "pass")
	createTestFile(t, target, "child/fee.py", "pass")
	createTestFile(t, target, "child/skip.py", "pass")
	createTestFile(t, target, ".hidden/ignore.py", "pass")
	link := filepath.Join(root, "current")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create directory symlinks: %v", err)
	}
	// A directory link encountered below the starting point must stay a leaf.
	require.NoError(t, os.Symlink(target, filepath.Join(target, "loop")))
	t.Chdir(root)
	require.NoError(t, os.Symlink("current", "active"))
	require.NoError(t, os.Symlink("current", "node_modules"))
	reader := NewFileReader()
	scan := func(dir string, recursive bool, include, exclude []string) []string {
		t.Helper()
		files, err := reader.CollectPythonFiles([]string{dir}, recursive, include, exclude)
		require.NoError(t, err)
		return files
	}
	require.Equal(t, []string{"keep.py"}, scan(".", true, nil, nil))
	require.ElementsMatch(t, []string{filepath.Join("active", "main.py")}, scan("active", false, nil, nil))
	require.Empty(t, scan("node_modules", true, nil, nil))
	main := filepath.Join("current", "main.py")
	fee := filepath.Join("current", "child", "fee.py")
	for _, dir := range []string{"current", "./current", "current/", "current//", "current/."} {
		got := scan(dir, true, []string{"current/**/*.py"}, []string{"current/child/skip.py"})
		require.ElementsMatch(t, []string{main, fee}, got, dir)
		require.Equal(t, []string{main}, scan(dir, false, nil, nil), dir)
		require.Empty(t, scan(dir, true, nil, []string{"current/**"}), dir)
	}
	require.ElementsMatch(t, []string{filepath.Join(root, main), filepath.Join(root, fee)},
		scan(link, true, nil, []string{"skip.py"}))
}

func TestExplicitBrokenDirectoryLink(t *testing.T) {
	root := t.TempDir()
	file := createTestFile(t, root, "keep.py", "pass")
	link := filepath.Join(root, "cycle")
	if err := os.Symlink(link, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	files, err := NewFileReader().CollectPythonFiles([]string{file, link}, true, nil, nil)
	require.Error(t, err)
	require.Empty(t, files)
}
