package resolver

import (
	"testing"

	"balls/pkg/db"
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

func TestResolveWithEntriesPrefersCacheFirst(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Cowboy Bebop"}
	relDB := &db.DB{
		Relations: map[string]db.Relation{
			Normalize("Cowboy Bebop"): {
				AniListID: "99",
				Title:     "Cowboy Bebop",
				Source:    "manual",
			},
		},
	}

	got, err := ResolveWithEntries(meta, relDB, []tracker.ListEntry{
		{
			ID:     "1",
			Status: "CURRENT",
			Title:  "Cowboy Bebop",
			Titles: tracker.Titles{English: "Cowboy Bebop"},
		},
	})
	if err != nil {
		t.Fatalf("ResolveWithEntries() error = %v", err)
	}
	if got.AniListID != "99" || got.Source != "cache" {
		t.Fatalf("ResolveWithEntries() = %+v, want cache relation", got)
	}
}

func TestEligibleEntriesFromPreservesStatusPriority(t *testing.T) {
	got := eligibleEntriesFrom([]tracker.ListEntry{
		{ID: "3", Status: "PAUSED"},
		{ID: "2", Status: "PLANNING"},
		{ID: "1", Status: "CURRENT"},
		{ID: "4", Status: "COMPLETED"},
	})
	if len(got) != 3 {
		t.Fatalf("len(eligible) = %d, want 3", len(got))
	}
	if got[0].ID != "1" || got[1].ID != "2" || got[2].ID != "3" {
		t.Fatalf("eligibleEntriesFrom() order = %+v, want CURRENT/PLANNING/PAUSED", got)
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
