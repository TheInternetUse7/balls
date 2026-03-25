package resolver

import (
	"testing"

	"balls/pkg/parser"
	"balls/pkg/tracker"
)

func TestMatchEligibleEntriesPrefersStatusOrder(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Cowboy Bebop"}
	entries := []tracker.ListEntry{
		{
			ID:     "2",
			Status: "PLANNING",
			Title:  "Cowboy Bebop",
			Titles: tracker.Titles{English: "Cowboy Bebop"},
		},
		{
			ID:     "1",
			Status: "CURRENT",
			Title:  "Cowboy Bebop",
			Titles: tracker.Titles{English: "Cowboy Bebop"},
		},
	}

	got := matchEligibleEntries(meta, entries)
	if got == nil {
		t.Fatal("matchEligibleEntries() = nil, want result")
	}
	if got.AniListID != "1" {
		t.Fatalf("AniListID = %q, want %q", got.AniListID, "1")
	}
}

func TestMatchEligibleEntriesMatchesAlternateTitles(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Naruto"}
	entries := []tracker.ListEntry{
		{
			ID:     "20",
			Status: "CURRENT",
			Title:  "Naruto",
			Titles: tracker.Titles{
				Romaji:  "NARUTO",
				English: "Naruto",
				Native:  "NARUTO -ナルト-",
			},
		},
	}

	got := matchEligibleEntries(meta, entries)
	if got == nil {
		t.Fatal("matchEligibleEntries() = nil, want result")
	}
	if got.AniListID != "20" {
		t.Fatalf("AniListID = %q, want %q", got.AniListID, "20")
	}
}

func TestFindEntryByID(t *testing.T) {
	entries := []tracker.ListEntry{
		{ID: "1", Title: "Cowboy Bebop"},
		{ID: "20", Title: "Naruto"},
	}

	got := findEntryByID(entries, "20")
	if got == nil {
		t.Fatal("findEntryByID() = nil, want entry")
	}
	if got.Title != "Naruto" {
		t.Fatalf("Title = %q, want %q", got.Title, "Naruto")
	}
}

func TestStatusPriority(t *testing.T) {
	if statusPriority("CURRENT") <= statusPriority("PLANNING") {
		t.Fatal("CURRENT should outrank PLANNING")
	}
	if statusPriority("PLANNING") <= statusPriority("PAUSED") {
		t.Fatal("PLANNING should outrank PAUSED")
	}
}

func TestFuzzyContainsRejectsEmptyNormalizedTitles(t *testing.T) {
	if FuzzyContains("異世界スーサイド・スクワッド", "Serial Experiments Lain") {
		t.Fatal("FuzzyContains() should reject empty normalized title matches")
	}
}

func TestFuzzyContainsRejectsSingleCharacterNativeFallback(t *testing.T) {
	if FuzzyContains("凸变英雄X", "Serial Experiments Lain") {
		t.Fatal("FuzzyContains() should reject single-character substring matches")
	}
}

func TestFuzzyContainsMatchesWholePhrase(t *testing.T) {
	if !FuzzyContains("High School DxD BorN", "High School DxD") {
		t.Fatal("FuzzyContains() should match whole-phrase prefixes")
	}
}

func TestMatchEligibleEntriesRejectsUnrelatedTitle(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Serial Experiments Lain"}
	entries := []tracker.ListEntry{
		{
			ID:     "166710",
			Status: "CURRENT",
			Title:  "Suicide Squad ISEKAI",
			Titles: tracker.Titles{
				Romaji:  "Isekai Suicide Squad",
				English: "Suicide Squad ISEKAI",
				Native:  "異世界スーサイド・スクワッド",
			},
		},
	}

	got := matchEligibleEntries(meta, entries)
	if got != nil {
		t.Fatalf("matchEligibleEntries() = %+v, want nil", got)
	}
}
