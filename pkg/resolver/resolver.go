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

var eligibleStatuses = []string{"CURRENT", "PLANNING", "PAUSED"}

// Tracker is the subset of the Chibi client used for resolution.
type Tracker interface {
	List() ([]tracker.ListEntry, error)
	LookupTitles(ids []string) (map[string]tracker.Titles, error)
}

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
// If the primary cached titles do not match, it fetches full title metadata
// (including alternate titles and synonyms) for eligible entries and retries.
func Resolve(meta *parser.EpisodeMeta, relDB *db.DB, client Tracker) (*Result, error) {
	key := cacheKey(meta)
	if res := resolveFromCache(meta, relDB); res != nil {
		fmt.Printf("[balls/resolver] ✓ Matched via Cache (key=%q)\n", key)
		return res, nil
	}

	entries, err := client.List()
	if err != nil {
		return nil, err
	}
	if res := matchEntriesAndRecord(meta, relDB, entries); res != nil {
		return res, nil
	}

	enriched, err := enrichEligibleEntries(entries, client)
	if err != nil {
		return nil, fmt.Errorf("no local title match and metadata lookup failed: %w", err)
	}
	if res := matchEntriesAndRecord(meta, relDB, enriched); res != nil {
		return res, nil
	}

	return nil, fmt.Errorf("no eligible AniList entry found in watching, planning, or paused for %q", meta.AnimeTitle)
}

// ResolveWithEntries resolves a parsed episode using a caller-provided AniList
// list snapshot.
func ResolveWithEntries(meta *parser.EpisodeMeta, relDB *db.DB, entries []tracker.ListEntry) (*Result, error) {
	key := cacheKey(meta)
	if res := resolveFromCache(meta, relDB); res != nil {
		fmt.Printf("[balls/resolver] ✓ Matched via Cache (key=%q)\n", key)
		return res, nil
	}

	if res := matchEntriesAndRecord(meta, relDB, entries); res != nil {
		return res, nil
	}

	return nil, fmt.Errorf("no eligible AniList entry found in watching, planning, or paused for %q", meta.AnimeTitle)
}

func matchEntriesAndRecord(meta *parser.EpisodeMeta, relDB *db.DB, entries []tracker.ListEntry) *Result {
	key := cacheKey(meta)
	if res := matchEligibleEntries(meta, eligibleEntriesFrom(entries)); res != nil {
		fmt.Printf("[balls/resolver] ✓ Matched via Eligible List → %s (%s)\n", res.Title, res.AniListID)
		_ = relDB.Put(key, db.Relation{
			AniListID: res.AniListID,
			Title:     res.Title,
			Source:    "active_list",
		})
		return res
	}
	return nil
}

func enrichEligibleEntries(entries []tracker.ListEntry, client Tracker) ([]tracker.ListEntry, error) {
	eligible := eligibleEntriesFrom(entries)
	if len(eligible) == 0 {
		return entries, nil
	}

	ids := make([]string, 0, len(eligible))
	for _, entry := range eligible {
		ids = append(ids, entry.ID)
	}
	titlesByID, err := client.LookupTitles(ids)
	if err != nil {
		return nil, err
	}

	enriched := make([]tracker.ListEntry, len(entries))
	copy(enriched, entries)
	for i := range enriched {
		fetched, ok := titlesByID[enriched[i].ID]
		if !ok {
			continue
		}
		enriched[i].Titles = enriched[i].Titles.Merge(fetched)
		enriched[i].Title = enriched[i].Titles.Preferred()
	}
	return enriched, nil
}

// ─────────────────────────────────────────────────────────────────────────────
// Tier 2 — Eligible List
// ─────────────────────────────────────────────────────────────────────────────

func resolveFromCache(meta *parser.EpisodeMeta, relDB *db.DB) *Result {
	rel, ok := relDB.Lookup(cacheKey(meta))
	if !ok {
		return nil
	}
	return &Result{
		AniListID: rel.AniListID,
		Title:     rel.Title,
		Source:    "cache",
	}
}

func eligibleEntriesFrom(entries []tracker.ListEntry) []tracker.ListEntry {
	var eligible []tracker.ListEntry
	seen := make(map[string]struct{})

	for _, wanted := range eligibleStatuses {
		for _, entry := range entries {
			if !strings.EqualFold(strings.TrimSpace(entry.Status), wanted) {
				continue
			}
			if _, ok := seen[entry.ID]; ok {
				continue
			}
			seen[entry.ID] = struct{}{}
			eligible = append(eligible, entry)
		}
	}
	return eligible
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
