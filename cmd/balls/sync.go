package main

import (
	"fmt"
	"strconv"
	"time"

	"balls/pkg/db"
	"balls/pkg/outbox"
	"balls/pkg/parser"
	"balls/pkg/resolver"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
	"balls/pkg/tracker"

	"github.com/google/uuid"
)

const aniListProbeTimeout = 3 * time.Second

var retrySchedule = []time.Duration{
	30 * time.Second,
	time.Minute,
	2 * time.Minute,
	5 * time.Minute,
}

type syncServices struct {
	list   func() ([]tracker.ListEntry, error)
	update func(string, string) error
	probe  func(time.Duration) error
	now    func() time.Time
}

type syncManager struct {
	store     *outbox.Store
	relDB     *db.DB
	runtime   *watcherRuntime
	services  syncServices
	triggerCh chan struct{}
	stopCh    chan struct{}
}

type deliveryOutcome int

const (
	deliveryOutcomeCompleted deliveryOutcome = iota
	deliveryOutcomeRetryNetwork
	deliveryOutcomeFailed
)

func newSyncManager(store *outbox.Store, relDB *db.DB, runtime *watcherRuntime) *syncManager {
	return newSyncManagerWithServices(store, relDB, runtime, syncServices{
		list:   tracker.List,
		update: tracker.Update,
		probe:  tracker.ProbeAniList,
		now:    time.Now,
	})
}

func newSyncManagerWithServices(store *outbox.Store, relDB *db.DB, runtime *watcherRuntime, services syncServices) *syncManager {
	if services.list == nil {
		services.list = tracker.List
	}
	if services.update == nil {
		services.update = tracker.Update
	}
	if services.probe == nil {
		services.probe = tracker.ProbeAniList
	}
	if services.now == nil {
		services.now = time.Now
	}
	return &syncManager{
		store:     store,
		relDB:     relDB,
		runtime:   runtime,
		services:  services,
		triggerCh: make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
	}
}

func (m *syncManager) Start() {
	go m.loop()
	m.Trigger()
}

func (m *syncManager) Close() {
	select {
	case <-m.stopCh:
		return
	default:
		close(m.stopCh)
	}
}

func (m *syncManager) Trigger() {
	select {
	case m.triggerCh <- struct{}{}:
	default:
	}
}

func (m *syncManager) HandleThreshold(snap state.SessionSnapshot) (bool, error) {
	item := newOutboxItem(snap, m.services.now())

	if m.store.HasPending() {
		if err := m.store.Add(item); err != nil {
			return false, err
		}
		m.Trigger()
		m.persistRuntime()
		return true, nil
	}

	outcome, err := m.processImmediate(&item)
	switch outcome {
	case deliveryOutcomeCompleted:
		_ = m.store.SetSyncMeta(item.LastAttemptAt, time.Time{}, "")
		m.persistRuntime()
		return false, nil
	case deliveryOutcomeRetryNetwork:
		if err := m.store.Add(item); err != nil {
			return false, err
		}
		m.Trigger()
		m.persistRuntime()
		return true, nil
	default:
		_ = m.store.SetSyncMeta(item.LastAttemptAt, time.Time{}, err.Error())
		m.persistRuntime()
		return false, err
	}
}

func (m *syncManager) loop() {
	for {
		now := m.services.now()
		pending := m.store.PendingItems()
		if len(pending) > 0 {
			next := pending[0].NextAttemptAt
			if next.IsZero() || !now.Before(next) {
				m.drainPending()
				continue
			}

			timer := time.NewTimer(next.Sub(now))
			select {
			case <-m.stopCh:
				timer.Stop()
				return
			case <-m.triggerCh:
				if !timer.Stop() {
					<-timer.C
				}
				continue
			case <-timer.C:
				continue
			}
		}

		select {
		case <-m.stopCh:
			return
		case <-m.triggerCh:
		}
	}
}

func (m *syncManager) drainPending() {
	now := m.services.now()
	items := m.store.PendingItems()
	if len(items) == 0 {
		_ = m.store.SetSyncMeta(now, time.Time{}, "")
		m.persistRuntime()
		return
	}

	var (
		entries  []tracker.ListEntry
		progress map[string]tracker.ListEntry
		listErr  error
	)

	entries, listErr = m.services.list()
	if listErr == nil {
		progress = progressMap(entries)
	}

	lastAttempt := now
	lastSyncErr := ""

	for _, item := range items {
		now = m.services.now()
		if !item.NextAttemptAt.IsZero() && now.Before(item.NextAttemptAt) {
			_ = m.store.SetSyncMeta(lastAttempt, item.NextAttemptAt, lastSyncErr)
			m.persistRuntime()
			return
		}

		item.AttemptCount++
		item.LastAttemptAt = now

		outcome, err := m.processQueued(&item, entries, progress, listErr)
		switch outcome {
		case deliveryOutcomeCompleted:
			_ = m.store.Remove(item.ID)
			if err == nil {
				lastSyncErr = ""
			}
		case deliveryOutcomeRetryNetwork:
			lastSyncErr = err.Error()
			item.State = outbox.StatePending
			item.LastError = err.Error()
			item.NextAttemptAt = now.Add(backoffForAttempt(item.AttemptCount))
			_ = m.store.Upsert(item)
			_ = m.store.SetSyncMeta(lastAttempt, item.NextAttemptAt, item.LastError)
			m.persistRuntime()
			return
		case deliveryOutcomeFailed:
			lastSyncErr = err.Error()
			item.State = outbox.StateFailed
			item.LastError = err.Error()
			item.NextAttemptAt = time.Time{}
			_ = m.store.Upsert(item)
		}
	}

	nextSync := time.Time{}
	for _, item := range m.store.PendingItems() {
		nextSync = item.NextAttemptAt
		break
	}
	_ = m.store.SetSyncMeta(lastAttempt, nextSync, lastSyncErr)
	m.persistRuntime()
}

