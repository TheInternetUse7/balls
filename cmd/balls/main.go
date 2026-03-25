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

	"balls/pkg/config"

	"balls/pkg/db"
	"balls/pkg/ipc"
	"balls/pkg/parser"
	"balls/pkg/resolver"
	"balls/pkg/state"
	"balls/pkg/tracker"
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

	session := &state.Session{}

	for {
		client, err := ipc.Connect()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[balls] Fatal connection error: %v\n", err)
			os.Exit(1)
		}

		if err := client.ObserveProperties(); err != nil {
			fmt.Fprintf(os.Stderr, "[balls] Could not observe properties: %v\n", err)
			client.Close()
			continue
		}

		fmt.Printf("[balls] Watching mpv events (update threshold: %.1f%%)...\n", percentThreshold)
		processEvents(client, session, relDB, percentThreshold)

		client.Close()
		fmt.Println("[balls] mpv disconnected. Waiting for it to reopen...")
	}
}

// processEvents reads from the mpv event channel until it closes.
func processEvents(client *ipc.Client, session *state.Session, relDB *db.DB, percentThreshold float64) {
	events := client.Listen()

	for ev := range events {
		switch ev.Name {
		case "filename":
			handleFilenameChange(ev, session, relDB)
		case "percent-pos":
			handlePercentPos(ev, session, percentThreshold)
		}
	}
}

// handleFilenameChange fires when mpv loads a new file.
func handleFilenameChange(ev ipc.MPVEvent, session *state.Session, relDB *db.DB) {
	filename, ok := ev.Data.(string)
	if !ok || filename == "" {
		return
	}

	fmt.Printf("[balls] New file: %s\n", filename)

	meta, err := parser.Parse(filename)
	if err != nil {
		fmt.Printf("[balls] Parser: %v\n", err)
		session.Reset(filename, "")
		session.MarkSearchFailed()
		return
	}

	fmt.Printf("[balls] Detected: %q  Episode: %s\n", meta.AnimeTitle, meta.EpisodeNumber)
	if meta.AnimeSeason != "" {
		fmt.Printf("[balls] Season : %s\n", meta.AnimeSeason)
	}
	session.Reset(filename, meta.AnimeTitle)

	// Resolve AniList ID in the background so we don't block the event loop.
	go func(m *parser.EpisodeMeta) {
		res, err := resolver.Resolve(m, relDB)
		if err != nil {
			fmt.Printf("[balls/resolver] Resolution failed: %v\n", err)
			session.MarkSearchFailed()
			return
		}
		fmt.Printf("[balls/resolver] Resolved: %s → ID %s (via %s)\n", res.Title, res.AniListID, res.Source)
		session.SetResolved(res.AniListID, m.EpisodeNumber)
	}(meta)
}

// handlePercentPos fires on every seek/tick update from mpv.
func handlePercentPos(ev ipc.MPVEvent, session *state.Session, percentThreshold float64) {
	pct, ok := ev.Data.(float64)
	if !ok {
		return
	}

	snap := session.Snapshot()

	if snap.IsUpdated || snap.SearchFailed || snap.AniListID == "" {
		return
	}

	if pct >= percentThreshold {
		fmt.Printf("[balls] %.1f%% reached (%.1f%%) — updating AniList...\n", percentThreshold, pct)
		if err := tracker.Update(snap.AniListID, snap.Episode); err != nil {
			fmt.Printf("[balls/tracker] Update error: %v\n", err)
			return
		}
		session.MarkUpdated()
	}
}

// runStatus prints the current session state.
func runStatus() {
	fmt.Println("[balls] status: BALLS is a single-process daemon.")
	fmt.Println("        Run `balls start` in a terminal to start watching.")
	fmt.Println("        (IPC status endpoint coming in a future release.)")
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
  balls status             Show the currently tracked anime and progress
  balls test <filename>    Dry-run: parse filename and resolve AniList ID

Configuration:
  A config.json file will be automatically created next to relations.json on first start.
  Edit config.json to change the playback percentage required to update.
  percent_threshold must be greater than 0 and at most 100.`)
}
