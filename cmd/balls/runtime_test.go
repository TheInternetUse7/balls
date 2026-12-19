package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"balls/pkg/state"
	statuspkg "balls/pkg/status"
)

func TestWatcherRuntimeSnapshotWaiting(t *testing.T) {
	session := &state.Session{}
	runtime := newWatcherRuntime(session, 85.0)

	runtime.Transition(statuspkg.PhaseWaitingForMPV, "Waiting for mpv IPC socket.", errors.New("mpv missing"))
	snap := runtime.snapshot()

	if snap.Phase != statuspkg.PhaseWaitingForMPV {
		t.Fatalf("Phase = %q, want %q", snap.Phase, statuspkg.PhaseWaitingForMPV)
	}
	if snap.PID <= 0 {
		t.Fatalf("PID = %d, want current process PID", snap.PID)
	}
	if snap.LastError == "" {
		t.Fatal("LastError = empty, want error in snapshot")
	}
	if snap.PercentThreshold != 85.0 {
		t.Fatalf("PercentThreshold = %v, want 85.0", snap.PercentThreshold)
	}
}

func TestWatcherRuntimeSnapshotResolvedAndUpdatedState(t *testing.T) {
	session := &state.Session{}
	runtime := newWatcherRuntime(session, 85.0)

	session.Reset("Cowboy Bebop - 01.mkv", "Cowboy Bebop", "01")
	session.SetPlaybackPercent(42.5)
	if ok := session.SetResolved("Cowboy Bebop - 01.mkv", "1", "01", "cache"); !ok {
		t.Fatal("SetResolved() = false, want true")
	}

	runtime.Transition(statuspkg.PhaseReady, "Ready to update AniList for \"Cowboy Bebop\".", nil)
	snap := runtime.snapshot()
	if snap.AnimeTitle != "Cowboy Bebop" || snap.AniListID != "1" || snap.Source != "cache" {
		t.Fatalf("ready snapshot = %+v, want resolved fields", snap)
	}

	session.MarkUpdated()
	runtime.Transition(statuspkg.PhaseUpdated, "AniList updated for \"Cowboy Bebop\".", nil)
	snap = runtime.snapshot()
	if snap.Phase != statuspkg.PhaseUpdated {
		t.Fatalf("Phase = %q, want %q", snap.Phase, statuspkg.PhaseUpdated)
	}
}

func TestWatcherRuntimeSnapshotResolvingAndErrorState(t *testing.T) {
	session := &state.Session{}
	runtime := newWatcherRuntime(session, 85.0)

	session.Reset("Panty and Stocking 03.mkv", "Panty and Stocking with Garterbelt", "03")
	runtime.Transition(statuspkg.PhaseResolving, "Resolving AniList entry for \"Panty and Stocking with Garterbelt\".", nil)
	snap := runtime.snapshot()
	if snap.Phase != statuspkg.PhaseResolving || snap.AnimeTitle != "Panty and Stocking with Garterbelt" || snap.Episode != "03" {
		t.Fatalf("resolving snapshot = %+v, want parsed media fields", snap)
	}

	resolveErr := errors.New("no eligible AniList entry found")
	runtime.Transition(statuspkg.PhaseError, "Could not resolve AniList entry.", resolveErr)
	snap = runtime.snapshot()
	if snap.Phase != statuspkg.PhaseError || snap.LastError != resolveErr.Error() {
		t.Fatalf("error snapshot = %+v, want error phase", snap)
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

	ready := &statuspkg.Snapshot{
		Phase:            statuspkg.PhaseReady,
		Message:          "Ready to update AniList.",
		CurrentFile:      "Cowboy Bebop - 01.mkv",
		AnimeTitle:       "Cowboy Bebop",
		Episode:          "01",
		PlaybackPercent:  42.5,
		PercentThreshold: 85.0,
		AniListID:        "1",
		Source:           "cache",
	}
	readyOut := renderSnapshotStatus(ready)
	if !strings.Contains(readyOut, "[balls] status: ready") || !strings.Contains(readyOut, "AniList  : ID 1 via cache") {
		t.Fatalf("ready status output missing expected fields:\n%s", readyOut)
	}
	if strings.Contains(readyOut, "Updated") || strings.Contains(readyOut, "stale") || strings.Contains(readyOut, "Sync") {
		t.Fatalf("status output contains removed file/sync fields:\n%s", readyOut)
	}

	waiting := &statuspkg.Snapshot{
		Phase:            statuspkg.PhaseWaitingForMPV,
		Message:          "Waiting for mpv IPC socket.",
		PercentThreshold: 85.0,
		LastError:        "mpv missing",
	}
	waitingOut := renderSnapshotStatus(waiting)
	if !strings.Contains(waitingOut, "[balls] status: waiting_for_mpv") || !strings.Contains(waitingOut, "Error    : mpv missing") {
		t.Fatalf("waiting status output missing expected fields:\n%s", waitingOut)
	}
}
