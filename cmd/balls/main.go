// Command balls is the CLI entry point for the Background Anime List Logging System.
//
// Usage:
//
//	balls start             - Start the background watcher loop.
//	balls status            - Print the currently loaded anime, episode, and playback %.
//	balls test <filename>   - Dry-run: parse filename and resolve AniList ID.
package main

import (
	"fmt"
	"os"
	"time"

	"balls/pkg/config"

	"balls/pkg/db"
	"balls/pkg/ipc"
	"balls/pkg/outbox"
	"balls/pkg/parser"
	"balls/pkg/resolver"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "start":
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
			os.Exit(1)
		}
		runStart(cfg.PercentThreshold)
	case "status":
		runStatus()
	case "test":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: balls test <filename>")
			os.Exit(1)
		}
		runTest(os.Args[2])
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

// --------------------------------------------------------------------------
// commands
// --------------------------------------------------------------------------

// runStart is the main watcher loop. It connects to mpv, observes properties,
// and processes incoming events until the process is killed.
func runStart(percentThreshold float64) {
	fmt.Println("[balls] Starting watcher — waiting for mpv...")

	relDB, err := db.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to load relations DB: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("[balls] Relations DB: %s\n", relDB.Path())
	outboxStore, err := outbox.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to load outbox store: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("[balls] Outbox   : %s\n", outboxStore.Path())

	session := &state.Session{}
	runtime, err := newWatcherRuntime(session, outboxStore, percentThreshold)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to initialize runtime status: %v\n", err)
		os.Exit(1)
	}
	defer runtime.Close()
	if err := runtime.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to write initial runtime status: %v\n", err)
		os.Exit(1)
	}
	syncer := newSyncManager(outboxStore, relDB, runtime)
	defer syncer.Close()
	syncer.Start()

	waiting := &waitingLogger{}
	waiting.Enter(time.Now())
	if err := runtime.Transition(statuspkg.PhaseWaitingForMPV, "Waiting for mpv IPC socket.", nil); err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to write waiting status: %v\n", err)
		os.Exit(1)
	}

	for {
		client := waitForMPV(runtime, waiting)
		fmt.Println("[balls] Connected to mpv IPC socket.")

		if err := client.ObserveProperties(); err != nil {
			fmt.Fprintf(os.Stderr, "[balls] Could not observe properties: %v\n", err)
			if statusErr := runtime.Transition(statuspkg.PhaseWaitingForMPV, "Waiting for mpv IPC socket.", err); statusErr != nil {
				fmt.Printf("[balls/status] Write error: %v\n", statusErr)
			}
			session.Reset("", "", "")
			waiting.Enter(time.Now())
			client.Close()
			continue
		}

		if err := runtime.Transition(statuspkg.PhaseWatching, fmt.Sprintf("Watching mpv events (update threshold: %.1f%%).", percentThreshold), nil); err != nil {
			fmt.Printf("[balls/status] Write error: %v\n", err)
		}
		fmt.Printf("[balls] Watching mpv events (update threshold: %.1f%%)...\n", percentThreshold)
		processEvents(client, session, relDB, percentThreshold, runtime, syncer)

		client.Close()
		session.Reset("", "", "")
		if err := runtime.Transition(statuspkg.PhaseWaitingForMPV, "mpv disconnected. Waiting to reconnect.", nil); err != nil {
			fmt.Printf("[balls/status] Write error: %v\n", err)
		}
		fmt.Println("[balls] mpv disconnected. Waiting for it to reopen...")
		waiting.Enter(time.Now())
	}
}

