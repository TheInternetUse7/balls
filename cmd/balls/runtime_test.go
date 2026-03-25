package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"balls/pkg/outbox"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
)

func TestWatcherRuntimeWritesWaitingSnapshot(t *testing.T) {
	session := &state.Session{}
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store := statuspkg.NewStoreAt(filepath.Join(t.TempDir(), "status.json"))
	outboxStore, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt(outbox) error = %v", err)
	}
	runtime := newWatcherRuntimeWithStore(session, store, outboxStore, 85.0, func() time.Time { return now })

	if err := runtime.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runtime.Close()

	if err := runtime.Transition(statuspkg.PhaseWaitingForMPV, "Waiting for mpv IPC socket.", errors.New("mpv missing")); err != nil {
		t.Fatalf("Transition() error = %v", err)
	}

	snap, err := store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	if snap.Phase != statuspkg.PhaseWaitingForMPV {
		t.Fatalf("Phase = %q, want %q", snap.Phase, statuspkg.PhaseWaitingForMPV)
	}
	if snap.LastError == "" {
		t.Fatal("LastError = empty, want persisted error")
	}
	if snap.PercentThreshold != 85.0 {
		t.Fatalf("PercentThreshold = %v, want 85.0", snap.PercentThreshold)
	}
}

func TestWatcherRuntimePersistsResolvedAndUpdatedState(t *testing.T) {
	session := &state.Session{}
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store := statuspkg.NewStoreAt(filepath.Join(t.TempDir(), "status.json"))
	outboxStore, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt(outbox) error = %v", err)
	}
	runtime := newWatcherRuntimeWithStore(session, store, outboxStore, 85.0, func() time.Time { return now })

	if err := runtime.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runtime.Close()

	session.Reset("Cowboy Bebop - 01.mkv", "Cowboy Bebop", "01")
	session.SetPlaybackPercent(42.5)
	if ok := session.SetResolved("Cowboy Bebop - 01.mkv", "1", "01", "cache"); !ok {
		t.Fatal("SetResolved() = false, want true")
	}

	if err := runtime.Transition(statuspkg.PhaseReady, "Ready to update AniList for \"Cowboy Bebop\".", nil); err != nil {
		t.Fatalf("Transition(ready) error = %v", err)
	}

	snap, err := store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if snap.AnimeTitle != "Cowboy Bebop" || snap.AniListID != "1" || snap.Source != "cache" {
		t.Fatalf("ready snapshot = %+v, want resolved fields", snap)
	}

	session.MarkUpdated()
	if err := runtime.Transition(statuspkg.PhaseUpdated, "AniList updated for \"Cowboy Bebop\".", nil); err != nil {
		t.Fatalf("Transition(updated) error = %v", err)
	}

	snap, err = store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if snap.Phase != statuspkg.PhaseUpdated {
		t.Fatalf("Phase = %q, want %q", snap.Phase, statuspkg.PhaseUpdated)
	}
}

func TestWatcherRuntimePersistsResolvingAndErrorState(t *testing.T) {
	session := &state.Session{}
	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	store := statuspkg.NewStoreAt(filepath.Join(t.TempDir(), "status.json"))
	outboxStore, err := outbox.LoadAt(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatalf("LoadAt(outbox) error = %v", err)
	}
	runtime := newWatcherRuntimeWithStore(session, store, outboxStore, 85.0, func() time.Time { return now })

	if err := runtime.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer runtime.Close()

	session.Reset("Panty and Stocking 03.mkv", "Panty and Stocking with Garterbelt", "03")
	if err := runtime.Transition(statuspkg.PhaseResolving, "Resolving AniList entry for \"Panty and Stocking with Garterbelt\".", nil); err != nil {
		t.Fatalf("Transition(resolving) error = %v", err)
	}

	snap, err := store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if snap.Phase != statuspkg.PhaseResolving || snap.AnimeTitle != "Panty and Stocking with Garterbelt" || snap.Episode != "03" {
		t.Fatalf("resolving snapshot = %+v, want parsed media fields", snap)
	}

	resolveErr := errors.New("no eligible AniList entry found")
	if err := runtime.Transition(statuspkg.PhaseError, "Could not resolve AniList entry.", resolveErr); err != nil {
		t.Fatalf("Transition(error) error = %v", err)
	}

	snap, err = store.Read()
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if snap.Phase != statuspkg.PhaseError || snap.LastError != resolveErr.Error() {
		t.Fatalf("error snapshot = %+v, want persisted error phase", snap)
	}
}

