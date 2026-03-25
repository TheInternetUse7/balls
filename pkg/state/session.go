// Package state manages the watcher's runtime state for the currently playing
// file so that the configured playback trigger fires exactly once per episode
// per session.
package state

import "sync"

// Session holds all mutable state for the currently playing episode.
type Session struct {
	mu              sync.Mutex
	CurrentFile     string
	AnimeTitle      string
	AniListID       string
	Episode         string
	PlaybackPercent float64
	Source          string
	// IsUpdated is true once the AniList update has been sent for this file,
	// preventing duplicate updates if the user seeks back past the threshold.
	IsUpdated bool
	// SearchFailed is true when chibi couldn't resolve this file, so we don't
	// spam the subprocess on every percent-pos tick.
	SearchFailed bool
}

// Reset clears the session for a new file. Must be called whenever the
// filename property changes.
func (s *Session) Reset(filename, title, episode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CurrentFile = filename
	s.AnimeTitle = title
	s.AniListID = ""
	s.Episode = episode
	s.PlaybackPercent = 0
	s.Source = ""
	s.IsUpdated = false
	s.SearchFailed = false
}

// SetResolved stores the AniList ID and episode number after a successful
// chibi lookup if the file is still current.
func (s *Session) SetResolved(filename, anilistID, episode, source string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.CurrentFile != filename {
		return false
	}
	s.AniListID = anilistID
	s.Episode = episode
	s.Source = source
	return true
}

// MarkSearchFailed records that the search for this file already failed so
// that we skip future attempts, but only if the file is still current.
func (s *Session) MarkSearchFailed(filename string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.CurrentFile != filename {
		return false
	}
	s.SearchFailed = true
	return true
}

// SetPlaybackPercent records the current playback progress for the active file.
func (s *Session) SetPlaybackPercent(percent float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.PlaybackPercent = percent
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
		CurrentFile:     s.CurrentFile,
		AnimeTitle:      s.AnimeTitle,
		AniListID:       s.AniListID,
		Episode:         s.Episode,
		PlaybackPercent: s.PlaybackPercent,
		Source:          s.Source,
		IsUpdated:       s.IsUpdated,
		SearchFailed:    s.SearchFailed,
	}
}
