// Package tracker wraps the Chibi v2 CLI's JSON mode to resolve media, read
// the local list snapshot, stage progress updates, and push them to AniList.
package tracker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Titles is the set of titles returned by Chibi/AniList.
type Titles struct {
	Romaji   string   `json:"romaji"`
	English  string   `json:"english"`
	Native   string   `json:"native"`
	Synonyms []string `json:"synonyms,omitempty"`
}

// All returns all non-empty titles without duplicates.
func (t Titles) All() []string {
	seen := make(map[string]struct{}, 3+len(t.Synonyms))
	var out []string
	appendTitle := func(title string) {
		title = strings.TrimSpace(title)
		if title == "" {
			return
		}
		if _, ok := seen[title]; ok {
			return
		}
		seen[title] = struct{}{}
		out = append(out, title)
	}
	appendTitle(t.English)
	appendTitle(t.Romaji)
	appendTitle(t.Native)
	for _, synonym := range t.Synonyms {
		appendTitle(synonym)
	}
	return out
}

// Preferred returns the best display title.
func (t Titles) Preferred() string {
	all := t.All()
	if len(all) == 0 {
		return ""
	}
	return all[0]
}

// Merge combines the receiver with fetched metadata, preferring the fetched
// title fields and keeping all known alternate titles.
func (t Titles) Merge(fetched Titles) Titles {
	out := fetched
	if strings.TrimSpace(out.English) == "" {
		out.English = t.English
	}
	if strings.TrimSpace(out.Romaji) == "" {
		out.Romaji = t.Romaji
	}
	if strings.TrimSpace(out.Native) == "" {
		out.Native = t.Native
	}

	seen := make(map[string]struct{})
	out.Synonyms = nil
	for _, title := range append(append([]string{}, t.All()...), fetched.All()...) {
		if _, ok := seen[title]; ok {
			continue
		}
		seen[title] = struct{}{}
		out.Synonyms = append(out.Synonyms, title)
	}
	return out
}

func titlesFromPrimary(title string) Titles {
	title = strings.TrimSpace(title)
	if title == "" {
		return Titles{}
	}
	return Titles{English: title}
}

// SearchResult is a JSON-backed result from `chibi media search --json`.
type SearchResult struct {
	ID     string
	Title  string
	Titles Titles
}

// ListEntry is a cached entry from `chibi ls --json`.
type ListEntry struct {
	ID       string
	Status   string
	Progress int
	Title    string
	Titles   Titles
	Format   string
	Total    int
}

// InfoResult is a JSON-backed result from `chibi media show --json`.
type InfoResult struct {
	ID     string
	Format string
	Title  string
	Titles Titles
}

type mediaNode struct {
	ID       int      `json:"id"`
	Title    Titles   `json:"title"`
	Synonyms []string `json:"synonyms"`
	Format   string   `json:"format"`
}

func (n mediaNode) titles() Titles {
	titles := n.Title
	titles.Synonyms = append([]string(nil), n.Synonyms...)
	return titles
}

type searchResponse struct {
	Page struct {
		Media []mediaNode `json:"media"`
	} `json:"Page"`
}

