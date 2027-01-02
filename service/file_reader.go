package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ludo-technologies/pyscn/domain"
	"github.com/ludo-technologies/pyscn/internal/analyzer"
)

// FileReaderImpl implements the FileReader interface
type FileReaderImpl struct {
	projectRoot string
	anchored    bool
}

// NewFileReader creates a new file reader service
func NewFileReader() *FileReaderImpl {
	return &FileReaderImpl{}
}

// ResolveProjectReader binds the built-in reader to the snapshot's root for
// one analysis. The loader resolves a configured root to an absolute path.
// Otherwise discover it once, preserving whether the root was only inferred.
// Custom readers keep their own selection policy.
func ResolveProjectReader(reader domain.FileReader, paths []string, configuredRoot string) (domain.FileReader, string) {
	root, anchored := configuredRoot, true
	if root == "" {
		root, anchored = findProjectRoot(paths)
	}
	if _, ok := reader.(*FileReaderImpl); ok {
		reader = &FileReaderImpl{projectRoot: root, anchored: anchored}
	}
	return reader, root
}

func (f *FileReaderImpl) selectionRoot(paths []string) (string, bool) {
	if f.projectRoot != "" {
		return f.projectRoot, f.anchored
	}
	return findProjectRoot(paths)
}

// CollectPythonFiles recursively finds all Python files in the given paths
func (f *FileReaderImpl) CollectPythonFiles(paths []string, recursive bool, includePatterns, excludePatterns []string) ([]string, error) {
	selection := domain.PythonFileSelection{IncludePatterns: includePatterns, ExcludePatterns: excludePatterns}
	root, _ := f.selectionRoot(paths)
	return f.collectPythonFiles(paths, recursive, selection, root, nil)
}

func (f *FileReaderImpl) collectPythonFiles(paths []string, recursive bool, selection domain.PythonFileSelection, projectRoot string, inputs *scanInputCollector) ([]string, error) {
	var files []string
	for _, path := range paths {
		// Check if path exists
		info, err := os.Stat(path)
		if err != nil {
			return nil, domain.NewFileNotFoundError(path, err)
		}

		selectedFile := false
		if info.IsDir() {
			// Walk uses Lstat on its starting path. If Stat followed a
			// directory link, walk its "." entry. A single trailing slash
			// can still leave a chained link unresolved on macOS.
			entry, err := os.Lstat(directoryEntryPath(path))
			if err != nil {
				return nil, domain.NewFileNotFoundError(path, err)
			}
			walkPath := path
			if !entry.IsDir() {
				if inputs != nil {
					inputs.directoryLink = true
				}
				walkPath += string(filepath.Separator) + "." + string(filepath.Separator)
			}
			dirFiles, err := f.collectFromDirectory(walkPath, recursive, projectRoot, selection)
			if err != nil {
				return nil, err
			}
			files = append(files, dirFiles...)
		} else {
			if !f.IsValidPythonFile(path) {
				continue
			}
			rel, err := analyzer.ProjectRelativePath(projectRoot, path)
			if err != nil {
				return nil, err
			}
			selectedFile, _ = matchPythonFile(rel, selection)
			if selectedFile {
				files = append(files, path)
			}
			if inputs != nil {
				inputs.explicit = append(inputs.explicit, explicitInput{path, rel, selectedFile})
			}
		}
		if inputs != nil {
			inputs.add(path, info.IsDir(), selectedFile)
		}
	}

	return files, nil
}

// Lstat must see the final link for dir, dir/ and dir/. alike. Strip only
// directory suffixes: cleaning the whole path could collapse ".." after a link.
func directoryEntryPath(path string) string {
	for {
		dir, name := filepath.Split(path)
		if (name != "" && name != ".") || len(dir) <= len(filepath.VolumeName(dir))+1 {
			return path
		}
		path = dir[:len(dir)-1]
	}
}

// ReadFile reads the content of a file
func (f *FileReaderImpl) ReadFile(path string) ([]byte, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, domain.NewFileNotFoundError(path, err)
	}
	return content, nil
}

// IsValidPythonFile checks if a file is a valid Python file
func (f *FileReaderImpl) IsValidPythonFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".py" || ext == ".pyi"
}

// FileExists checks if a file exists
func (f *FileReaderImpl) FileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !info.IsDir(), nil
}

