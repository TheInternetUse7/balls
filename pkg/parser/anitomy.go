// Package parser wraps the anitogo library to extract clean metadata from
// messy anime episode filenames.
package parser

import (
	"fmt"

	"github.com/nssteinbrenner/anitogo"
)

// EpisodeMeta holds the extracted title, season, episode, and the search query
// that should be sent to chibi.
type EpisodeMeta struct {
	AnimeTitle    string
	AnimeSeason   string // empty when no season is detected
	EpisodeNumber string
	// SearchQuery is the string to pass to `chibi search`. When a season is
	// present it looks like "Title Season 3"; otherwise it equals AnimeTitle.
	SearchQuery string
}

// Parse attempts to extract an EpisodeMeta from a filename string.
// Returns an error if the episode number is not found (e.g., a movie).
func Parse(filename string) (*EpisodeMeta, error) {
	elements := anitogo.Parse(filename, anitogo.DefaultOptions)

	title := elements.AnimeTitle
	if title == "" {
		return nil, fmt.Errorf("no anime title detected in: %q", filename)
	}

	episode := ""
	if len(elements.EpisodeNumber) > 0 {
		episode = elements.EpisodeNumber[0]
	}

	if episode == "" {
		return nil, fmt.Errorf("no episode number detected in: %q – skipping tracking", filename)
	}

	// Build the search query — append season when anitogo detected one so
	// that multi-season shows resolve to the correct AniList entry.
	season := ""
	searchQuery := title
	if len(elements.AnimeSeason) > 0 {
		season = elements.AnimeSeason[0]
		searchQuery = title + " Season " + season
	}

	return &EpisodeMeta{
		AnimeTitle:    title,
		AnimeSeason:   season,
		EpisodeNumber: episode,
		SearchQuery:   searchQuery,
	}, nil
}
