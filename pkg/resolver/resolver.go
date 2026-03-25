// Package resolver resolves parsed filenames against AniList entries that are
// already in the user's eligible Chibi lists:
//
//  1. Local Knowledge Base (cached/manual overrides in relations.json)
//  2. Eligible List Context (watching, planning, then paused)
package resolver

import (
	"fmt"
	"strings"

	"balls/pkg/db"
	"balls/pkg/parser"
	"balls/pkg/tracker"
)

var eligibleStatuses = []string{"watching", "planning", "paused"}

// Result is the output of a successful resolution.
type Result struct {
	AniListID string
	Title     string // The canonical AniList title.
	Source    string // "cache" or "active_list".
}

// cacheKey builds the normalised lookup key for the relations database.
// Format: "normalised title|season"  (season may be empty).
func cacheKey(meta *parser.EpisodeMeta) string {
	key := Normalize(meta.AnimeTitle)
	if meta.AnimeSeason != "" {
		key += "|" + strings.TrimLeft(meta.AnimeSeason, "0")
	}
	return key
}

// Resolve resolves a parsed episode against cached or eligible list entries.
func Resolve(meta *parser.EpisodeMeta, relDB *db.DB) (*Result, error) {
	key := cacheKey(meta)
	entries, err := eligibleEntries()
	if err != nil {
		return nil, err
	}

	// ── Tier 1: Local Knowledge Base ─────────────────────────────────────
	if rel, ok := relDB.Lookup(key); ok {
		if entry := findEntryByID(entries, rel.AniListID); entry != nil && matchesAnyTitle(entry.Titles, meta.AnimeTitle) {
			fmt.Printf("[balls/resolver] ✓ Matched via Cache (key=%q)\n", key)
			return &Result{AniListID: entry.ID, Title: entry.Title, Source: "cache"}, nil
		}
		fmt.Printf("[balls/resolver] Cache entry %s ignored because it does not match an eligible list entry for %q\n", rel.AniListID, meta.AnimeTitle)
	}

	// ── Tier 2: Eligible List Context ────────────────────────────────────
	if res := matchEligibleEntries(meta, entries); res != nil {
		fmt.Printf("[balls/resolver] ✓ Matched via Eligible List → %s (%s)\n", res.Title, res.AniListID)
		_ = relDB.Put(key, db.Relation{
			AniListID: res.AniListID,
			Title:     res.Title,
			Source:    "active_list",
		})
		return res, nil
	}

	return nil, fmt.Errorf("no eligible AniList entry found in watching, planning, or paused for %q", meta.AnimeTitle)
}

// ─────────────────────────────────────────────────────────────────────────────
// Tier 2 — Eligible List
// ─────────────────────────────────────────────────────────────────────────────

func eligibleEntries() ([]tracker.ListEntry, error) {
	var entries []tracker.ListEntry
	seen := make(map[string]struct{})

	for _, status := range eligibleStatuses {
		group, err := tracker.ListByStatus(status)
		if err != nil {
			return nil, err
		}
		for _, entry := range group {
			if _, ok := seen[entry.ID]; ok {
				continue
			}
			seen[entry.ID] = struct{}{}
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func findEntryByID(entries []tracker.ListEntry, id string) *tracker.ListEntry {
	for i := range entries {
		if entries[i].ID == id {
			return &entries[i]
		}
	}
	return nil
}

func matchEligibleEntries(meta *parser.EpisodeMeta, entries []tracker.ListEntry) *Result {
	parsedNorm := Normalize(meta.AnimeTitle)

	// First pass: look for a fuzzy title match.
	var candidates []tracker.ListEntry
	for _, e := range entries {
		if matchesAnyTitle(e.Titles, meta.AnimeTitle) {
			candidates = append(candidates, e)
		}
	}

	if len(candidates) == 0 {
		return nil // No eligible match in the list.
	}

	// If we only found one match, use it directly.
	if len(candidates) == 1 {
		c := candidates[0]
		return &Result{AniListID: c.ID, Title: c.Title, Source: "active_list"}
	}

	// Multiple franchise entries — prefer status order first, then the title
	// whose normalised form is closest to the parsed query.
	best := candidates[0]
	bestStatusScore := statusPriority(best.Status)
	bestMatchScore := bestTitleScore(parsedNorm, best.Titles)
	for _, c := range candidates[1:] {
		statusScore := statusPriority(c.Status)
		titleScore := bestTitleScore(parsedNorm, c.Titles)
		if statusScore > bestStatusScore || (statusScore == bestStatusScore && titleScore > bestMatchScore) {
			best = c
			bestStatusScore = statusScore
			bestMatchScore = titleScore
		}
	}
	return &Result{AniListID: best.ID, Title: best.Title, Source: "active_list"}
}

func matchesAnyTitle(titles tracker.Titles, query string) bool {
	for _, title := range titles.All() {
		if FuzzyContains(title, query) {
			return true
		}
	}
	return false
}

func bestTitleScore(parsedNorm string, titles tracker.Titles) int {
	best := 0
	for _, title := range titles.All() {
		s := titleScore(parsedNorm, Normalize(title))
		if s > best {
			best = s
		}
	}
	return best
}

func statusPriority(status string) int {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "CURRENT":
		return 3
	case "PLANNING":
		return 2
	case "PAUSED":
		return 1
	default:
		return 0
	}
}

// titleScore produces a rough relevance score: longer shared prefix is better,
// exact match is best.
func titleScore(parsedNorm, entryNorm string) int {
	if parsedNorm == entryNorm {
		return 1000
	}
	// Count the length of the shared prefix.
	min := len(parsedNorm)
	if len(entryNorm) < min {
		min = len(entryNorm)
	}
	shared := 0
	for i := 0; i < min; i++ {
		if parsedNorm[i] != entryNorm[i] {
			break
		}
		shared++
	}
	return shared
}
