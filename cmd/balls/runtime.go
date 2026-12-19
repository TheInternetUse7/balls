package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"balls/pkg/state"
	statuspkg "balls/pkg/status"
)

const (
	mpvRetryInterval       = 5 * time.Second
	waitingSummaryInterval = 30 * time.Second
)

type watcherRuntime struct {
	mu               sync.Mutex
	session          *state.Session
	phase            statuspkg.Phase
	message          string
	lastError        string
	percentThreshold float64
	server           *statuspkg.Server
}

func newWatcherRuntime(session *state.Session, percentThreshold float64) *watcherRuntime {
	return &watcherRuntime{
		session:          session,
		phase:            statuspkg.PhaseStarting,
		message:          "Starting watcher.",
		percentThreshold: percentThreshold,
	}
}

// Start begins serving the in-memory watcher snapshot over local IPC.
func (w *watcherRuntime) Start() error {
	server, err := statuspkg.Serve(w.snapshot)
	if err != nil {
		return err
	}
	w.server = server
	return nil
}

// Close stops the local IPC status server.
func (w *watcherRuntime) Close() {
	if w.server != nil {
		w.server.Close()
	}
}

func (w *watcherRuntime) Transition(phase statuspkg.Phase, message string, err error) {
	w.mu.Lock()
	w.phase = phase
	w.message = message
	if err != nil {
		w.lastError = err.Error()
	} else {
		w.lastError = ""
	}
	w.mu.Unlock()
}

func (w *watcherRuntime) SetLastError(err error) {
	if err == nil {
		return
	}

	w.mu.Lock()
	w.lastError = err.Error()
	w.mu.Unlock()
}

func (w *watcherRuntime) snapshot() statuspkg.Snapshot {
	sessionSnap := w.session.Snapshot()

	w.mu.Lock()
	defer w.mu.Unlock()

	return statuspkg.Snapshot{
		PID:              os.Getpid(),
		Phase:            w.phase,
		Message:          w.message,
		CurrentFile:      sessionSnap.CurrentFile,
		AnimeTitle:       sessionSnap.AnimeTitle,
		Episode:          sessionSnap.Episode,
		PlaybackPercent:  sessionSnap.PlaybackPercent,
		PercentThreshold: w.percentThreshold,
		AniListID:        sessionSnap.AniListID,
		Source:           sessionSnap.Source,
		LastError:        w.lastError,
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
		"        No live watcher status endpoint responded.\n"
}

func renderSnapshotStatus(snap *statuspkg.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[balls] status: %s\n", snap.Phase)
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
	return b.String()
}
