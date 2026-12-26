package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

// Fingerprint compares configured globs without recording paths or glob text.
// Both versions hash a compact JSON pair [includes, excludes]. Version 2
// identifies requests that opt into named source directories, even if no
// matching file exists yet. Unaffected configurations keep their v1 digest.
func (s PythonFileSelection) Fingerprint(explicitRoot bool) string {
	patterns := [2][]string{
		canonicalPatterns(s.IncludePatterns),
		canonicalPatterns(s.ExcludePatterns),
	}
	data, err := json.Marshal(patterns)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	version := "v1:"
	if explicitRoot || len(s.NamedDirectoryRules()) > 0 {
		version = "v2:"
	}
	return version + hex.EncodeToString(digest[:])
}

func canonicalPatterns(patterns []string) []string {
	// Make nil and empty equivalent. Never sort a caller's shared slice.
	result := make([]string, len(patterns))
	for i, pattern := range patterns {
		// MatchPathPattern strips exactly one leading "./" before matching.
		result[i] = strings.TrimPrefix(pattern, "./")
	}
	slices.Sort(result)
	return slices.Compact(result)
}

// IsOptInDirectory identifies common package names that are also
// ignored output/environment directories. Other built-in skips stay in force.
func IsOptInDirectory(name string) bool {
	switch strings.ToLower(name) {
	case "build", "dist", "venv", "env":
		return true
	}
	return false
}

// NamedDirectoryRules maps each explicitly named package to only those
// patterns that name it. A general **/*.py alongside a single-file opt-in
// must not select the rest of that output directory.
func (s PythonFileSelection) NamedDirectoryRules() map[string][]string {
	var rules map[string][]string
	for _, pattern := range s.IncludePatterns {
		prefix := strings.TrimPrefix(pattern, "./")
		rest := prefix
		for {
			part, tail, ok := strings.Cut(rest, "/")
			if !ok || part == "" || part == "." || part == ".." || strings.ContainsAny(part, `*?[]{}\`) {
				break
			}
			if IsOptInDirectory(part) && tail != "" {
				if rules == nil {
					rules = make(map[string][]string)
				}
				dir := prefix[:len(prefix)-len(tail)-1]
				rules[dir] = append(rules[dir], pattern)
			}
			rest = tail
		}
	}
	return rules
}