type listResponse struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Format   string `json:"format"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Total    int    `json:"total"`
}

type infoResponse struct {
	Media mediaNode `json:"Media"`
}

type queryResponse struct {
	Page struct {
		Media []mediaNode `json:"media"`
	} `json:"Page"`
}

// StatusResult is the local state summary from `chibi status --json`.
type StatusResult struct {
	Database       string    `json:"database"`
	LastPull       time.Time `json:"last_pull"`
	PendingChanges int       `json:"pending_changes"`
	User           string    `json:"user"`
}

// StateEntry is an entry from `chibi diff --json`.
type StateEntry struct {
	ID          int     `json:"id"`
	Title       string  `json:"title"`
	Type        string  `json:"type"`
	Format      string  `json:"format,omitempty"`
	Status      string  `json:"status"`
	Progress    int     `json:"progress"`
	Total       int     `json:"total"`
	NextEpisode int     `json:"next_episode,omitempty"`
	Score       float64 `json:"score"`
	Notes       string  `json:"notes,omitempty"`
}

// DiffEntry is one pending entry from `chibi diff --json`.
type DiffEntry struct {
	Entry             StateEntry `json:"entry"`
	Original          StateEntry `json:"original"`
	OriginalAvailable bool       `json:"original_available"`
}

// PullResult is the snapshot summary from `chibi pull --json`.
type PullResult struct {
	User       string    `json:"user"`
	AnimeCount int       `json:"anime_count"`
	MangaCount int       `json:"manga_count"`
	PulledAt   time.Time `json:"pulled_at"`
}

// PushResult is the summary from `chibi push --json`.
type PushResult struct {
	Pushed int `json:"pushed"`
}

// AuthStatusResult is the result of `chibi auth status --json`.
type AuthStatusResult struct {
	Authenticated bool `json:"authenticated"`
}

// VersionInfo is the parsed result of `chibi --version`.
type VersionInfo struct {
	Raw        string
	BinaryPath string
	Major      int
	Minor      int
	Patch      int
}

// UpdateResult describes what happened during UpdateProgress.
type UpdateResult struct {
	Staged        bool
	Pushed        bool
	SkippedPush   bool
	PendingBefore int
	PushedCount   int
	PushErr       error
}

// Client invokes a Chibi v2 CLI binary. Path may be empty to use "chibi" from
// PATH, or set to an explicit executable path.
type Client struct {
	Path string

	runMu   sync.Mutex
	cacheMu sync.Mutex
	run     func(args ...string) ([]byte, []byte, error)
	titles  map[string]Titles
}

// New returns a Client. An empty path uses the chibi executable on PATH.
func New(path string) *Client {
	return &Client{
		Path:   strings.TrimSpace(path),
		titles: make(map[string]Titles),
	}
}

// ResolveBinary returns the absolute path of the configured Chibi executable.
func (c *Client) ResolveBinary() (string, error) {
	if c.run != nil {
		if strings.TrimSpace(c.Path) != "" {
			return c.Path, nil
		}
		return "chibi", nil
	}

	candidate := strings.TrimSpace(c.Path)
	if candidate == "" {
		candidate = "chibi"
	}

	if strings.ContainsAny(candidate, `/\`) {
		abs, err := filepath.Abs(candidate)
		if err != nil {
			return "", fmt.Errorf("resolve chibi_path %q: %w", candidate, err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("chibi_path %q: %w", candidate, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("chibi_path %q is a directory", candidate)
		}
		return abs, nil
	}

	found, err := exec.LookPath(candidate)
	if err != nil {
		if strings.TrimSpace(c.Path) != "" {
			return "", fmt.Errorf("chibi_path %q not found: %w", candidate, err)
		}
		return "", fmt.Errorf("chibi not found in PATH; install Chibi v2 or set chibi_path in config.json: %w", err)
	}
	if abs, err := filepath.Abs(found); err == nil {
		return abs, nil
	}
	return found, nil
}

func (c *Client) binaryLabel() string {
	if c.run != nil {
		if strings.TrimSpace(c.Path) != "" {
			return c.Path
		}
		return "chibi"
	}
	resolved, err := c.ResolveBinary()
	if err != nil {
		return "chibi"
	}
	return resolved
}

func (c *Client) runChibi(args ...string) ([]byte, []byte, error) {
	c.runMu.Lock()
	defer c.runMu.Unlock()

	if c.run != nil {
		return c.run(args...)
	}

	bin, err := c.ResolveBinary()
	if err != nil {
		return nil, nil, err
	}

	cmd := exec.Command(bin, args...)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type cliErrorPayload struct {
	Error string `json:"error"`
}

func formatChibiError(action string, stdout, stderr []byte, err error) error {
	for _, output := range [][]byte{stderr, stdout} {
		trimmed := bytes.TrimSpace(output)
		if len(trimmed) == 0 {
			continue
		}
		var payload cliErrorPayload
		if json.Unmarshal(trimmed, &payload) == nil && strings.TrimSpace(payload.Error) != "" {
			return fmt.Errorf("%s: %w: %s", action, err, strings.TrimSpace(payload.Error))
		}
	}

	output := strings.TrimSpace(string(stderr))
	if output == "" {
		output = strings.TrimSpace(string(stdout))
	}
	if output == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w\nOutput: %s", action, err, output)
}

func decodeSearchResults(data []byte) ([]SearchResult, error) {
	var raw searchResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi media search json: %w", err)
	}

	results := make([]SearchResult, 0, len(raw.Page.Media))
	for _, item := range raw.Page.Media {
		titles := item.titles()
		results = append(results, SearchResult{
			ID:     strconv.Itoa(item.ID),
			Title:  titles.Preferred(),
			Titles: titles,
		})
	}
	return results, nil
}

func decodeListEntries(data []byte) ([]ListEntry, error) {
	var raw []listResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi ls json: %w", err)
	}

	entries := make([]ListEntry, 0, len(raw))
	for _, item := range raw {
		titles := titlesFromPrimary(item.Title)
		entries = append(entries, ListEntry{
			ID:       strconv.Itoa(item.ID),
			Status:   item.Status,
			Progress: item.Progress,
			Title:    titles.Preferred(),
			Titles:   titles,
			Format:   item.Format,
			Total:    item.Total,
		})
	}
	return entries, nil
}

func decodeInfoResult(data []byte) (*InfoResult, error) {
	var raw infoResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi media show json: %w", err)
	}

	titles := raw.Media.titles()
	return &InfoResult{
		ID:     strconv.Itoa(raw.Media.ID),
		Format: raw.Media.Format,
		Title:  titles.Preferred(),
		Titles: titles,
	}, nil
}

func decodeQueryTitles(data []byte) (map[string]Titles, error) {
	var raw queryResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi query json: %w", err)
	}
	out := make(map[string]Titles, len(raw.Page.Media))
	for _, item := range raw.Page.Media {
		out[strconv.Itoa(item.ID)] = item.titles()
	}
	return out, nil
}

func decodeStatus(data []byte) (*StatusResult, error) {
	var out StatusResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode chibi status json: %w", err)
	}
	return &out, nil
}

func decodeDiff(data []byte) ([]DiffEntry, error) {
	var out []DiffEntry
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode chibi diff json: %w", err)
	}
	return out, nil
}

func decodePullResult(data []byte) (*PullResult, error) {
	var out PullResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode chibi pull json: %w", err)
	}
	return &out, nil
}

func decodePushResult(data []byte) (*PushResult, error) {
	var out PushResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode chibi push json: %w", err)
	}
	return &out, nil
}

func decodeAuthStatus(data []byte) (*AuthStatusResult, error) {
	var out AuthStatusResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode chibi auth status json: %w", err)
	}
	return &out, nil
}

func decodeStaged(data []byte) (bool, error) {
	var out struct {
		Staged bool `json:"staged"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return false, fmt.Errorf("decode chibi update json: %w", err)
	}
	return out.Staged, nil
}

