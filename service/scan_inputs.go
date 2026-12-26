package service

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/ludo-technologies/pyscn/domain"
)

// ScanScope carries the filter policy even when the project has no stable root.
type ScanScope struct {
	Fingerprint string
	Inputs      *domain.ScanInputs
}

// CollectPythonFilesWithInputs records entry identities during the same pass
// that selects files. A custom reader may use a different root or implement
// its own collection policy, so leave its inputs unknown.
func CollectPythonFilesWithInputs(reader domain.FileReader, paths []string, recursive bool, selection domain.PythonFileSelection) ([]string, ScanScope, error) {
	f, ok := reader.(*FileReaderImpl)
	if !ok {
		files, err := reader.CollectPythonFiles(paths, recursive, selection.IncludePatterns, selection.ExcludePatterns)
		return files, ScanScope{Fingerprint: selection.Fingerprint(false)}, err
	}

	root, anchored := findProjectRoot(paths)
	inputs := &scanInputCollector{root: root, anchor: ".", directories: []string{}, files: []string{}, unknown: !anchored}
	files, err := f.collectPythonFiles(paths, recursive, selection, root, inputs)
	if err != nil {
		return nil, ScanScope{}, err
	}
	scope := ScanScope{Fingerprint: selection.Fingerprint(inputs.explicitRoot)}
	if inputs.unknown || len(inputs.directories)+len(inputs.files) == 0 {
		return files, scope, nil
	}
	slices.Sort(inputs.directories)
	slices.Sort(inputs.files)
	scope.Inputs = &domain.ScanInputs{
		Version:     1,
		Anchor:      scanPathDigest(inputs.anchor),
		Directories: slices.Compact(inputs.directories),
		Files:       slices.Compact(inputs.files),
		FileAliases: inputs.aliases,
	}
	return files, scope, nil
}

type scanInputCollector struct {
	root, anchor       string
	directories, files []string
	aliases            map[string]string
	unknown            bool
	explicitRoot       bool
}

func (c *scanInputCollector) add(path string, directory, selectedFile bool) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		c.unknown = true
		return
	}
	// Use the entry type observed during collection, not just its name.
	if directory && domain.IsOptInDirectory(filepath.Base(absolute)) {
		c.explicitRoot = true
	}
	if c.unknown {
		return
	}
	rel, err := filepath.Rel(c.root, absolute)
	if err != nil || !utf8.ValidString(rel) {
		c.unknown = true
		return
	}
	if !filepath.IsLocal(rel) {
		// A configured source root can sit below a scanned directory.
		// Record its offset from the outermost such entry so equally deep
		// roots (e.g. a and b) do not both look like an input of "..".
		offset, err := filepath.Rel(absolute, c.root)
		if err != nil || !directory || !filepath.IsLocal(offset) || !utf8.ValidString(offset) {
			// A sibling tree or external file invalidates the entire set.
			c.unknown = true
			return
		}
		if c.anchor == "." || len(offset) > len(c.anchor) {
			c.anchor = offset
		}
	}
	digest := scanPathDigest(rel)
	if directory {
		c.directories = append(c.directories, digest)
		return
	}
	c.files = append(c.files, digest)
	if clean := filepath.Clean(path); selectedFile && clean != rel {
		if c.aliases == nil {
			c.aliases = make(map[string]string)
		}
		c.aliases[scanPathDigest(clean)] = digest
	}
}

func scanPathDigest(relative string) string {
	digest := sha256.Sum256([]byte(filepath.ToSlash(relative)))
	return hex.EncodeToString(digest[:])
}
