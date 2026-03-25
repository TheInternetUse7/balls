package status

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreWriteAndRead(t *testing.T) {
	store := NewStoreAt(filepath.Join(t.TempDir(), "status.json"))

	want := Snapshot{
		PID:              1234,
		Phase:            PhaseReady,
		Message:          "Ready to update AniList.",
		UpdatedAt:        time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC),
		CurrentFile:      "Cowboy Bebop - 01.mkv",
		AnimeTitle:       "Cowboy Bebop",
		Episode:          "01",
		PlaybackPercent:  42.5,
		PercentThreshold: 85.0,
		AniListID:        "1",
		Source:           "cache",
	}

	if err := store.Write(want); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	got, err := store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	if got.Phase != want.Phase || got.AniListID != want.AniListID || got.PlaybackPercent != want.PlaybackPercent {
		t.Fatalf("Read() = %+v, want %+v", got, want)
	}
}

func TestStoreWriteReplacesExistingSnapshot(t *testing.T) {
	store := NewStoreAt(filepath.Join(t.TempDir(), "status.json"))

	first := Snapshot{
		Phase:            PhaseWaitingForMPV,
		Message:          "Waiting for mpv IPC socket.",
		UpdatedAt:        time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC),
		PercentThreshold: 85.0,
	}
	second := Snapshot{
		Phase:            PhaseUpdated,
		Message:          "AniList updated.",
		UpdatedAt:        time.Date(2026, 3, 25, 10, 0, 5, 0, time.UTC),
		AnimeTitle:       "Cowboy Bebop",
		Episode:          "01",
		PercentThreshold: 85.0,
	}

	if err := store.Write(first); err != nil {
		t.Fatalf("Write(first) error = %v", err)
	}
	if err := store.Write(second); err != nil {
		t.Fatalf("Write(second) error = %v", err)
	}

	got, err := store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if got.Phase != PhaseUpdated || got.AnimeTitle != "Cowboy Bebop" {
		t.Fatalf("Read() = %+v, want second snapshot", got)
	}

	entries, err := os.ReadDir(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "status-") && strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("unexpected temp file left behind: %s", entry.Name())
		}
	}
}

func TestIsStale(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 15, 0, time.UTC)
	fresh := Snapshot{UpdatedAt: now.Add(-10 * time.Second)}
	stale := Snapshot{UpdatedAt: now.Add(-16 * time.Second)}

	if IsStale(fresh, now) {
		t.Fatal("fresh snapshot reported as stale")
	}
	if !IsStale(stale, now) {
		t.Fatal("stale snapshot reported as fresh")
	}
}