var versionPattern = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)

func parseVersion(raw string) (int, int, int, bool) {
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return 0, 0, 0, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	patch, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return major, minor, patch, true
}

// CheckVersion verifies that the configured Chibi binary is v2.x.
func (c *Client) CheckVersion() (VersionInfo, error) {
	bin := c.binaryLabel()
	if c.run == nil {
		resolved, err := c.ResolveBinary()
		if err != nil {
			return VersionInfo{}, err
		}
		bin = resolved
	}

	stdout, stderr, err := c.runChibi("--version")
	raw := strings.TrimSpace(string(stdout))
	if raw == "" {
		raw = strings.TrimSpace(string(stderr))
	}
	if err != nil {
		return VersionInfo{}, formatChibiError("chibi --version failed", stdout, stderr, err)
	}

	major, minor, patch, ok := parseVersion(raw)
	if !ok {
		return VersionInfo{}, fmt.Errorf("Chibi v2 is required; found %q at %s. Install Chibi v2 or set chibi_path in config.json", raw, bin)
	}
	info := VersionInfo{
		Raw:        raw,
		BinaryPath: bin,
		Major:      major,
		Minor:      minor,
		Patch:      patch,
	}
	if major != 2 {
		return VersionInfo{}, fmt.Errorf("Chibi v2 is required; found %s at %s. Install Chibi v2 or set chibi_path in config.json", raw, bin)
	}
	return info, nil
}

