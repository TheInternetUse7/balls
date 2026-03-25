package outbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreAddReadAndSnapshot(t *testing.T) {
	store, err := LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	first := Item{
		ID:         "one",
		CreatedAt:  time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC),
		AnimeTitle: "Cowboy Bebop",
		Episode:    "01",
		State:      StatePending,
	}
	second := Item{
		ID:         "two",
		CreatedAt:  time.Date(2026, 3, 25, 10, 1, 0, 0, time.UTC),
		AnimeTitle: "Samurai Champloo",
		Episode:    "02",
		State:      StateFailed,
	}

	if err := store.Add(first); err != nil {
		t.Fatalf("Add(first) error = %v", err)
	}
	if err := store.Add(second); err != nil {
		t.Fatalf("Add(second) error = %v", err)
	}
	if err := store.SetSyncMeta(first.CreatedAt, first.CreatedAt.Add(30*time.Second), "offline"); err != nil {
		t.Fatalf("SetSyncMeta() error = %v", err)
	}

	reloaded, err := LoadAt(store.Path())
	if err != nil {
		t.Fatalf("LoadAt(reload) error = %v", err)
	}

	items := reloaded.Items()
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	if items[0].ID != "one" || items[1].ID != "two" {
		t.Fatalf("items = %+v, want insertion order", items)
	}

	snap := reloaded.Snapshot()
	if snap.PendingUpdates != 1 || snap.FailedUpdates != 1 {
		t.Fatalf("snapshot counts = %+v, want 1 pending and 1 failed", snap)
	}
	if snap.LastSyncError != "offline" {
		t.Fatalf("LastSyncError = %q, want %q", snap.LastSyncError, "offline")
	}
}

func TestStoreUpsertRemoveAndPendingItems(t *testing.T) {
	store, err := LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	first := Item{ID: "one", CreatedAt: time.Now().UTC(), Episode: "01"}
	second := Item{ID: "two", CreatedAt: time.Now().UTC().Add(time.Second), Episode: "02", State: StateFailed}

	if err := store.Add(first); err != nil {
		t.Fatalf("Add(first) error = %v", err)
	}
	if err := store.Upsert(second); err != nil {
		t.Fatalf("Upsert(second) error = %v", err)
	}

	first.Episode = "03"
	first.AttemptCount = 2
	if err := store.Upsert(first); err != nil {
		t.Fatalf("Upsert(first) error = %v", err)
	}

	pending := store.PendingItems()
	if len(pending) != 1 || pending[0].Episode != "03" {
		t.Fatalf("PendingItems() = %+v, want updated pending item", pending)
	}

	if err := store.Remove("one"); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if store.HasPending() {
		t.Fatal("HasPending() = true, want false after removing only pending item")
	}
}

func TestStoreFlushLeavesNoTempFiles(t *testing.T) {
	store, err := LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	if err := store.Add(Item{ID: "one", CreatedAt: time.Now().UTC(), Episode: "01"}); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if err := store.Upsert(Item{ID: "one", CreatedAt: time.Now().UTC(), Episode: "02"}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}

	entries, err := os.ReadDir(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "outbox-") && strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("unexpected temp file left behind: %s", entry.Name())
		}
	}
}
