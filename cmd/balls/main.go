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
	"balls/pkg/daemonlog"

	"balls/pkg/db"
	"balls/pkg/ipc"
	"balls/pkg/parser"
	"balls/pkg/resolver"
	servicepkg "balls/pkg/service"
	"balls/pkg/state"
	statuspkg "balls/pkg/status"
	"balls/pkg/tracker"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type command struct {
	name string
	args []string
}

func run(args []string) error {
	cmd, err := parseCommand(args)
	if err != nil {
		printUsage()
		return err
	}

	switch cmd.name {
	case "start":
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
		return runStart(cfg)
	case "status":
		return runStatus()
	case "test":
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
		return runTest(cmd.args[0], cfg)
	case "service":
		return runServiceCommand(cmd.args)
	default:
		printUsage()
		return fmt.Errorf("unknown command: %s", cmd.name)
	}
}

func parseCommand(args []string) (command, error) {
	if len(args) == 0 {
		return command{}, fmt.Errorf("missing command")
	}

	switch args[0] {
	case "start", "status":
		return command{name: args[0]}, nil
	case "test":
		if len(args) < 2 {
			return command{}, fmt.Errorf("usage: balls test <filename>")
		}
		return command{name: "test", args: []string{args[1]}}, nil
	case "service":
		if len(args) < 2 {
			return command{}, fmt.Errorf("usage: balls service <install|uninstall|start|stop|restart|status>")
		}
		return command{name: "service", args: args[1:]}, nil
	default:
		return command{}, fmt.Errorf("unknown command: %s", args[0])
	}
}

