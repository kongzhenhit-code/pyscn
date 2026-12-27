package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/ludo-technologies/pyscn/domain"
)

// ScanScope carries the filter policy even when the project has no stable root.
type ScanScope struct {
	Fingerprint string
	Inputs      *domain.ScanInputs
	explicit    []explicitInput
}

// Keep input names local to the CLI diagnostics, out of serialized reports.
type explicitInput struct {
	path, relative string
	selectedSource bool
}

// WarnOmittedInputs explains explicit files only. Module analyses expand
// .py rules for .pyi, so an implementation miss may still be selected.
func (s ScanScope) WarnOmittedInputs(w io.Writer, selection domain.PythonFileSelection) {
	if w == nil || len(s.explicit) == 0 {
		return
	}
	seen := make(map[string]bool)
	for _, input := range s.explicit {
		if seen[input.relative] {
			continue
		}
		seen[input.relative] = true
		selected, excluded := matchPythonFile(input.relative, selection)
		if selected {
			continue
		}
		// A custom source include can select a stub even when the expanded
		// module exclusions reject it. Qualify that warning accordingly.
		context := ""
		if input.selectedSource {
			context = " in module analysis"
		}
		reason := "no matching include_patterns rule"
		if excluded != "" {
			reason = fmt.Sprintf("matched exclude_patterns rule %q", excluded)
		}
		fmt.Fprintf(w, "Warning: skipping explicit input %q%s: %s\n", input.path, context, reason)
	}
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

	root, anchored := f.selectionRoot(paths)
	inputs := &scanInputCollector{root: root, anchor: ".", directories: []string{}, files: []string{}, unknown: !anchored}
	files, err := f.collectPythonFiles(paths, recursive, selection, root, inputs)
	if err != nil {
		return nil, ScanScope{}, err
	}
	scope := ScanScope{Fingerprint: selection.Fingerprint(inputs.explicitRoot), explicit: inputs.explicit}
	// Older walkers could silently skip a directory link. Include the
	// original versioned fingerprint to distinguish ordinary v2 build rules.
	if inputs.directoryLink {
		digest := sha256.Sum256([]byte("explicit-directory-link\x00" + scope.Fingerprint))
		scope.Fingerprint = "v2:" + hex.EncodeToString(digest[:])
	}
	if inputs.unknown || len(inputs.directories)+len(inputs.files) == 0 {
		return files, scope, nil
	}
	aliases, ok := inputs.reportedAliases(files)
	if !ok {
		return files, scope, nil
	}
	slices.Sort(inputs.directories)
	slices.Sort(inputs.files)
	scope.Inputs = &domain.ScanInputs{
		Version:     1,
		Anchor:      scanPathDigest(inputs.anchor),
		Directories: slices.Compact(inputs.directories),
		Files:       slices.Compact(inputs.files),
		FileAliases: aliases,
	}
	return files, scope, nil
}

type scanInputCollector struct {
	root, anchor       string
	directories, files []string
	selected           map[string]string
	unknown            bool
	explicitRoot       bool
	directoryLink      bool
	explicit           []explicitInput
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
	if selectedFile {
		if c.selected == nil {
			c.selected = make(map[string]string)
		}
		c.selected[absolute] = digest
	}
}

// reportedAliases mirrors prepareAnalysisPaths: the first spelling of a
// cleaned absolute identity wins, even when a directory supplied it before
// the explicit file. Only selected explicit files can acquire aliases.
func (c *scanInputCollector) reportedAliases(files []string) (map[string]string, bool) {
	if len(c.selected) == 0 {
		return nil, true
	}
	// Reuse snapshot path resolution without getting the working directory
	// again for every file in a large directory.
	cwd, cwdErr := filepath.Abs(".")
	var aliases map[string]string
	for _, file := range files {
		identity, err := capturedIdentityPath(cwd, cwdErr, file)
		if err != nil {
			return nil, false
		}
		digest, ok := c.selected[identity]
		if !ok {
			continue
		}
		delete(c.selected, identity)
		if reported := scanPathDigest(filepath.Clean(file)); reported != digest {
			if aliases == nil {
				aliases = make(map[string]string)
			}
			aliases[reported] = digest
		}
		if len(c.selected) == 0 {
			return aliases, true
		}
	}
	return nil, false
}

func scanPathDigest(relative string) string {
	digest := sha256.Sum256([]byte(filepath.ToSlash(relative)))
	return hex.EncodeToString(digest[:])
}
