package tracker

import "testing"

func TestDecodeSearchResults(t *testing.T) {
	results, err := decodeSearchResults([]byte(`[
  {
    "id": 1,
    "titles": {
      "romaji": "Cowboy Bebop",
      "english": "Cowboy Bebop",
      "native": "カウボーイビバップ"
    }
  }
]`))
	if err != nil {
		t.Fatalf("decodeSearchResults() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].ID != "1" {
		t.Fatalf("results[0].ID = %q, want %q", results[0].ID, "1")
	}
	if results[0].Title != "Cowboy Bebop" {
		t.Fatalf("results[0].Title = %q, want %q", results[0].Title, "Cowboy Bebop")
	}
	if len(results[0].Titles.All()) != 2 {
		t.Fatalf("len(results[0].Titles.All()) = %d, want 2 unique titles", len(results[0].Titles.All()))
	}
}

func TestDecodeListEntries(t *testing.T) {
	entries, err := decodeListEntries([]byte(`[
  {
    "id": 20,
    "status": "CURRENT",
    "progress": 198,
    "titles": {
      "romaji": "NARUTO",
      "english": "Naruto",
      "native": "NARUTO -ナルト-"
    }
  }
]`))
	if err != nil {
		t.Fatalf("decodeListEntries() error = %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	if entries[0].ID != "20" {
		t.Fatalf("entries[0].ID = %q, want %q", entries[0].ID, "20")
	}
	if entries[0].Status != "CURRENT" {
		t.Fatalf("entries[0].Status = %q, want %q", entries[0].Status, "CURRENT")
	}
	if entries[0].Progress != 198 {
		t.Fatalf("entries[0].Progress = %d, want %d", entries[0].Progress, 198)
	}
	if entries[0].Title != "Naruto" {
		t.Fatalf("entries[0].Title = %q, want %q", entries[0].Title, "Naruto")
	}
}

func TestDecodeInfoResult(t *testing.T) {
	info, err := decodeInfoResult([]byte(`{
  "id": 1,
  "format": "TV",
  "titles": {
    "romaji": "Cowboy Bebop",
    "english": "Cowboy Bebop",
    "native": "カウボーイビバップ"
  }
}`))
	if err != nil {
		t.Fatalf("decodeInfoResult() error = %v", err)
	}
	if info.ID != "1" {
		t.Fatalf("info.ID = %q, want %q", info.ID, "1")
	}
	if info.Format != "TV" {
		t.Fatalf("info.Format = %q, want %q", info.Format, "TV")
	}
	if info.Title != "Cowboy Bebop" {
		t.Fatalf("info.Title = %q, want %q", info.Title, "Cowboy Bebop")
	}
}
