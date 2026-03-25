package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"balls/pkg/db"
	"balls/pkg/ipc"
	"balls/pkg/outbox"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
	"balls/pkg/tracker"
)

func TestSyncManagerQueuesNetworkFailureAndSchedulesRetry(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	manager := newSyncManagerWithServices(store, &db.DB{}, nil, syncServices{
		list: func() ([]tracker.ListEntry, error) {
			return nil, errors.New("chibi list failed")
		},
		update: func(string, string) error { return nil },
		probe: func(time.Duration) error {
			return errors.New("offline")
		},
		now: func() time.Time { return now },
	})

	queued, err := manager.HandleThreshold(state.SessionSnapshot{
		CurrentFile: "Cowboy Bebop - 01.mkv",
		AnimeTitle:  "Cowboy Bebop",
		SearchQuery: "Cowboy Bebop",
		Episode:     "01",
		AniListID:   "1",
	})
	if err != nil {
		t.Fatalf("HandleThreshold() error = %v", err)
	}
	if !queued {
		t.Fatal("HandleThreshold() queued = false, want true")
	}

	items := store.PendingItems()
	if len(items) != 1 {
		t.Fatalf("len(PendingItems()) = %d, want 1", len(items))
	}
	if items[0].AttemptCount != 1 {
		t.Fatalf("AttemptCount = %d, want 1", items[0].AttemptCount)
	}
	if got := items[0].NextAttemptAt; !got.Equal(now.Add(30 * time.Second)) {
		t.Fatalf("NextAttemptAt = %v, want %v", got, now.Add(30*time.Second))
	}
}

func TestSyncManagerDrainSkipsSatisfiedEpisodeAndProcessesNextFIFO(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	if err := store.Add(outbox.Item{
		ID:         "one",
		CreatedAt:  now,
		AnimeTitle: "Cowboy Bebop",
		Episode:    "01",
		AniListID:  "1",
		State:      outbox.StatePending,
	}); err != nil {
		t.Fatalf("Add(first) error = %v", err)
	}
	if err := store.Add(outbox.Item{
		ID:         "two",
		CreatedAt:  now.Add(time.Second),
		AnimeTitle: "Cowboy Bebop",
		Episode:    "02",
		AniListID:  "1",
		State:      outbox.StatePending,
	}); err != nil {
		t.Fatalf("Add(second) error = %v", err)
	}

	var updates []string
	manager := newSyncManagerWithServices(store, &db.DB{}, nil, syncServices{
		list: func() ([]tracker.ListEntry, error) {
			return []tracker.ListEntry{{ID: "1", Progress: 1, Title: "Cowboy Bebop"}}, nil
		},
		update: func(id, episode string) error {
			updates = append(updates, id+":"+episode)
			return nil
		},
		probe: func(time.Duration) error { return nil },
		now:   func() time.Time { return now },
	})

	manager.drainPending()

	if len(updates) != 1 || updates[0] != "1:02" {
		t.Fatalf("updates = %+v, want only second episode update", updates)
	}
	if store.HasPending() {
		t.Fatal("HasPending() = true, want empty queue after drain")
	}
}

func TestSyncManagerDrainMarksTerminalFailureAndContinues(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	if err := store.Add(outbox.Item{ID: "one", CreatedAt: now, Episode: "01", AniListID: "1"}); err != nil {
		t.Fatalf("Add(first) error = %v", err)
	}
	if err := store.Add(outbox.Item{ID: "two", CreatedAt: now.Add(time.Second), Episode: "02", AniListID: "2"}); err != nil {
		t.Fatalf("Add(second) error = %v", err)
	}

	manager := newSyncManagerWithServices(store, &db.DB{}, nil, syncServices{
		list: func() ([]tracker.ListEntry, error) {
			return []tracker.ListEntry{{ID: "1", Progress: 0}, {ID: "2", Progress: 0}}, nil
		},
		update: func(id, episode string) error {
			if id == "1" {
				return errors.New("bad auth")
			}
			return nil
		},
		probe: func(time.Duration) error { return nil },
		now:   func() time.Time { return now },
	})

	manager.drainPending()

	snap := store.Snapshot()
	if snap.FailedUpdates != 1 || snap.PendingUpdates != 0 {
		t.Fatalf("snapshot = %+v, want 1 failed and 0 pending", snap)
	}
	items := store.Items()
	if len(items) != 1 || items[0].ID != "one" || items[0].State != outbox.StateFailed {
		t.Fatalf("items = %+v, want only first failed item left", items)
	}
}

func TestSyncManagerResolvesDeferredItemAfterConnectivityReturns(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt() error = %v", err)
	}

	var online bool
	manager := newSyncManagerWithServices(store, &db.DB{}, nil, syncServices{
		list: func() ([]tracker.ListEntry, error) {
			if !online {
				return nil, errors.New("list offline")
			}
			return []tracker.ListEntry{
				{
					ID:       "20745",
					Status:   "CURRENT",
					Progress: 4,
					Title:    "High School DxD BorN",
					Titles:   tracker.Titles{English: "High School DxD BorN"},
				},
			}, nil
		},
		update: func(string, string) error { return nil },
		probe: func(time.Duration) error {
			if !online {
				return errors.New("offline")
			}
			return nil
		},
		now: func() time.Time { return now },
	})

	queued, err := manager.HandleThreshold(state.SessionSnapshot{
		CurrentFile:   "High School DxD - S03E05.mkv",
		AnimeTitle:    "High School DxD",
		AnimeSeason:   "03",
		SearchQuery:   "High School DxD Season 03",
		Episode:       "05",
		DeliveryState: state.DeliveryStatePendingNetwork,
	})
	if err != nil {
		t.Fatalf("HandleThreshold() error = %v", err)
	}
	if !queued {
		t.Fatal("HandleThreshold() queued = false, want true")
	}

	online = true
	now = now.Add(31 * time.Second)
	manager.drainPending()

	if store.HasPending() {
		t.Fatal("HasPending() = true, want deferred item drained after connectivity returns")
	}
}

func TestHandlePercentPosDoesNotReenqueueQueuedSession(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	statusStore := statuspkg.NewStoreAt(filepath.Join(t.TempDir(), "status.json"))
	outboxStore, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt(outbox) error = %v", err)
	}
	runtime := newWatcherRuntimeWithStore(&state.Session{}, statusStore, outboxStore, 85.0, func() time.Time { return now })

	manager := newSyncManagerWithServices(outboxStore, &db.DB{}, runtime, syncServices{
		list: func() ([]tracker.ListEntry, error) {
			return nil, errors.New("list offline")
		},
		update: func(string, string) error { return nil },
		probe:  func(time.Duration) error { return errors.New("offline") },
		now:    func() time.Time { return now },
	})

	session := &state.Session{}
	session.Reset("Cowboy Bebop - 01.mkv", "Cowboy Bebop", "01")
	if ok := session.SetResolved("Cowboy Bebop - 01.mkv", "1", "01", "cache"); !ok {
		t.Fatal("SetResolved() = false, want true")
	}

	handlePercentPos(ipcEventPercent(90), session, 85.0, runtime, manager)
	handlePercentPos(ipcEventPercent(95), session, 85.0, runtime, manager)

	if got := len(outboxStore.PendingItems()); got != 1 {
		t.Fatalf("len(PendingItems()) = %d, want 1", got)
	}
}

func ipcEventPercent(percent float64) ipc.MPVEvent {
	return ipc.MPVEvent{Data: percent}
}
