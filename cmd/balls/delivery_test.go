package main

import (
	"errors"
	"strings"
	"testing"

	"balls/pkg/ipc"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
	"balls/pkg/tracker"
)

type fakeProgressUpdater struct {
	result tracker.UpdateResult
	err    error
	calls  []string
}

func (f *fakeProgressUpdater) UpdateProgress(anilistID, episode string) (tracker.UpdateResult, error) {
	f.calls = append(f.calls, anilistID+":"+episode)
	return f.result, f.err
}

func newDeliveryTestRuntime() *watcherRuntime {
	session := &state.Session{}
	return newWatcherRuntime(session, 85.0)
}

func resolvedSession(t *testing.T) *state.Session {
	t.Helper()
	session := &state.Session{}
	session.Reset("Cowboy Bebop - 01.mkv", "Cowboy Bebop", "01")
	if ok := session.SetResolved("Cowboy Bebop - 01.mkv", "1", "01", "cache"); !ok {
		t.Fatal("SetResolved() = false, want true")
	}
	return session
}

func ipcEventPercent(percent float64) ipc.MPVEvent {
	return ipc.MPVEvent{Data: percent}
}

func TestHandlePercentPosPushesAndMarksUpdatedOnce(t *testing.T) {
	runtime := newDeliveryTestRuntime()
	session := resolvedSession(t)
	updater := &fakeProgressUpdater{result: tracker.UpdateResult{Staged: true, Pushed: true, PushedCount: 1}}

	handlePercentPos(ipcEventPercent(90), session, 85.0, runtime, updater)
	handlePercentPos(ipcEventPercent(95), session, 85.0, runtime, updater)

	if len(updater.calls) != 1 || updater.calls[0] != "1:01" {
		t.Fatalf("UpdateProgress calls = %v, want one 1:01 call", updater.calls)
	}
	if session.Snapshot().DeliveryState != state.DeliveryStateUpdated {
		t.Fatalf("DeliveryState = %q, want updated", session.Snapshot().DeliveryState)
	}
	snap := runtime.snapshot()
	if snap.Phase != statuspkg.PhaseUpdated {
		t.Fatalf("Phase = %q, want updated", snap.Phase)
	}
}

func TestHandlePercentPosStagesWhenChibiHasPendingChanges(t *testing.T) {
	runtime := newDeliveryTestRuntime()
	session := resolvedSession(t)
	updater := &fakeProgressUpdater{result: tracker.UpdateResult{Staged: true, SkippedPush: true, PendingBefore: 1}}

	handlePercentPos(ipcEventPercent(90), session, 85.0, runtime, updater)
	handlePercentPos(ipcEventPercent(95), session, 85.0, runtime, updater)

	if len(updater.calls) != 1 {
		t.Fatalf("UpdateProgress calls = %v, want one call", updater.calls)
	}
	if session.Snapshot().DeliveryState != state.DeliveryStateStaged {
		t.Fatalf("DeliveryState = %q, want staged", session.Snapshot().DeliveryState)
	}
	snap := runtime.snapshot()
	if snap.Phase != statuspkg.PhaseStaged || !strings.Contains(snap.Message, "chibi push") {
		t.Fatalf("snapshot = %+v, want staged phase with push guidance", snap)
	}
}

func TestHandlePercentPosStagesWhenPushFails(t *testing.T) {
	runtime := newDeliveryTestRuntime()
	session := resolvedSession(t)
	updater := &fakeProgressUpdater{result: tracker.UpdateResult{Staged: true, PushErr: errors.New("chibi push failed: offline")}}

	handlePercentPos(ipcEventPercent(90), session, 85.0, runtime, updater)

	snap := runtime.snapshot()
	if snap.Phase != statuspkg.PhaseStaged || !strings.Contains(snap.LastError, "offline") {
		t.Fatalf("snapshot = %+v, want staged phase with push error", snap)
	}
	if session.Snapshot().DeliveryState != state.DeliveryStateStaged {
		t.Fatalf("DeliveryState = %q, want staged", session.Snapshot().DeliveryState)
	}
}

func TestHandlePercentPosMarksErrorWhenStagingFails(t *testing.T) {
	runtime := newDeliveryTestRuntime()
	session := resolvedSession(t)
	updater := &fakeProgressUpdater{err: errors.New("chibi update failed")}

	handlePercentPos(ipcEventPercent(90), session, 85.0, runtime, updater)
	handlePercentPos(ipcEventPercent(95), session, 85.0, runtime, updater)

	if len(updater.calls) != 1 {
		t.Fatalf("UpdateProgress calls = %v, want one call", updater.calls)
	}
	if session.Snapshot().DeliveryState != state.DeliveryStateTerminalError {
		t.Fatalf("DeliveryState = %q, want terminal_error", session.Snapshot().DeliveryState)
	}
	snap := runtime.snapshot()
	if snap.Phase != statuspkg.PhaseError || !strings.Contains(snap.LastError, "chibi update failed") {
		t.Fatalf("snapshot = %+v, want error phase", snap)
	}
}
