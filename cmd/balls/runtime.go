package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"balls/pkg/outbox"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
)

const (
	mpvRetryInterval       = 5 * time.Second
	waitingSummaryInterval = 30 * time.Second
)

type watcherRuntime struct {
	mu               sync.Mutex
	store            *statuspkg.Store
	outboxStore      *outbox.Store
	session          *state.Session
	phase            statuspkg.Phase
	message          string
	lastError        string
	percentThreshold float64
	now              func() time.Time
	stopCh           chan struct{}
	stopOnce         sync.Once
}

func newWatcherRuntime(session *state.Session, outboxStore *outbox.Store, percentThreshold float64) (*watcherRuntime, error) {
	store, err := statuspkg.NewStore()
	if err != nil {
		return nil, err
	}
	return newWatcherRuntimeWithStore(session, store, outboxStore, percentThreshold, time.Now), nil
}

func newWatcherRuntimeWithStore(session *state.Session, store *statuspkg.Store, outboxStore *outbox.Store, percentThreshold float64, now func() time.Time) *watcherRuntime {
	if now == nil {
		now = time.Now
	}
	return &watcherRuntime{
		store:            store,
		outboxStore:      outboxStore,
		session:          session,
		phase:            statuspkg.PhaseStarting,
		message:          "Starting watcher.",
		percentThreshold: percentThreshold,
		now:              now,
		stopCh:           make(chan struct{}),
	}
}

func (w *watcherRuntime) Start() error {
	if err := w.persist(); err != nil {
		return err
	}

	go func() {
		ticker := time.NewTicker(statuspkg.HeartbeatInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				if err := w.persist(); err != nil {
					fmt.Printf("[balls/status] Heartbeat write error: %v\n", err)
				}
			case <-w.stopCh:
				return
			}
		}
	}()

	return nil
}

func (w *watcherRuntime) Close() {
	w.stopOnce.Do(func() {
		close(w.stopCh)
	})
}

func (w *watcherRuntime) Transition(phase statuspkg.Phase, message string, err error) error {
	w.mu.Lock()
	w.phase = phase
	w.message = message
	if err != nil {
		w.lastError = err.Error()
	} else {
		w.lastError = ""
	}
	w.mu.Unlock()
	return w.persist()
}

func (w *watcherRuntime) SetLastError(err error) {
	if err == nil {
		return
	}

	w.mu.Lock()
	w.lastError = err.Error()
	w.mu.Unlock()
}

func (w *watcherRuntime) PersistNow() error {
	return w.persist()
}

func (w *watcherRuntime) persist() error {
	return w.store.Write(w.snapshot())
}