func TestWaitingLoggerCollapsesRetryNoise(t *testing.T) {
	start := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	var logger waitingLogger

	logger.Enter(start)

	for _, offset := range []time.Duration{5 * time.Second, 10 * time.Second, 25 * time.Second} {
		if logger.ShouldLogSummary(start.Add(offset)) {
			t.Fatalf("ShouldLogSummary(%s) = true before 30s", offset)
		}
	}
	if !logger.ShouldLogSummary(start.Add(30 * time.Second)) {
		t.Fatal("ShouldLogSummary(30s) = false, want true")
	}
	if logger.ShouldLogSummary(start.Add(35 * time.Second)) {
		t.Fatal("ShouldLogSummary(35s) = true, want false")
	}
	if !logger.ShouldLogSummary(start.Add(60 * time.Second)) {
		t.Fatal("ShouldLogSummary(60s) = false, want true")
	}
}

func TestRenderStatusOutputs(t *testing.T) {
	if !strings.Contains(renderMissingStatus(), "not currently running") {
		t.Fatal("renderMissingStatus() did not explain missing watcher")
	}

	now := time.Date(2026, 3, 25, 10, 0, 15, 0, time.UTC)
	fresh := &statuspkg.Snapshot{
		Phase:            statuspkg.PhaseReady,
		Message:          "Ready to update AniList.",
		UpdatedAt:        now.Add(-5 * time.Second),
		CurrentFile:      "Cowboy Bebop - 01.mkv",
		AnimeTitle:       "Cowboy Bebop",
		Episode:          "01",
		PlaybackPercent:  42.5,
		PercentThreshold: 85.0,
		AniListID:        "1",
		Source:           "cache",
		PendingUpdates:   2,
		FailedUpdates:    1,
		LastSyncAttempt:  now.Add(-3 * time.Second),
		NextSyncAt:       now.Add(27 * time.Second),
		LastSyncError:    "offline",
	}
	freshOut := renderSnapshotStatus(fresh, now)
	if !strings.Contains(freshOut, "[balls] status: ready") || !strings.Contains(freshOut, "AniList  : ID 1 via cache") {
		t.Fatalf("fresh status output missing expected fields:\n%s", freshOut)
	}
	if !strings.Contains(freshOut, "Updated  : 5s ago") {
		t.Fatalf("fresh status output missing updated age:\n%s", freshOut)
	}
	if !strings.Contains(freshOut, "Sync     : 2 pending, 1 failed") || !strings.Contains(freshOut, "Sync Err : offline") {
		t.Fatalf("fresh status output missing sync fields:\n%s", freshOut)
	}

	waiting := &statuspkg.Snapshot{
		Phase:            statuspkg.PhaseWaitingForMPV,
		Message:          "Waiting for mpv IPC socket.",
		UpdatedAt:        now,
		PercentThreshold: 85.0,
	}
	waitingOut := renderSnapshotStatus(waiting, now)
	if !strings.Contains(waitingOut, "[balls] status: waiting_for_mpv") || !strings.Contains(waitingOut, "Updated  : just now") {
		t.Fatalf("waiting status output missing expected fields:\n%s", waitingOut)
	}

	stale := &statuspkg.Snapshot{
		Phase:            statuspkg.PhaseWaitingForMPV,
		Message:          "Waiting for mpv IPC socket.",
		UpdatedAt:        now.Add(-20 * time.Second),
		PercentThreshold: 85.0,
		LastError:        "mpv missing",
	}
	staleOut := renderSnapshotStatus(stale, now)
	if !strings.Contains(staleOut, "[balls] status: stale") || !strings.Contains(staleOut, "Last Phase: waiting_for_mpv") {
		t.Fatalf("stale status output missing expected fields:\n%s", staleOut)
	}
	if !strings.Contains(staleOut, "Error    : mpv missing") {
		t.Fatalf("stale status output missing last error:\n%s", staleOut)
	}
}
