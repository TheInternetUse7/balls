// Package tracker wraps the `chibi` CLI to search for anime on AniList,
// fetch the user's watching list, and update watch progress.
package tracker

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// SearchResult is a single row from `chibi search` output.
type SearchResult struct {
	ID     string
	Format string
	Score  string
	Title  string
}

// ListEntry is a single row from `chibi list` output.
type ListEntry struct {
	ID       string
	Format   string
	Progress string
	Title    string
}

// chibiTableRow matches a data row: leading spaces, an integer ID, then the
// remaining columns separated by 2+ spaces.
// Example rows:
//
//	  11617        Tv       69%  High School DxD
//	 162669        Tv      5/22  To Your Eternity Season 3
var rowRe = regexp.MustCompile(`^\s*(\d+)\s{2,}(\S+)\s{2,}(\S+)\s{2,}(.+?)\s*$`)

// Search runs `chibi search "<query>"` and returns all parsed results.
func Search(query string) ([]SearchResult, error) {
	out, err := exec.Command("chibi", "search", query).Output()
	if err != nil {
		return nil, fmt.Errorf("chibi search failed: %w", err)
	}
	var results []SearchResult
	for _, line := range strings.Split(string(out), "\n") {
		m := rowRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		results = append(results, SearchResult{
			ID:     m[1],
			Format: m[2],
			Score:  m[3],
			Title:  m[4],
		})
	}
	return results, nil
}

// List runs `chibi list` and returns the user's current anime list.
func List() ([]ListEntry, error) {
	out, err := exec.Command("chibi", "list").Output()
	if err != nil {
		return nil, fmt.Errorf("chibi list failed: %w", err)
	}
	var entries []ListEntry
	for _, line := range strings.Split(string(out), "\n") {
		m := rowRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		entries = append(entries, ListEntry{
			ID:       m[1],
			Format:   m[2],
			Progress: m[3],
			Title:    m[4],
		})
	}
	return entries, nil
}

// Update runs `chibi update <id> --progress <episode>` to mark the episode
// as watched on AniList.
func Update(anilistID, episode string) error {
	out, err := exec.Command("chibi", "update", anilistID, "--progress", episode).CombinedOutput()
	if err != nil {
		return fmt.Errorf("chibi update failed: %w\nOutput: %s", err, string(out))
	}
	fmt.Printf("[balls/tracker] AniList updated — ID: %s  Episode: %s\n", anilistID, episode)
	return nil
}
