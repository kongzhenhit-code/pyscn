package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

// Fingerprint compares configured globs without recording paths or glob text.
// Version 1 hashes a compact JSON pair [includes, excludes]. Within each list
// a match against any pattern suffices, so order and repetition do not matter.
func (s PythonFileSelection) Fingerprint() string {
	patterns := [2][]string{
		canonicalPatterns(s.IncludePatterns),
		canonicalPatterns(s.ExcludePatterns),
	}
	data, err := json.Marshal(patterns)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return "v1:" + hex.EncodeToString(digest[:])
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
