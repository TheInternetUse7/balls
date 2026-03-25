// Package state manages the watcher's runtime state for the currently playing
// file so that the configured playback trigger fires exactly once per episode
// per session.
package state

import "sync"

// Session holds all mutable state for the currently playing episode.
type Session struct {
	mu          sync.Mutex
	CurrentFile string
	AnimeTitle  string
	AniListID   string
	Episode     string
	// IsUpdated is true once the AniList update has been sent for this file,
	// preventing duplicate updates if the user seeks back past the threshold.
	IsUpdated bool
	// SearchFailed is true when chibi couldn't resolve this file, so we don't
	// spam the subprocess on every percent-pos tick.
	SearchFailed bool
}

// Reset clears the session for a new file. Must be called whenever the
// filename property changes.
func (s *Session) Reset(filename, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CurrentFile = filename
	s.AnimeTitle = title
	s.AniListID = ""
	s.Episode = ""
	s.IsUpdated = false
	s.SearchFailed = false
}

// SetResolved stores the AniList ID and episode number after a successful
// chibi search.
func (s *Session) SetResolved(anilistID, episode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.AniListID = anilistID
	s.Episode = episode
}

// MarkSearchFailed records that the search for this file already failed so
// that we skip future attempts.
func (s *Session) MarkSearchFailed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.SearchFailed = true
}

// MarkUpdated records that the AniList entry has been successfully updated for
// this session.
func (s *Session) MarkUpdated() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.IsUpdated = true
}

// Snapshot returns an immutable copy of the current state (safe for reads
// without holding the lock long).
func (s *Session) Snapshot() Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Session{
		CurrentFile:  s.CurrentFile,
		AnimeTitle:   s.AnimeTitle,
		AniListID:    s.AniListID,
		Episode:      s.Episode,
		IsUpdated:    s.IsUpdated,
		SearchFailed: s.SearchFailed,
	}
}