func (m *syncManager) processImmediate(item *outbox.Item) (deliveryOutcome, error) {
	now := m.services.now()
	item.AttemptCount = 1
	item.LastAttemptAt = now

	entries, err := m.services.list()
	if err != nil {
		if probeErr := m.services.probe(aniListProbeTimeout); probeErr != nil {
			item.State = outbox.StatePending
			item.LastError = probeErr.Error()
			item.NextAttemptAt = now.Add(backoffForAttempt(item.AttemptCount))
			_ = m.store.SetSyncMeta(now, item.NextAttemptAt, item.LastError)
			return deliveryOutcomeRetryNetwork, probeErr
		}
		return m.processQueued(item, nil, nil, err)
	}

	progress := progressMap(entries)
	return m.processQueued(item, entries, progress, nil)
}

func (m *syncManager) processQueued(item *outbox.Item, entries []tracker.ListEntry, progress map[string]tracker.ListEntry, listErr error) (deliveryOutcome, error) {
	if item.AniListID == "" {
		if listErr != nil {
			return deliveryOutcomeFailed, listErr
		}
		res, err := resolver.ResolveWithEntries(itemMeta(item), m.relDB, entries)
		if err != nil {
			return deliveryOutcomeFailed, err
		}
		item.AniListID = res.AniListID
		item.ResolvedTitle = res.Title
	}

	targetEpisode, err := parseEpisode(item.Episode)
	if err != nil {
		return deliveryOutcomeFailed, err
	}

	if progress != nil {
		if entry, ok := progress[item.AniListID]; ok && entry.Progress >= targetEpisode {
			return deliveryOutcomeCompleted, nil
		}
	}

	if err := m.services.update(item.AniListID, item.Episode); err != nil {
		if probeErr := m.services.probe(aniListProbeTimeout); probeErr != nil {
			return deliveryOutcomeRetryNetwork, probeErr
		}
		return deliveryOutcomeFailed, err
	}

	if progress != nil {
		entry := progress[item.AniListID]
		entry.ID = item.AniListID
		entry.Progress = targetEpisode
		if entry.Title == "" {
			entry.Title = item.ResolvedTitle
		}
		progress[item.AniListID] = entry
	}
	return deliveryOutcomeCompleted, nil
}

func (m *syncManager) persistRuntime() {
	if m.runtime == nil {
		return
	}
	if err := m.runtime.PersistNow(); err != nil {
		fmt.Printf("[balls/status] Write error: %v\n", err)
	}
}

func newOutboxItem(snap state.SessionSnapshot, now time.Time) outbox.Item {
	return outbox.Item{
		ID:            uuid.NewString(),
		CreatedAt:     now.UTC(),
		SourceFile:    snap.CurrentFile,
		AnimeTitle:    snap.AnimeTitle,
		AnimeSeason:   snap.AnimeSeason,
		Episode:       snap.Episode,
		SearchQuery:   snap.SearchQuery,
		AniListID:     snap.AniListID,
		ResolvedTitle: snap.AnimeTitle,
		State:         outbox.StatePending,
	}
}

func itemMeta(item *outbox.Item) *parser.EpisodeMeta {
	return &parser.EpisodeMeta{
		AnimeTitle:    item.AnimeTitle,
		AnimeSeason:   item.AnimeSeason,
		EpisodeNumber: item.Episode,
		SearchQuery:   item.SearchQuery,
	}
}

func progressMap(entries []tracker.ListEntry) map[string]tracker.ListEntry {
	progress := make(map[string]tracker.ListEntry, len(entries))
	for _, entry := range entries {
		progress[entry.ID] = entry
	}
	return progress
}

func parseEpisode(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid episode %q: %w", raw, err)
	}
	return n, nil
}

func backoffForAttempt(attempt int) time.Duration {
	if attempt <= 0 {
		return retrySchedule[0]
	}
	if attempt <= len(retrySchedule) {
		return retrySchedule[attempt-1]
	}
	return 15 * time.Minute
}

func isAniListOffline(err error) bool {
	if err == nil {
		return false
	}
	return tracker.ProbeAniList(aniListProbeTimeout) != nil
}

func markQueuedStatus(runtime *watcherRuntime, title string) {
	if runtime == nil {
		return
	}
	if err := runtime.Transition(statuspkg.PhaseWatching, fmt.Sprintf("Queued AniList sync for %q until AniList is reachable.", title), nil); err != nil {
		fmt.Printf("[balls/status] Write error: %v\n", err)
	}
}