func waitForMPV(runtime *watcherRuntime, waiting *waitingLogger) *ipc.Client {
	for {
		client, err := ipc.Connect()
		if err == nil {
			waiting.Reset()
			return client
		}

		runtime.SetLastError(err)
		now := time.Now()
		waiting.Enter(now)
		if waiting.ShouldLogSummary(now) {
			elapsed := waiting.Elapsed(now)
			fmt.Printf("[balls] Still waiting for mpv IPC socket (%s elapsed).\n", elapsed)
			if statusErr := runtime.Transition(statuspkg.PhaseWaitingForMPV, fmt.Sprintf("Still waiting for mpv IPC socket (%s elapsed).", elapsed), err); statusErr != nil {
				fmt.Printf("[balls/status] Write error: %v\n", statusErr)
			}
		}

		time.Sleep(mpvRetryInterval)
	}
}

// processEvents reads from the mpv event channel until it closes.
func processEvents(client *ipc.Client, session *state.Session, relDB *db.DB, percentThreshold float64, runtime *watcherRuntime, syncer *syncManager) {
	events := client.Listen()

	for ev := range events {
		switch ev.Name {
		case "filename":
			handleFilenameChange(ev, session, relDB, runtime)
		case "percent-pos":
			handlePercentPos(ev, session, percentThreshold, runtime, syncer)
		}
	}
}

// handleFilenameChange fires when mpv loads a new file.
func handleFilenameChange(ev ipc.MPVEvent, session *state.Session, relDB *db.DB, runtime *watcherRuntime) {
	filename, ok := ev.Data.(string)
	if !ok || filename == "" {
		return
	}

	fmt.Printf("[balls] New file: %s\n", filename)

	meta, err := parser.Parse(filename)
	if err != nil {
		fmt.Printf("[balls] Parser: %v\n", err)
		session.Reset(filename, "", "")
		session.MarkTerminalError(filename)
		if statusErr := runtime.Transition(statuspkg.PhaseError, fmt.Sprintf("Could not parse %q.", filename), err); statusErr != nil {
			fmt.Printf("[balls/status] Write error: %v\n", statusErr)
		}
		return
	}

	fmt.Printf("[balls] Detected: %q  Episode: %s\n", meta.AnimeTitle, meta.EpisodeNumber)
	if meta.AnimeSeason != "" {
		fmt.Printf("[balls] Season : %s\n", meta.AnimeSeason)
	}
	session.ResetWithMeta(filename, meta)
	if err := runtime.Transition(statuspkg.PhaseResolving, fmt.Sprintf("Resolving AniList entry for %q.", meta.AnimeTitle), nil); err != nil {
		fmt.Printf("[balls/status] Write error: %v\n", err)
	}

	// Resolve AniList ID in the background so we don't block the event loop.
	go func(m *parser.EpisodeMeta) {
		res, err := resolver.Resolve(m, relDB)
		if err != nil {
			fmt.Printf("[balls/resolver] Resolution failed: %v\n", err)
			if isAniListOffline(err) {
				if session.MarkPendingNetwork(filename) {
					if statusErr := runtime.Transition(statuspkg.PhaseWatching, fmt.Sprintf("AniList is unreachable. %q will be queued if playback crosses the threshold.", m.AnimeTitle), nil); statusErr != nil {
						fmt.Printf("[balls/status] Write error: %v\n", statusErr)
					}
				}
				return
			}
			if session.MarkTerminalError(filename) {
				if statusErr := runtime.Transition(statuspkg.PhaseError, fmt.Sprintf("Could not resolve AniList entry for %q.", m.AnimeTitle), err); statusErr != nil {
					fmt.Printf("[balls/status] Write error: %v\n", statusErr)
				}
			}
			return
		}
		fmt.Printf("[balls/resolver] Resolved: %s → ID %s (via %s)\n", res.Title, res.AniListID, res.Source)
		if session.SetResolved(filename, res.AniListID, m.EpisodeNumber, res.Source) {
			if statusErr := runtime.Transition(statuspkg.PhaseReady, fmt.Sprintf("Ready to update AniList for %q.", res.Title), nil); statusErr != nil {
				fmt.Printf("[balls/status] Write error: %v\n", statusErr)
			}
		}
	}(meta)
}

