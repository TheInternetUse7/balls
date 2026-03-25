// Package state manages the watcher's runtime state for the currently playing
// file so that the configured playback trigger fires exactly once per episode
// per session.
package state

import (
	"sync"

	"balls/pkg/parser"
)

// DeliveryState is the current delivery state for the active file.
type DeliveryState string

const (
	DeliveryStateReady          DeliveryState = "ready"
	DeliveryStatePendingNetwork DeliveryState = "pending_network"
	DeliveryStateQueued         DeliveryState = "queued"
	DeliveryStateUpdated        DeliveryState = "updated"
	DeliveryStateTerminalError  DeliveryState = "terminal_error"
)

// Session holds all mutable state for the currently playing episode.
type Session struct {
	mu              sync.Mutex
	CurrentFile     string
	AnimeTitle      string
	AnimeSeason     string
	SearchQuery     string
	AniListID       string
	Episode         string
	PlaybackPercent float64
	Source          string
	DeliveryState   DeliveryState
}

// SessionSnapshot is an immutable, lock-free copy of the current session state.
type SessionSnapshot struct {
	CurrentFile     string
	AnimeTitle      string
	AnimeSeason     string
	SearchQuery     string
	AniListID       string
	Episode         string
	PlaybackPercent float64
	Source          string
	DeliveryState   DeliveryState
}

// Reset clears the session for a new file. Must be called whenever the
// filename property changes.
func (s *Session) Reset(filename, title, episode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CurrentFile = filename
	s.AnimeTitle = title
	s.AnimeSeason = ""
	s.SearchQuery = title
	s.AniListID = ""
	s.Episode = episode
	s.PlaybackPercent = 0
	s.Source = ""
	s.DeliveryState = ""
}

// ResetWithMeta clears the session for a new file while retaining the parsed
// metadata needed to defer resolution and delivery when offline.
func (s *Session) ResetWithMeta(filename string, meta *parser.EpisodeMeta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CurrentFile = filename
	s.AnimeTitle = meta.AnimeTitle
	s.AnimeSeason = meta.AnimeSeason
	s.SearchQuery = meta.SearchQuery
	s.AniListID = ""
	s.Episode = meta.EpisodeNumber
	s.PlaybackPercent = 0
	s.Source = ""
	s.DeliveryState = ""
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
	s.DeliveryState = DeliveryStateReady
	return true
}

// MarkPendingNetwork records that delivery must wait for a later retry.
func (s *Session) MarkPendingNetwork(filename string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.CurrentFile != filename {
		return false
	}
	s.DeliveryState = DeliveryStatePendingNetwork
	return true
}

// MarkQueued records that the current file has already been queued.
func (s *Session) MarkQueued(filename string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.CurrentFile != filename {
		return false
	}
	s.DeliveryState = DeliveryStateQueued
	return true
}

// MarkTerminalError records that the current file hit a non-retryable error.
func (s *Session) MarkTerminalError(filename string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.CurrentFile != filename {
		return false
	}
	s.DeliveryState = DeliveryStateTerminalError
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
	s.DeliveryState = DeliveryStateUpdated
}

// Snapshot returns an immutable copy of the current state (safe for reads
// without holding the lock long).
func (s *Session) Snapshot() SessionSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionSnapshot{
		CurrentFile:     s.CurrentFile,
		AnimeTitle:      s.AnimeTitle,
		AnimeSeason:     s.AnimeSeason,
		SearchQuery:     s.SearchQuery,
		AniListID:       s.AniListID,
		Episode:         s.Episode,
		PlaybackPercent: s.PlaybackPercent,
		Source:          s.Source,
		DeliveryState:   s.DeliveryState,
	}
}
