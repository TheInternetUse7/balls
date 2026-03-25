// Package status persists the watcher's runtime snapshot to disk so other BALLS
// commands can inspect the live state.
package status

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"balls/pkg/config"
)

const (
	HeartbeatInterval = 5 * time.Second
	StaleAfter        = 15 * time.Second
)

// Phase is the current watcher lifecycle state.
type Phase string

const (
	PhaseStarting      Phase = "starting"
	PhaseWaitingForMPV Phase = "waiting_for_mpv"
	PhaseWatching      Phase = "watching"
	PhaseResolving     Phase = "resolving"
	PhaseReady         Phase = "ready"
	PhaseUpdated       Phase = "updated"
	PhaseError         Phase = "error"
)

// Snapshot is the persisted watcher status.
type Snapshot struct {
	PID              int       `json:"pid"`
	Phase            Phase     `json:"phase"`
	Message          string    `json:"message"`
	UpdatedAt        time.Time `json:"updated_at"`
	CurrentFile      string    `json:"current_file"`
	AnimeTitle       string    `json:"anime_title"`
	Episode          string    `json:"episode"`
	PlaybackPercent  float64   `json:"playback_percent"`
	PercentThreshold float64   `json:"percent_threshold"`
	AniListID        string    `json:"anilist_id"`
	Source           string    `json:"source"`
	LastError        string    `json:"last_error"`
	PendingUpdates   int       `json:"pending_updates"`
	FailedUpdates    int       `json:"failed_updates"`
	LastSyncAttempt  time.Time `json:"last_sync_attempt,omitempty"`
	NextSyncAt       time.Time `json:"next_sync_at,omitempty"`
	LastSyncError    string    `json:"last_sync_error,omitempty"`
}

// Store reads and writes status.json.
type Store struct {
	path string
}

// Path returns the filesystem path for status.json.
func Path() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "status.json"), nil
}

// NewStore returns the default status store.
func NewStore() (*Store, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create status dir: %w", err)
	}
	return &Store{path: path}, nil
}

// NewStoreAt returns a status store rooted at a specific path. Intended for tests.
func NewStoreAt(path string) *Store {
	return &Store{path: path}
}

// Path returns the filesystem path used by this store.
func (s *Store) Path() string {
	return s.path
}

// Read loads the current watcher snapshot from disk.
func (s *Store) Read() (*Snapshot, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}

	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.path, err)
	}
	return &snap, nil
}

// Write atomically persists the current watcher snapshot to disk.
func (s *Store) Write(snap Snapshot) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create status dir: %w", err)
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal snapshot: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(s.path), "status-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp status file: %w", err)
	}

	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp status file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp status file: %w", err)
	}
	if err := replaceFile(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace %s: %w", s.path, err)
	}
	return nil
}

// IsStale reports whether the snapshot is older than the staleness threshold.
func IsStale(snap Snapshot, now time.Time) bool {
	return now.Sub(snap.UpdatedAt) > StaleAfter
}
