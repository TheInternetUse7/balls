# BALLS - Background Anime List Logging System

A lightweight Go daemon that watches [mpv](https://mpv.io/) via its IPC socket and automatically updates your [AniList](https://anilist.co/) progress when you reach a predefined percentage (default 85%) of an episode.

---

## How it works

1. **Connect** – BALLS dials mpv's IPC socket (Named Pipe on Windows, Unix socket on Linux/macOS) every 5 s until mpv is available, while keeping the terminal output concise.
2. **Observe** – It subscribes to `filename` and `percent-pos` property events.
3. **Parse** – When a new file loads, [anitogo](https://github.com/nssteinbrenner/anitogo) extracts the anime title and episode number natively in microseconds.
4. **Resolve** – BALLS checks `relations.json` first, then falls back to your local Chibi list snapshot (`chibi ls`), prioritising `CURRENT`, `PLANNING`, then `PAUSED`. If a cached title does not match, BALLS fetches full title metadata (including alternate titles and synonyms) for eligible entries via `chibi query` and retries.
5. **Trigger** – At the configured threshold (default 85% playback), BALLS stages the absolute episode progress with `chibi update`. If Chibi had no pending changes beforehand, BALLS immediately runs `chibi push`.
6. **Pending changes** – Chibi’s SQLite queue owns offline durability. If the push fails or Chibi already has pending changes, BALLS leaves the update staged and tells you to run `chibi push` or `chibi sync`.
7. **Startup refresh** – When Chibi is authenticated and has no pending changes, BALLS runs a best-effort `chibi pull` at startup so the local snapshot stays current.

---

## Prerequisites

| Tool                                                    | Purpose                                                        |
| ------------------------------------------------------- | -------------------------------------------------------------- |
| [mpv](https://mpv.io/)                                  | Media player (requires `input-ipc-server` configured)          |
| [chibi v2](https://github.com/CosmicPredator/chibi-cli) | AniList CLI — **v2.x required**; must be authenticated to push |
| Go ≥ 1.26.1                                             | Only needed to build from source                               |

### Chibi v2 setup and migration

BALLS requires Chibi v2. Check the binary BALLS will run:

```sh
chibi --version
# v2.0.1
```

Chibi v1 reports `chibi version ...` and is rejected at startup.

1. Replace the `chibi` on your `PATH` with v2, or set `chibi_path` in `config.json` (see below).
2. Run `chibi auth login` so BALLS can push updates, then `chibi pull` to populate the local snapshot.
3. Chibi v2 imports a legacy `state.json` next to `state.db` automatically on first use.
4. Verify a filename with `balls test "<filename>"`; it resolves against Chibi’s local snapshot and never stages or pushes updates.

`config.json` is created in the BALLS config directory (`%APPDATA%\balls` on Windows, `~/.config/balls` on Linux, `~/Library/Application Support/balls` on macOS). `chibi_path` is optional; when empty, BALLS uses `chibi` from `PATH`:

```json
{
  "percent_threshold": 85,
  "chibi_path": "path/to/chibi"
}
```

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

### Download a release

Prebuilt binaries are published on [GitHub Releases](https://github.com/TheInternetUse7/balls/releases):

| OS      | Architectures    | Archive              |
| ------- | ---------------- | -------------------- |
| Windows | `amd64`, `arm64` | `.zip` (`balls.exe`) |
| Linux   | `amd64`, `arm64` | `.tar.gz` (`balls`)  |

Each release includes `balls_<tag>_checksums.txt` for verifying downloads. Example on Linux:

```sh
tar -xzf balls_v0.1.0_linux_amd64.tar.gz
cd balls_v0.1.0_linux_amd64
./balls --version
```

Release versions come from the Git tag used to build the release; `balls --version` prints the embedded tag.

### Build from source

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
balls status             Show the live watcher snapshot via local IPC
balls test <filename>    Dry-run: parse + resolve against Chibi's local snapshot
balls service <action>   Manage the background integration
                         Actions: install | uninstall | start | stop | restart | status
balls --version          Print the BALLS version

Configuration:
  A config.json file is created in the BALLS config directory on first run.
  percent_threshold changes the playback percentage required to update (greater than 0, at most 100).
  chibi_path optionally selects a specific Chibi v2 executable instead of looking up `chibi` on PATH.
  Live watcher status is served in memory over a local named pipe (Windows) or Unix socket.
  Updates are staged in Chibi's SQLite state. Pending changes belong to Chibi: use `chibi status`,
  `chibi diff`, and `chibi push` or `chibi sync` to review and publish them.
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
# [balls test] Chibi   : v2.0.1 (C:\path\to\chibi.exe)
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
