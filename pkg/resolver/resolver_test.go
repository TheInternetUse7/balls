package resolver

import (
	"errors"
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

type fakeTracker struct {
	entries   []tracker.ListEntry
	titles    map[string]tracker.Titles
	lookupIDs []string
	listErr   error
	lookupErr error
}

func (f *fakeTracker) List() ([]tracker.ListEntry, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.entries, nil
}

func (f *fakeTracker) LookupTitles(ids []string) (map[string]tracker.Titles, error) {
	f.lookupIDs = append(f.lookupIDs, ids...)
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	return f.titles, nil
}

func TestResolveEnrichesTitlesAfterPrimaryTitleMiss(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Shingeki no Kyojin"}
	relDB := &db.DB{Relations: make(map[string]db.Relation)}
	client := &fakeTracker{
		entries: []tracker.ListEntry{
			{
				ID:     "16498",
				Status: "CURRENT",
				Title:  "Attack on Titan",
				Titles: tracker.Titles{English: "Attack on Titan"},
			},
		},
		titles: map[string]tracker.Titles{
			"16498": {
				Romaji:  "Shingeki no Kyojin",
				English: "Attack on Titan",
			},
		},
	}

	got, err := Resolve(meta, relDB, client)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.AniListID != "16498" || got.Title != "Attack on Titan" {
		t.Fatalf("Resolve() = %+v, want enriched match", got)
	}
	if len(client.lookupIDs) != 1 || client.lookupIDs[0] != "16498" {
		t.Fatalf("LookupTitles IDs = %v, want [16498]", client.lookupIDs)
	}
	rel, ok := relDB.Lookup(cacheKey(meta))
	if !ok || rel.AniListID != "16498" {
		t.Fatalf("relation cache = %+v, ok = %v, want 16498", rel, ok)
	}
}

func TestResolveSkipsTitleLookupWhenPrimaryMatches(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Cowboy Bebop"}
	relDB := &db.DB{Relations: make(map[string]db.Relation)}
	client := &fakeTracker{
		entries: []tracker.ListEntry{
			{
				ID:     "1",
				Status: "CURRENT",
				Title:  "Cowboy Bebop",
				Titles: tracker.Titles{English: "Cowboy Bebop"},
			},
		},
	}

	got, err := Resolve(meta, relDB, client)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.AniListID != "1" {
		t.Fatalf("AniListID = %q, want 1", got.AniListID)
	}
	if len(client.lookupIDs) != 0 {
		t.Fatalf("LookupTitles IDs = %v, want no lookup", client.lookupIDs)
	}
}

func TestResolveReportsTitleLookupFailure(t *testing.T) {
	meta := &parser.EpisodeMeta{AnimeTitle: "Unknown Show"}
	relDB := &db.DB{Relations: make(map[string]db.Relation)}
	client := &fakeTracker{
		entries: []tracker.ListEntry{
			{ID: "1", Status: "CURRENT", Title: "Cowboy Bebop", Titles: tracker.Titles{English: "Cowboy Bebop"}},
		},
		lookupErr: errors.New("offline"),
	}

	if _, err := Resolve(meta, relDB, client); err == nil {
		t.Fatal("Resolve() error = nil, want lookup failure")
	}
}
