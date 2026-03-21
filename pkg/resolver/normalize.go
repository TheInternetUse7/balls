// Package resolver implements the multi-tiered anime identification pipeline.
package resolver

import (
	"regexp"
	"strings"
)

// nonAlphaNum strips everything except letters, digits, and spaces.
var nonAlphaNum = regexp.MustCompile(`[^a-z0-9 ]+`)

// multiSpace collapses consecutive spaces.
var multiSpace = regexp.MustCompile(`\s{2,}`)

// seasonPadding normalises "Season 03" → "season 3", "season 003" → "season 3", etc.
var seasonPadding = regexp.MustCompile(`(?i)\bseason\s+0*(\d+)`)

// Normalize converts a title to a canonical comparison form:
//   - Lowercase
//   - Strip non-alphanumeric characters (keeps spaces)
//   - Collapse multiple spaces
//   - Remove leading zeros from "Season XX"
func Normalize(s string) string {
	s = strings.ToLower(s)
	s = seasonPadding.ReplaceAllString(s, "season $1")
	s = nonAlphaNum.ReplaceAllString(s, " ")
	s = multiSpace.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	return s
}

// FuzzyContains returns true if the shorter normalised string is a prefix-
// or substring-match of the longer one. This catches "High School DxD"
// matching "High School DxD BorN".
func FuzzyContains(a, b string) bool {
	na := Normalize(a)
	nb := Normalize(b)
	if na == nb {
		return true
	}
	// Ensure we always search within the longer string.
	if len(na) > len(nb) {
		return strings.Contains(na, nb)
	}
	return strings.Contains(nb, na)
}