// collectFromDirectory collects Python files from a directory
func (f *FileReaderImpl) collectFromDirectory(dirPath string, recursive bool, projectRoot string, selection domain.PythonFileSelection) ([]string, error) {
	var files []string
	named := selection.NamedDirectoryRules()

	// WalkDir visits directories before reading them, so skipped trees need
	// no read permission. A later read error means the scan is incomplete.
	walkFunc := func(path string, info os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Skip directories if not recursive
		if info.IsDir() && !recursive && path != dirPath {
			return filepath.SkipDir
		}

		// Skip hidden directories and files (but not the root directory being walked)
		if strings.HasPrefix(info.Name(), ".") && path != dirPath {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// A root ending in "/." still has the alias's exclusion policy.
		name := info.Name()
		if path == dirPath && name == "." {
			name = filepath.Base(filepath.Clean(path))
		}
		// Honor a named source root. Only enter a reserved descendant
		// through rules with a literal path to that exact directory.
		if info.IsDir() && f.shouldSkipDirectory(name) {
			if !domain.IsOptInDirectory(name) {
				return filepath.SkipDir
			}
			if path != dirPath {
				children, err := f.collectNamedDirectory(path, projectRoot, named, selection.ExcludePatterns)
				if err != nil {
					return err
				}
				files = append(files, children...)
				return filepath.SkipDir
			}
		}

		if info.IsDir() {
			rel, err := analyzer.ProjectRelativePath(projectRoot, path)
			if err != nil {
				return err
			}
			if !maySelectBelow(rel, selection) {
				return filepath.SkipDir
			}
			return nil
		}

		if f.IsValidPythonFile(path) {
			included, err := MatchesPythonFileSelection(projectRoot, path, selection)
			if err != nil {
				return err
			}
			if included {
				files = append(files, path)
			}
		}

		return nil
	}

	if err := filepath.WalkDir(dirPath, walkFunc); err != nil {
		return nil, fmt.Errorf("failed to walk directory %s: %w", dirPath, err)
	}

	return files, nil
}

// maySelectBelow prunes only proven disjoint subtrees. A filename exclusion
// (even one matching a directory name) says nothing about its descendants.
func maySelectBelow(rel string, selection domain.PythonFileSelection) bool {
	// Entries can be ancestors of a configured project root.
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return true
	}
	for _, pattern := range selection.ExcludePatterns {
		if strings.HasSuffix(pattern, "/**") && analyzer.MatchPathPattern(pattern, rel) {
			return false
		}
	}
	for _, pattern := range selection.IncludePatterns {
		if includeMayDescend(strings.TrimPrefix(pattern, "./"), rel) {
			return true
		}
	}
	return len(selection.IncludePatterns) == 0
}

func includeMayDescend(pattern, rel string) bool {
	// Bare names match at any depth. Defer escapes, character classes and
	// alternatives to the full matcher because they may contain separators.
	if !strings.Contains(pattern, "/") || strings.ContainsAny(pattern, `[{\`) {
		return true
	}
	for part := range strings.SplitSeq(rel, "/") {
		head, tail, more := strings.Cut(pattern, "/")
		if head == "**" {
			return true
		}
		if !more || !analyzer.MatchPathPattern(head, part) {
			return false
		}
		pattern = tail
	}
	return true
}

// Non-recursive walks have already pruned all descendants. Restrict this
// subtree to the rules that explicitly named it, keeping every exclusion.
func (f *FileReaderImpl) collectNamedDirectory(path, root string, named map[string][]string, exclude []string) ([]string, error) {
	if len(named) == 0 {
		return nil, nil
	}
	rel, err := analyzer.ProjectRelativePath(root, path)
	if err != nil {
		return nil, err
	}
	if len(named[rel]) == 0 {
		return nil, nil
	}
	return f.collectFromDirectory(path, true, root, domain.PythonFileSelection{
		IncludePatterns: named[rel],
		ExcludePatterns: exclude,
	})
}

// MatchesPythonFileSelection reports whether path passes the selection's
// include and exclude patterns. Patterns match the path relative to
// projectRoot, never the directories above it.
func MatchesPythonFileSelection(projectRoot, path string, selection domain.PythonFileSelection) (bool, error) {
	relPath, err := analyzer.ProjectRelativePath(projectRoot, path)
	if err != nil {
		return false, err
	}
	selected, _ := matchPythonFile(relPath, selection)
	return selected, nil
}

// matchPythonFile returns the first matching exclusion. An empty rule on a
// rejected file means that none of the include patterns matched.
func matchPythonFile(relPath string, selection domain.PythonFileSelection) (bool, string) {
	for _, pattern := range selection.ExcludePatterns {
		if analyzer.MatchPathPattern(pattern, relPath) {
			return false, pattern
		}
	}
	if len(selection.IncludePatterns) == 0 {
		return true, ""
	}
	for _, pattern := range selection.IncludePatterns {
		if analyzer.MatchPathPattern(pattern, relPath) {
			return true, ""
		}
	}
	return false, ""
}

// shouldSkipDirectory checks if a directory should be skipped entirely
func (f *FileReaderImpl) shouldSkipDirectory(dirName string) bool {
	if domain.IsOptInDirectory(dirName) {
		return true
	}
	skipDirs := []string{
		"__pycache__",
		".git",
		".svn",
		".hg",
		".bzr",
		"node_modules",
		".tox",
		".pytest_cache",
		".mypy_cache",
		".venv",
		".env",
		"*.egg-info",
	}

	dirLower := strings.ToLower(dirName)
	for _, skipDir := range skipDirs {
		if matched, _ := filepath.Match(strings.ToLower(skipDir), dirLower); matched {
			return true
		}
	}

	return false
}

// GetFileInfo provides additional information about a file
func (f *FileReaderImpl) GetFileInfo(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, domain.NewFileNotFoundError(path, err)
	}
	return info, nil
}

// ValidatePaths validates that all provided paths exist and are accessible
func (f *FileReaderImpl) ValidatePaths(paths []string) error {
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				return domain.NewFileNotFoundError(path, err)
			}
			return domain.NewInvalidInputError(fmt.Sprintf("cannot access path: %s", path), err)
		}
	}
	return nil
}
