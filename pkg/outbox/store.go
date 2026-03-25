package outbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"balls/pkg/config"
)

// ItemState is the persisted state of an outbox item.
type ItemState string

const (
	StatePending ItemState = "pending"
	StateFailed  ItemState = "failed"
)

// Item is one queued AniList update attempt.
type Item struct {
	ID            string    `json:"id"`
	CreatedAt     time.Time `json:"created_at"`
	SourceFile    string    `json:"source_file"`
	AnimeTitle    string    `json:"anime_title"`
	AnimeSeason   string    `json:"anime_season"`
	Episode       string    `json:"episode"`
	SearchQuery   string    `json:"search_query"`
	AniListID     string    `json:"anilist_id,omitempty"`
	ResolvedTitle string    `json:"resolved_title,omitempty"`
	State         ItemState `json:"state"`
	AttemptCount  int       `json:"attempt_count"`
	LastAttemptAt time.Time `json:"last_attempt_at,omitempty"`
	NextAttemptAt time.Time `json:"next_attempt_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
}

type fileState struct {
	LastSyncAttempt time.Time `json:"last_sync_attempt,omitempty"`
	NextSyncAt      time.Time `json:"next_sync_at,omitempty"`
	LastSyncError   string    `json:"last_sync_error,omitempty"`
	Items           []Item    `json:"items"`
}

// Snapshot is the live summary copied into status.json.
type Snapshot struct {
	PendingUpdates  int
	FailedUpdates   int
	LastSyncAttempt time.Time
	NextSyncAt      time.Time
	LastSyncError   string
}

// Store is the in-memory representation of outbox.json.
type Store struct {
	mu    sync.RWMutex
	path  string
	state fileState
}

// Path returns the platform-appropriate location of outbox.json.
func Path() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "outbox.json"), nil
}

// Load reads or creates the default outbox store.
func Load() (*Store, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	return LoadAt(path)
}

// LoadAt reads or creates an outbox store rooted at a specific path.
func LoadAt(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create outbox dir: %w", err)
	}

	s := &Store{
		path: path,
		state: fileState{
			Items: make([]Item, 0),
		},
	}

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &s.state); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if s.state.Items == nil {
		s.state.Items = make([]Item, 0)
	}
	return s, nil
}

// Path returns the filesystem path used by this store.
func (s *Store) Path() string {
	return s.path
}

// Snapshot returns the current queue summary.
func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var snap Snapshot
	snap.LastSyncAttempt = s.state.LastSyncAttempt
	snap.NextSyncAt = s.state.NextSyncAt
	snap.LastSyncError = s.state.LastSyncError
	for _, item := range s.state.Items {
		switch item.State {
		case StateFailed:
			snap.FailedUpdates++
		default:
			snap.PendingUpdates++
		}
	}
	return snap
}

// Items returns a defensive copy of all items in insertion order.
func (s *Store) Items() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Item, len(s.state.Items))
	copy(out, s.state.Items)
	return out
}

// PendingItems returns all pending items in insertion order.
func (s *Store) PendingItems() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Item, 0, len(s.state.Items))
	for _, item := range s.state.Items {
		if item.State == StateFailed {
			continue
		}
		out = append(out, item)
	}
	return out
}

// HasPending reports whether there are pending items left to deliver.
func (s *Store) HasPending() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, item := range s.state.Items {
		if item.State != StateFailed {
			return true
		}
	}
	return false
}

// Add appends a new item to the queue.
func (s *Store) Add(item Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if item.State == "" {
		item.State = StatePending
	}
	s.state.Items = append(s.state.Items, item)
	return s.flushLocked()
}

// Upsert replaces an item with the same ID or appends it if it does not exist.
func (s *Store) Upsert(item Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if item.State == "" {
		item.State = StatePending
	}
	for i := range s.state.Items {
		if s.state.Items[i].ID == item.ID {
			s.state.Items[i] = item
			return s.flushLocked()
		}
	}
	s.state.Items = append(s.state.Items, item)
	return s.flushLocked()
}

// Remove deletes an item from the queue by ID.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.state.Items {
		if s.state.Items[i].ID != id {
			continue
		}
		s.state.Items = append(s.state.Items[:i], s.state.Items[i+1:]...)
		return s.flushLocked()
	}
	return nil
}

// SetSyncMeta updates the persisted sync metadata for status rendering.
func (s *Store) SetSyncMeta(lastAttempt, nextSyncAt time.Time, lastErr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.state.LastSyncAttempt = lastAttempt
	s.state.NextSyncAt = nextSyncAt
	s.state.LastSyncError = lastErr
	return s.flushLocked()
}

func (s *Store) flushLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create outbox dir: %w", err)
	}

	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal outbox: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(s.path), "outbox-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp outbox file: %w", err)
	}

	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp outbox file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp outbox file: %w", err)
	}
	if err := replaceFile(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace %s: %w", s.path, err)
	}
	return nil
}