func (w *watcherRuntime) snapshot() statuspkg.Snapshot {
	sessionSnap := w.session.Snapshot()
	outboxSnap := outbox.Snapshot{}
	if w.outboxStore != nil {
		outboxSnap = w.outboxStore.Snapshot()
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	return statuspkg.Snapshot{
		PID:              os.Getpid(),
		Phase:            w.phase,
		Message:          w.message,
		UpdatedAt:        w.now(),
		CurrentFile:      sessionSnap.CurrentFile,
		AnimeTitle:       sessionSnap.AnimeTitle,
		Episode:          sessionSnap.Episode,
		PlaybackPercent:  sessionSnap.PlaybackPercent,
		PercentThreshold: w.percentThreshold,
		AniListID:        sessionSnap.AniListID,
		Source:           sessionSnap.Source,
		LastError:        w.lastError,
		PendingUpdates:   outboxSnap.PendingUpdates,
		FailedUpdates:    outboxSnap.FailedUpdates,
		LastSyncAttempt:  outboxSnap.LastSyncAttempt,
		NextSyncAt:       outboxSnap.NextSyncAt,
		LastSyncError:    outboxSnap.LastSyncError,
	}
}

type waitingLogger struct {
	started     time.Time
	nextSummary time.Time
}

func (w *waitingLogger) Enter(now time.Time) {
	if !w.started.IsZero() {
		return
	}
	w.started = now
	w.nextSummary = now.Add(waitingSummaryInterval)
}

func (w *waitingLogger) ShouldLogSummary(now time.Time) bool {
	if w.started.IsZero() || now.Before(w.nextSummary) {
		return false
	}

	for !now.Before(w.nextSummary) {
		w.nextSummary = w.nextSummary.Add(waitingSummaryInterval)
	}
	return true
}

func (w *waitingLogger) Elapsed(now time.Time) time.Duration {
	if w.started.IsZero() {
		return 0
	}
	return now.Sub(w.started).Round(time.Second)
}

func (w *waitingLogger) Reset() {
	w.started = time.Time{}
	w.nextSummary = time.Time{}
}

func renderMissingStatus() string {
	return "[balls] status: BALLS is not currently running.\n" +
		"        No status snapshot was found.\n"
}

func renderSnapshotStatus(snap *statuspkg.Snapshot, now time.Time) string {
	var b strings.Builder
	age := now.Sub(snap.UpdatedAt).Round(time.Second)
	if age < 0 {
		age = 0
	}

	if statuspkg.IsStale(*snap, now) {
		fmt.Fprintf(&b, "[balls] status: stale (%s old)\n", humanAge(age))
		fmt.Fprintf(&b, "        Last Phase: %s\n", snap.Phase)
	} else {
		fmt.Fprintf(&b, "[balls] status: %s\n", snap.Phase)
	}

	fmt.Fprintf(&b, "        Updated  : %s\n", humanAgeAgo(age))
	if snap.Message != "" {
		fmt.Fprintf(&b, "        Message  : %s\n", snap.Message)
	}
	if snap.CurrentFile != "" {
		fmt.Fprintf(&b, "        File     : %s\n", snap.CurrentFile)
	}
	if snap.AnimeTitle != "" {
		fmt.Fprintf(&b, "        Anime    : %s\n", snap.AnimeTitle)
	}
	if snap.Episode != "" {
		fmt.Fprintf(&b, "        Episode  : %s\n", snap.Episode)
	}
	if snap.CurrentFile != "" || snap.PlaybackPercent > 0 {
		fmt.Fprintf(&b, "        Playback : %.1f%%\n", snap.PlaybackPercent)
	}
	fmt.Fprintf(&b, "        Threshold: %.1f%%\n", snap.PercentThreshold)
	if snap.AniListID != "" {
		if snap.Source != "" {
			fmt.Fprintf(&b, "        AniList  : ID %s via %s\n", snap.AniListID, snap.Source)
		} else {
			fmt.Fprintf(&b, "        AniList  : ID %s\n", snap.AniListID)
		}
	}
	if snap.LastError != "" {
		fmt.Fprintf(&b, "        Error    : %s\n", snap.LastError)
	}
	if snap.PendingUpdates > 0 || snap.FailedUpdates > 0 {
		fmt.Fprintf(&b, "        Sync     : %d pending, %d failed\n", snap.PendingUpdates, snap.FailedUpdates)
	}
	if !snap.LastSyncAttempt.IsZero() {
		syncAge := now.Sub(snap.LastSyncAttempt).Round(time.Second)
		if syncAge < 0 {
			syncAge = 0
		}
		fmt.Fprintf(&b, "        Last Sync: %s\n", humanAgeAgo(syncAge))
	}
	if !snap.NextSyncAt.IsZero() {
		until := snap.NextSyncAt.Sub(now).Round(time.Second)
		if until < 0 {
			until = 0
		}
		fmt.Fprintf(&b, "        Next Sync: %s\n", humanAge(until))
	}
	if snap.LastSyncError != "" {
		fmt.Fprintf(&b, "        Sync Err : %s\n", snap.LastSyncError)
	}
	return b.String()
}

func humanAge(d time.Duration) string {
	if d <= 0 {
		return "just now"
	}
	return d.String()
}

func humanAgeAgo(d time.Duration) string {
	if d <= 0 {
		return "just now"
	}
	return humanAge(d) + " ago"
}