// runStart is the main watcher loop. It connects to mpv, observes properties,
// and processes incoming events until the process is killed.
func runStart(cfg *config.Config) error {
	logStream, err := daemonlog.Start()
	if err != nil {
		return fmt.Errorf("failed to initialize daemon log: %w", err)
	}
	defer func() {
		if closeErr := logStream.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "[balls/log] Close error: %v\n", closeErr)
		}
	}()

	chibi := tracker.New(cfg.ChibiPath)
	version, err := chibi.CheckVersion()
	if err != nil {
		return fmt.Errorf("[balls] %w", err)
	}

	fmt.Println("[balls] Starting watcher - waiting for mpv...")
	fmt.Printf("[balls] Chibi    : %s (%s)\n", version.Raw, version.BinaryPath)

	relDB, err := db.Load()
	if err != nil {
		return fmt.Errorf("[balls] failed to load relations DB: %w", err)
	}
	fmt.Printf("[balls] Relations DB: %s\n", relDB.Path())
	logPath, err := daemonlog.Path()
	if err != nil {
		return fmt.Errorf("[balls] failed to resolve daemon log path: %w", err)
	}
	fmt.Printf("[balls] Log File : %s\n", logPath)

	refreshChibiOnStartup(chibi)

	session := &state.Session{}
	runtime, err := newWatcherRuntime(session, cfg.PercentThreshold)
	if err != nil {
		return fmt.Errorf("[balls] failed to initialize runtime status: %w", err)
	}
	defer runtime.Close()
	if err := runtime.Start(); err != nil {
		return fmt.Errorf("[balls] failed to write initial runtime status: %w", err)
	}

	waiting := &waitingLogger{}
	waiting.Enter(time.Now())
	if err := runtime.Transition(statuspkg.PhaseWaitingForMPV, "Waiting for mpv IPC socket.", nil); err != nil {
		return fmt.Errorf("[balls] failed to write waiting status: %w", err)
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

		if err := runtime.Transition(statuspkg.PhaseWatching, fmt.Sprintf("Watching mpv events (update threshold: %.1f%%).", cfg.PercentThreshold), nil); err != nil {
			fmt.Printf("[balls/status] Write error: %v\n", err)
		}
		fmt.Printf("[balls] Watching mpv events (update threshold: %.1f%%)...\n", cfg.PercentThreshold)
		processEvents(client, session, relDB, cfg.PercentThreshold, runtime, chibi)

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
func processEvents(client *ipc.Client, session *state.Session, relDB *db.DB, percentThreshold float64, runtime *watcherRuntime, chibi *tracker.Client) {
	events := client.Listen()

	for ev := range events {
		switch ev.Name {
		case "filename":
			handleFilenameChange(ev, session, relDB, runtime, chibi)
		case "percent-pos":
			handlePercentPos(ev, session, percentThreshold, runtime, chibi)
		}
	}
}

// handleFilenameChange fires when mpv loads a new file.
func handleFilenameChange(ev ipc.MPVEvent, session *state.Session, relDB *db.DB, runtime *watcherRuntime, chibi *tracker.Client) {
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
		res, err := resolver.Resolve(m, relDB, chibi)
		if err != nil {
			fmt.Printf("[balls/resolver] Resolution failed: %v\n", err)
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

type progressUpdater interface {
	UpdateProgress(anilistID, episode string) (tracker.UpdateResult, error)
}

// handlePercentPos fires on every seek/tick update from mpv.
func handlePercentPos(ev ipc.MPVEvent, session *state.Session, percentThreshold float64, runtime *watcherRuntime, chibi progressUpdater) {
	pct, ok := ev.Data.(float64)
	if !ok {
		return
	}
	session.SetPlaybackPercent(pct)

	snap := session.Snapshot()

	if snap.DeliveryState == state.DeliveryStateStaged || snap.DeliveryState == state.DeliveryStateUpdated || snap.DeliveryState == state.DeliveryStateTerminalError {
		return
	}
	if pct < percentThreshold {
		return
	}
	if snap.AniListID == "" {
		return
	}

	fmt.Printf("[balls] %.1f%% reached (%.1f%%) — syncing AniList...\n", percentThreshold, pct)
	result, err := chibi.UpdateProgress(snap.AniListID, snap.Episode)
	if err != nil {
		fmt.Printf("[balls/tracker] Update error: %v\n", err)
		session.MarkTerminalError(snap.CurrentFile)
		if statusErr := runtime.Transition(statuspkg.PhaseError, fmt.Sprintf("AniList update failed for %q.", snap.AnimeTitle), err); statusErr != nil {
			fmt.Printf("[balls/status] Write error: %v\n", statusErr)
		}
		return
	}

	if !result.Pushed {
		session.MarkStaged()
		message := fmt.Sprintf("Progress staged in Chibi for %q. Run chibi push or sync to publish.", snap.AnimeTitle)
		var statusErr error
		switch {
		case result.SkippedPush:
			message = fmt.Sprintf("Progress staged in Chibi for %q; Chibi already has pending changes. Run chibi push or sync.", snap.AnimeTitle)
			fmt.Printf("[balls/tracker] %s\n", message)
			statusErr = runtime.Transition(statuspkg.PhaseStaged, message, nil)
		case result.PushErr != nil:
			message = fmt.Sprintf("Progress staged in Chibi for %q, but automatic push did not complete. Run chibi push or sync.", snap.AnimeTitle)
			fmt.Printf("[balls/tracker] %s (%v)\n", message, result.PushErr)
			statusErr = runtime.Transition(statuspkg.PhaseStaged, message, result.PushErr)
		default:
			fmt.Printf("[balls/tracker] %s\n", message)
			statusErr = runtime.Transition(statuspkg.PhaseStaged, message, nil)
		}
		if statusErr != nil {
			fmt.Printf("[balls/status] Write error: %v\n", statusErr)
		}
		return
	}

	session.MarkUpdated()
	if err := runtime.Transition(statuspkg.PhaseUpdated, fmt.Sprintf("AniList updated for %q.", snap.AnimeTitle), nil); err != nil {
		fmt.Printf("[balls/status] Write error: %v\n", err)
	}
}

// runStatus prints the current session state.
func runStatus() error {
	store, err := statuspkg.NewStore()
	if err != nil {
		return fmt.Errorf("[balls] failed to open status store: %w", err)
	}

	manager, err := servicepkg.New()
	if err != nil {
		return err
	}
	serviceStatus := manager.Status()

	snap, err := store.Read()
	if os.IsNotExist(err) {
		fmt.Print(renderFullStatus(serviceStatus, nil, time.Now()))
		return nil
	}
	if err != nil {
		return fmt.Errorf("[balls] failed to read status snapshot: %w", err)
	}

	fmt.Print(renderFullStatus(serviceStatus, snap, time.Now()))
	return nil
}

// runTest is a dry-run that parses the filename and resolves against the local
// Chibi snapshot without staging or pushing an update.
func runTest(filename string, cfg *config.Config) error {
	fmt.Printf("[balls test] Filename: %s\n", filename)

	meta, err := parser.Parse(filename)
	if err != nil {
		return fmt.Errorf("[balls test] parser error: %w", err)
	}

	fmt.Printf("[balls test] Title   : %s\n", meta.AnimeTitle)
	if meta.AnimeSeason != "" {
		fmt.Printf("[balls test] Season  : %s\n", meta.AnimeSeason)
	}
	fmt.Printf("[balls test] Episode : %s\n", meta.EpisodeNumber)

	chibi := tracker.New(cfg.ChibiPath)
	version, err := chibi.CheckVersion()
	if err != nil {
		return fmt.Errorf("[balls test] %w", err)
	}
	fmt.Printf("[balls test] Chibi   : %s (%s)\n", version.Raw, version.BinaryPath)

	relDB, err := db.Load()
	if err != nil {
		return fmt.Errorf("[balls test] failed to load relations DB: %w", err)
	}
	fmt.Printf("[balls test] DB path : %s\n", relDB.Path())

	fmt.Println("[balls test] Resolving against eligible AniList entries...")
	res, err := resolver.Resolve(meta, relDB, chibi)
	if err != nil {
		return fmt.Errorf("[balls test] resolution error: %w", err)
	}

	fmt.Printf("[balls test] AniList ID: %s\n", res.AniListID)
	fmt.Printf("[balls test] Title     : %s\n", res.Title)
	fmt.Printf("[balls test] Source    : %s\n", res.Source)
	fmt.Println("[balls test] Dry-run complete — AniList NOT updated.")
	return nil
}

func refreshChibiOnStartup(chibi *tracker.Client) {
	auth, err := chibi.AuthStatus()
	if err != nil {
		fmt.Printf("[balls/chibi] Could not check authentication: %v\n", err)
		return
	}
	if !auth.Authenticated {
		fmt.Println("[balls/chibi] Chibi is not authenticated; updates will be staged until `chibi auth login` and push.")
		return
	}

	status, err := chibi.Status()
	if err != nil {
		fmt.Printf("[balls/chibi] Could not inspect Chibi state: %v\n", err)
		return
	}
	if status.PendingChanges > 0 {
		fmt.Printf("[balls/chibi] Chibi has %d pending change(s); skipping startup pull.\n", status.PendingChanges)
		return
	}

	pulled, err := chibi.Pull()
	if err != nil {
		fmt.Printf("[balls/chibi] Startup pull failed: %v\n", err)
		return
	}
	fmt.Printf("[balls/chibi] Pulled Chibi snapshot for %s (%d anime, %d manga).\n", pulled.User, pulled.AnimeCount, pulled.MangaCount)
}

func runServiceCommand(args []string) error {
	manager, err := servicepkg.New()
	if err != nil {
		return err
	}

	out, err := handleServiceAction(args, manager)
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}

func handleServiceAction(args []string, manager servicepkg.Manager) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("usage: balls service <install|uninstall|start|stop|restart|status>")
	}

	switch args[0] {
	case "install":
		if err := manager.Install(); err != nil {
			return "", err
		}
	case "uninstall":
		if err := manager.Uninstall(); err != nil {
			return "", err
		}
	case "start":
		if err := manager.Start(); err != nil {
			return "", err
		}
	case "stop":
		if err := manager.Stop(); err != nil {
			return "", err
		}
	case "restart":
		if err := manager.Restart(); err != nil {
			return "", err
		}
	case "status":
	default:
		return "", fmt.Errorf("usage: balls service <install|uninstall|start|stop|restart|status>")
	}

	return renderServiceStatus(manager.Status()), nil
}

func printUsage() {
	fmt.Println(`BALLS — Background Anime List Logging System

Usage:
  balls start              Start the background watcher loop
  balls status             Show the last live watcher snapshot from status.json
  balls test <filename>    Dry-run: parse filename and resolve AniList ID
  balls service <action>   Manage the background integration
                           Actions: install | uninstall | start | stop | restart | status

Configuration:
  A config.json file will be automatically created next to relations.json on first start.
  Edit config.json to change percent_threshold (greater than 0, at most 100).
  Set the optional chibi_path to use a specific Chibi v2 executable instead of PATH.
  Updates are staged in Chibi and pushed immediately when Chibi has no other pending changes.
  If a push does not complete, run 'chibi push' or 'chibi sync' to publish the staged update.`)
}