// handlePercentPos fires on every seek/tick update from mpv.
func handlePercentPos(ev ipc.MPVEvent, session *state.Session, percentThreshold float64, runtime *watcherRuntime, syncer *syncManager) {
	pct, ok := ev.Data.(float64)
	if !ok {
		return
	}
	session.SetPlaybackPercent(pct)

	snap := session.Snapshot()

	if snap.DeliveryState == state.DeliveryStateQueued || snap.DeliveryState == state.DeliveryStateUpdated || snap.DeliveryState == state.DeliveryStateTerminalError {
		return
	}
	if pct < percentThreshold {
		return
	}
	if snap.AniListID == "" && snap.DeliveryState != state.DeliveryStatePendingNetwork {
		return
	}

	fmt.Printf("[balls] %.1f%% reached (%.1f%%) — syncing AniList...\n", percentThreshold, pct)
	queued, err := syncer.HandleThreshold(snap)
	if err != nil {
		fmt.Printf("[balls/tracker] Update error: %v\n", err)
		session.MarkTerminalError(snap.CurrentFile)
		if statusErr := runtime.Transition(statuspkg.PhaseError, fmt.Sprintf("AniList update failed for %q.", snap.AnimeTitle), err); statusErr != nil {
			fmt.Printf("[balls/status] Write error: %v\n", statusErr)
		}
		return
	}
	if queued {
		if session.MarkQueued(snap.CurrentFile) {
			markQueuedStatus(runtime, snap.AnimeTitle)
		}
		return
	}

	session.MarkUpdated()
	if err := runtime.Transition(statuspkg.PhaseUpdated, fmt.Sprintf("AniList updated for %q.", snap.AnimeTitle), nil); err != nil {
		fmt.Printf("[balls/status] Write error: %v\n", err)
	}
}

// runStatus prints the current session state.
func runStatus() {
	store, err := statuspkg.NewStore()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to open status store: %v\n", err)
		os.Exit(1)
	}

	snap, err := store.Read()
	if os.IsNotExist(err) {
		fmt.Print(renderMissingStatus())
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[balls] Failed to read status snapshot: %v\n", err)
		os.Exit(1)
	}

	fmt.Print(renderSnapshotStatus(snap, time.Now()))
}

// runTest is a dry-run that parses the filename and runs the full resolution
// flow without touching AniList.
func runTest(filename string) {
	fmt.Printf("[balls test] Filename: %s\n", filename)

	meta, err := parser.Parse(filename)
	if err != nil {
		fmt.Printf("[balls test] Parser error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("[balls test] Title   : %s\n", meta.AnimeTitle)
	if meta.AnimeSeason != "" {
		fmt.Printf("[balls test] Season  : %s\n", meta.AnimeSeason)
	}
	fmt.Printf("[balls test] Episode : %s\n", meta.EpisodeNumber)

	relDB, err := db.Load()
	if err != nil {
		fmt.Printf("[balls test] Failed to load relations DB: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("[balls test] DB path : %s\n", relDB.Path())

	fmt.Println("[balls test] Resolving against eligible AniList entries...")
	res, err := resolver.Resolve(meta, relDB)
	if err != nil {
		fmt.Printf("[balls test] Resolution error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("[balls test] AniList ID: %s\n", res.AniListID)
	fmt.Printf("[balls test] Title     : %s\n", res.Title)
	fmt.Printf("[balls test] Source    : %s\n", res.Source)
	fmt.Println("[balls test] Dry-run complete — AniList NOT updated.")
}

func printUsage() {
	fmt.Println(`BALLS — Background Anime List Logging System

Usage:
  balls start              Start the background watcher loop
  balls status             Show the last live watcher snapshot from status.json
  balls test <filename>    Dry-run: parse filename and resolve AniList ID

Configuration:
  A config.json file will be automatically created next to relations.json on first start.
  Edit config.json to change the playback percentage required to update.
  Offline sync events are persisted to outbox.json and replayed automatically.
  percent_threshold must be greater than 0 and at most 100.`)
}
