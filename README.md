# BALLS - Background Anime List Logging System

A lightweight Go daemon that watches [mpv](https://mpv.io/) via its IPC socket and automatically updates your [AniList](https://anilist.co/) progress when you reach a predefined percentage (default **85%**) of an episode.

---

## How it works

1. **Connect** – BALLS dials mpv's IPC socket (Named Pipe on Windows, Unix socket on Linux/macOS) every 5 s until mpv is available, while keeping the terminal output concise.
2. **Observe** – It subscribes to `filename` and `percent-pos` property events.
3. **Parse** – When a new file loads, [anitogo](https://github.com/nssteinbrenner/anitogo) extracts the anime title and episode number natively in microseconds.
4. **Resolve** – BALLS checks `relations.json` first, then falls back to your AniList list snapshot from Chibi, prioritising `CURRENT`, `PLANNING`, then `PAUSED`.
5. **Trigger** – At the configured threshold (default 85% playback), BALLS either updates AniList immediately or writes a durable queued event to `outbox.json`.
6. **Replay** – Pending outbox items are retried in FIFO order with backoff (`30s`, `1m`, `2m`, `5m`, then `15m`) until AniList is reachable again.

---

## Prerequisites

| Tool | Purpose |
|------|---------|
| [mpv](https://mpv.io/) | Media player (requires `input-ipc-server` configured) |
| [chibi](https://github.com/CosmicPredator/chibi-cli) | AniList CLI — must be authenticated |
| Go ≥ 1.21 | Only needed to build from source |

### mpv IPC setup

Add to your `mpv.conf`:

```ini
# Windows
input-ipc-server=\\.\pipe\mpvsocket

# Linux / macOS
input-ipc-server=/tmp/mpvsocket
```

---

## Installation

```sh
git clone https://github.com/TheInternetUse7/balls
cd balls
# For Windows (CMD):
copy balls.exe %LOCALAPPDATA%\Microsoft\WindowsApps\

# For Windows (PowerShell):
copy balls.exe $env:LOCALAPPDATA\Microsoft\WindowsApps\

# Or the recommended Go way (Universal):
go install ./cmd/balls
```

---

## Usage

```
balls start              Start the background watcher loop
balls status             Show the last live watcher snapshot from status.json
balls test <filename>    Dry-run: parse + search without updating AniList
balls service <action>   Manage the background integration
                         Actions: install | uninstall | start | stop | restart | status

Configuration:
  A config.json file will be automatically generated in your configuration directory upon first run. You can modify the `percent_threshold` inside it to configure the update threshold. Valid values are greater than 0 and up to 100.
  A status.json snapshot is also kept in the same directory while the watcher is running.
  Offline updates are persisted in outbox.json and replayed automatically.
  Watcher runs mirror logs to daemon.log in the same config directory.
```

### Example

```sh
# Verify your setup with a test filename before running the daemon:
balls test "High School DxD - S03E05 (BD 1080p H.264 FLAC) [Dual Audio] [IK].mkv"

# Output:
# [balls test] Title   : High School DxD
# [balls test] Season  : 03
# [balls test] Episode : 05
# [balls test] DB path : %APPDATA%\balls\relations.json
# [balls test] Resolving against eligible AniList entries...
# [balls/resolver] ✓ Matched via Eligible List → High School DxD BorN (20745)
# [balls test] AniList ID: 20745
# [balls test] Title     : High School DxD BorN
# [balls test] Source    : active_list
# [balls test] Dry-run complete — AniList NOT updated.

# Start the daemon in the foreground:
balls start

# Install BALLS as a background integration for the current user:
balls service install

# Inspect the background integration directly:
balls service status

# Inspect the current watcher snapshot from another shell:
balls status
```

---

## Background Integration

- Windows uses a per-user Startup-folder launcher named `BALLS.vbs`, which starts BALLS hidden without requiring an admin terminal.
- Linux uses a per-user `systemd --user` unit named `balls.service`.
- `balls service install` stores the current executable path in the launcher/unit. If you move the binary later, rerun `balls service install`.
- Watcher runs now mirror console output to `daemon.log` in the BALLS config directory, with simple rollover to `daemon.log.1` when the log exceeds 5 MB.