// Search runs `chibi media search "<query>" --json`.
func (c *Client) Search(query string) ([]SearchResult, error) {
	stdout, stderr, err := c.runChibi("media", "search", query, "--type", "ANIME", "--limit", "10", "--json")
	if err != nil {
		return nil, formatChibiError("chibi media search failed", stdout, stderr, err)
	}
	return decodeSearchResults(stdout)
}

// List runs `chibi ls --status all --json` and returns the user's cached anime list.
func (c *Client) List() ([]ListEntry, error) {
	return c.ListByStatus("all")
}

// ListByStatus runs `chibi ls --json` with an optional AniList status filter.
func (c *Client) ListByStatus(status string) ([]ListEntry, error) {
	status = strings.TrimSpace(status)
	if status == "" {
		status = "all"
	}
	stdout, stderr, err := c.runChibi("ls", "--type", "ANIME", "--status", status, "--json")
	if err != nil {
		return nil, formatChibiError("chibi ls failed", stdout, stderr, err)
	}
	return decodeListEntries(stdout)
}

// Info runs `chibi media show <id> --json`.
func (c *Client) Info(anilistID string) (*InfoResult, error) {
	stdout, stderr, err := c.runChibi("media", "show", anilistID, "--type", "ANIME", "--json")
	if err != nil {
		return nil, formatChibiError("chibi media show failed", stdout, stderr, err)
	}
	return decodeInfoResult(stdout)
}

const titleLookupQuery = `query ($ids: [Int]) {
  Page(perPage: 50) {
    media(id_in: $ids, type: ANIME) {
      id
      title { romaji english native }
      synonyms
    }
  }
}`

// LookupTitles fetches full title metadata for anime IDs using batched
// `chibi query` calls. Results are cached in memory for the client lifetime.
func (c *Client) LookupTitles(ids []string) (map[string]Titles, error) {
	seen := make(map[string]struct{}, len(ids))
	unique := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}

	result := make(map[string]Titles, len(unique))
	missing := make([]int, 0, len(unique))

	c.cacheMu.Lock()
	for _, id := range unique {
		if titles, ok := c.titles[id]; ok {
			result[id] = titles
		} else if n, err := strconv.Atoi(id); err == nil && n > 0 {
			missing = append(missing, n)
		}
	}
	c.cacheMu.Unlock()

	for start := 0; start < len(missing); start += 50 {
		end := start + 50
		if end > len(missing) {
			end = len(missing)
		}
		chunk := missing[start:end]
		vars, err := json.Marshal(map[string]any{"ids": chunk})
		if err != nil {
			return nil, fmt.Errorf("encode title lookup variables: %w", err)
		}
		stdout, stderr, err := c.runChibi("query", titleLookupQuery, "--vars", string(vars), "--json")
		if err != nil {
			return nil, formatChibiError("chibi title lookup failed", stdout, stderr, err)
		}
		fetched, err := decodeQueryTitles(stdout)
		if err != nil {
			return nil, err
		}
		c.cacheMu.Lock()
		for id, titles := range fetched {
			c.titles[id] = titles
		}
		c.cacheMu.Unlock()
		for _, id := range chunk {
			key := strconv.Itoa(id)
			if titles, ok := fetched[key]; ok {
				result[key] = titles
			}
		}
	}

	return result, nil
}

