// Package resolver implements the multi-tiered anime identification pipeline:
//
//  1. Local Knowledge Base (cached/manual overrides in relations.json)
//  2. Active List Context  (user's chibi watching list — fuzzy title match)
//  3. Discovery            (chibi search fallback — best-match heuristic)
package resolver

import (
	"fmt"
	"strings"

	"balls/pkg/db"
	"balls/pkg/parser"
	"balls/pkg/tracker"
)

// Result is the output of a successful resolution.
type Result struct {
	AniListID string
	Title     string // The canonical AniList title.
	Source    string // "cache", "active_list", or "search".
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

// Resolve runs the 3-tier pipeline and returns the best AniList match.
func Resolve(meta *parser.EpisodeMeta, relDB *db.DB) (*Result, error) {
	key := cacheKey(meta)

	// ── Tier 1: Local Knowledge Base ─────────────────────────────────────
	if rel, ok := relDB.Lookup(key); ok {
		fmt.Printf("[balls/resolver] ✓ Matched via Cache (key=%q)\n", key)
		return &Result{AniListID: rel.AniListID, Title: rel.Title, Source: "cache"}, nil
	}

	// ── Tier 2: Active List Context ──────────────────────────────────────
	if res, err := matchActiveList(meta); err == nil && res != nil {
		fmt.Printf("[balls/resolver] ✓ Matched via Active List → %s (%s)\n", res.Title, res.AniListID)
		_ = relDB.Put(key, db.Relation{
			AniListID: res.AniListID,
			Title:     res.Title,
			Source:    "active_list",
		})
		return res, nil
	}

	// ── Tier 3: Discovery (Global Search) ────────────────────────────────
	res, err := matchGlobalSearch(meta)
	if err != nil {
		return nil, err
	}
	fmt.Printf("[balls/resolver] ✓ Matched via Search → %s (%s)\n", res.Title, res.AniListID)
	_ = relDB.Put(key, db.Relation{
		AniListID: res.AniListID,
		Title:     res.Title,
		Source:    "search",
	})
	return res, nil
}

// ─────────────────────────────────────────────────────────────────────────────
// Tier 2 — Active List
// ─────────────────────────────────────────────────────────────────────────────

func matchActiveList(meta *parser.EpisodeMeta) (*Result, error) {
	entries, err := tracker.List()
	if err != nil {
		return nil, err
	}

	parsedNorm := Normalize(meta.AnimeTitle)

	// First pass: look for a fuzzy title match.
	var candidates []tracker.ListEntry
	for _, e := range entries {
		if matchesAnyTitle(e.Titles, meta.AnimeTitle) {
			candidates = append(candidates, e)
		}
	}

	if len(candidates) == 0 {
		return nil, nil // No match in the watching list.
	}

	// If we only found one match, use it directly.
	if len(candidates) == 1 {
		c := candidates[0]
		return &Result{AniListID: c.ID, Title: c.Title, Source: "active_list"}, nil
	}

	// Multiple franchise entries — try to narrow down.
	// Prefer the entry whose normalised title is closest by length to the
	// parsed query (exact prefix matches rank higher than generic substring).
	best := candidates[0]
	bestScore := bestTitleScore(parsedNorm, best.Titles)
	for _, c := range candidates[1:] {
		s := bestTitleScore(parsedNorm, c.Titles)
		if s > bestScore {
			best = c
			bestScore = s
		}
	}
	return &Result{AniListID: best.ID, Title: best.Title, Source: "active_list"}, nil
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

// ─────────────────────────────────────────────────────────────────────────────
// Tier 3 — Global Search
// ─────────────────────────────────────────────────────────────────────────────

func matchGlobalSearch(meta *parser.EpisodeMeta) (*Result, error) {
	// Search using the base title (not "Title Season X") because AniList's
	// search doesn't understand the "Season" keyword in many cases.
	results, err := tracker.Search(meta.AnimeTitle)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("chibi search returned no results for %q", meta.AnimeTitle)
	}

	type candidate struct {
		search tracker.SearchResult
		info   *tracker.InfoResult
	}

	candidates := make([]candidate, 0, len(results))
	for _, r := range results {
		c := candidate{search: r}
		info, err := tracker.Info(r.ID)
		if err == nil {
			c.info = info
		}
		candidates = append(candidates, c)
	}

	// If no season was detected, just return the first TV result (or the very
	// first result if nothing is TV).
	if meta.AnimeSeason == "" {
		for _, c := range candidates {
			if c.info != nil && strings.EqualFold(c.info.Format, "TV") {
				return searchCandidateResult(c), nil
			}
		}
		return searchCandidateResult(candidates[0]), nil
	}

	// We have a season number — pick the Nth TV entry.
	season := strings.TrimLeft(meta.AnimeSeason, "0")
	tvIndex := 0
	for _, c := range candidates {
		if c.info != nil && strings.EqualFold(c.info.Format, "TV") {
			tvIndex++
			if fmt.Sprint(tvIndex) == season {
				return searchCandidateResult(c), nil
			}
		}
	}

	// Fallback: just return the first TV result.
	for _, c := range candidates {
		if c.info != nil && strings.EqualFold(c.info.Format, "TV") {
			return searchCandidateResult(c), nil
		}
	}
	return searchCandidateResult(candidates[0]), nil
}

func searchCandidateResult(c struct {
	search tracker.SearchResult
	info   *tracker.InfoResult
}) *Result {
	title := c.search.Title
	if c.info != nil && c.info.Title != "" {
		title = c.info.Title
	}
	return &Result{AniListID: c.search.ID, Title: title, Source: "search"}
}