// Status runs `chibi status --json`.
func (c *Client) Status() (*StatusResult, error) {
	stdout, stderr, err := c.runChibi("status", "--json")
	if err != nil {
		return nil, formatChibiError("chibi status failed", stdout, stderr, err)
	}
	return decodeStatus(stdout)
}

// Diff runs `chibi diff --json`.
func (c *Client) Diff() ([]DiffEntry, error) {
	stdout, stderr, err := c.runChibi("diff", "--json")
	if err != nil {
		return nil, formatChibiError("chibi diff failed", stdout, stderr, err)
	}
	return decodeDiff(stdout)
}

// AuthStatus runs `chibi auth status --json`.
func (c *Client) AuthStatus() (*AuthStatusResult, error) {
	stdout, stderr, err := c.runChibi("auth", "status", "--json")
	if err != nil {
		return nil, formatChibiError("chibi auth status failed", stdout, stderr, err)
	}
	return decodeAuthStatus(stdout)
}

// Pull runs `chibi pull --json`.
func (c *Client) Pull() (*PullResult, error) {
	stdout, stderr, err := c.runChibi("pull", "--json")
	if err != nil {
		return nil, formatChibiError("chibi pull failed", stdout, stderr, err)
	}
	return decodePullResult(stdout)
}

// Push runs `chibi push --json`.
func (c *Client) Push() (*PushResult, error) {
	stdout, stderr, err := c.runChibi("push", "--json")
	if err != nil {
		return nil, formatChibiError("chibi push failed", stdout, stderr, err)
	}
	return decodePushResult(stdout)
}

func (c *Client) stageUpdate(anilistID string, episode int) error {
	stdout, stderr, err := c.runChibi(
		"update", anilistID,
		"--type", "ANIME",
		"--progress", strconv.Itoa(episode),
		"--json",
	)
	if err != nil {
		return formatChibiError("chibi update failed", stdout, stderr, err)
	}
	staged, err := decodeStaged(stdout)
	if err != nil {
		return err
	}
	if !staged {
		return fmt.Errorf("chibi update did not stage a change")
	}
	return nil
}

// UpdateProgress stages the absolute episode progress in Chibi. If Chibi had
// no pending changes beforehand and the staged diff contains only this update,
// it attempts one immediate push. Push failures leave the change staged in
// Chibi and are reported in UpdateResult.PushErr.
func (c *Client) UpdateProgress(anilistID, episode string) (UpdateResult, error) {
	target, err := strconv.Atoi(strings.TrimSpace(episode))
	if err != nil {
		return UpdateResult{}, fmt.Errorf("invalid episode %q: %w", episode, err)
	}

	before, err := c.Status()
	if err != nil {
		return UpdateResult{}, fmt.Errorf("inspect chibi state: %w", err)
	}

	if err := c.stageUpdate(strings.TrimSpace(anilistID), target); err != nil {
		return UpdateResult{}, err
	}

	result := UpdateResult{
		Staged:        true,
		PendingBefore: before.PendingChanges,
	}

	if before.PendingChanges > 0 {
		result.SkippedPush = true
		return result, nil
	}

	diffs, err := c.Diff()
	if err != nil {
		result.PushErr = fmt.Errorf("verify staged Chibi change: %w", err)
		return result, nil
	}
	if len(diffs) != 1 || strconv.Itoa(diffs[0].Entry.ID) != strings.TrimSpace(anilistID) || diffs[0].Entry.Progress != target {
		result.PushErr = fmt.Errorf("Chibi's pending changes include other edits; run chibi diff/push manually")
		return result, nil
	}

	pushed, err := c.Push()
	if err != nil {
		result.PushErr = err
		return result, nil
	}
	result.Pushed = true
	result.PushedCount = pushed.Pushed
	return result, nil
}
