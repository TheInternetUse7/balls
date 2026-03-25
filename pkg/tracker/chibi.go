// Package tracker wraps the `chibi` CLI's JSON mode to search for anime on
// AniList, inspect media metadata, fetch the user's watching list, and update
// watch progress.
package tracker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Titles is the set of AniList titles returned by chibi.
type Titles struct {
	Romaji  string `json:"romaji"`
	English string `json:"english"`
	Native  string `json:"native"`
}

// All returns all non-empty titles without duplicates.
func (t Titles) All() []string {
	seen := make(map[string]struct{}, 3)
	var out []string
	for _, title := range []string{t.English, t.Romaji, t.Native} {
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		if _, ok := seen[title]; ok {
			continue
		}
		seen[title] = struct{}{}
		out = append(out, title)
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

// SearchResult is a JSON-backed result from `chibi search -j`.
type SearchResult struct {
	ID     string
	Title  string
	Titles Titles
}

// ListEntry is a JSON-backed entry from `chibi list -j`.
type ListEntry struct {
	ID       string
	Status   string
	Progress int
	Title    string
	Titles   Titles
}

// InfoResult is a JSON-backed result from `chibi info -j`.
type InfoResult struct {
	ID     string
	Format string
	Title  string
	Titles Titles
}

type searchResponse struct {
	ID     int    `json:"id"`
	Titles Titles `json:"titles"`
}

type listResponse struct {
	ID       int    `json:"id"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Titles   Titles `json:"titles"`
}

type infoResponse struct {
	ID     int    `json:"id"`
	Format string `json:"format"`
	Titles Titles `json:"titles"`
}

const aniListProbeAddress = "graphql.anilist.co:443"

func runChibi(args ...string) ([]byte, []byte, error) {
	cmd := exec.Command("chibi", args...)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func formatChibiError(action string, stdout, stderr []byte, err error) error {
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
	var raw []searchResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi search json: %w", err)
	}

	results := make([]SearchResult, 0, len(raw))
	for _, item := range raw {
		results = append(results, SearchResult{
			ID:     strconv.Itoa(item.ID),
			Title:  item.Titles.Preferred(),
			Titles: item.Titles,
		})
	}
	return results, nil
}

func decodeListEntries(data []byte) ([]ListEntry, error) {
	var raw []listResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi list json: %w", err)
	}

	entries := make([]ListEntry, 0, len(raw))
	for _, item := range raw {
		entries = append(entries, ListEntry{
			ID:       strconv.Itoa(item.ID),
			Status:   item.Status,
			Progress: item.Progress,
			Title:    item.Titles.Preferred(),
			Titles:   item.Titles,
		})
	}
	return entries, nil
}

func decodeInfoResult(data []byte) (*InfoResult, error) {
	var raw infoResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode chibi info json: %w", err)
	}

	return &InfoResult{
		ID:     strconv.Itoa(raw.ID),
		Format: raw.Format,
		Title:  raw.Titles.Preferred(),
		Titles: raw.Titles,
	}, nil
}

// Search runs `chibi search "<query>" -j` and returns all parsed results.
func Search(query string) ([]SearchResult, error) {
	stdout, stderr, err := runChibi("search", query, "-j")
	if err != nil {
		return nil, formatChibiError("chibi search failed", stdout, stderr, err)
	}
	return decodeSearchResults(stdout)
}

// List runs `chibi list -j` and returns the user's current anime list.
func List() ([]ListEntry, error) {
	return ListByStatus("")
}

// ListByStatus runs `chibi list -j` with an optional AniList status filter.
func ListByStatus(status string) ([]ListEntry, error) {
	args := []string{"list", "-j"}
	if strings.TrimSpace(status) != "" {
		args = append(args, "--status", status)
	}

	stdout, stderr, err := runChibi(args...)
	if err != nil {
		return nil, formatChibiError("chibi list failed", stdout, stderr, err)
	}
	return decodeListEntries(stdout)
}

// Info runs `chibi info <id> -j` and returns metadata for a media entry.
func Info(anilistID string) (*InfoResult, error) {
	stdout, stderr, err := runChibi("info", anilistID, "-j")
	if err != nil {
		return nil, formatChibiError("chibi info failed", stdout, stderr, err)
	}
	return decodeInfoResult(stdout)
}

// Update runs `chibi update <id> --progress <episode> -j` to mark the episode
// as watched on AniList.
func Update(anilistID, episode string) error {
	stdout, stderr, err := runChibi("update", anilistID, "--progress", episode, "-j")
	if err != nil {
		return formatChibiError("chibi update failed", stdout, stderr, err)
	}
	fmt.Printf("[balls/tracker] AniList updated — ID: %s  Episode: %s\n", anilistID, episode)
	return nil
}

// ProbeAniList performs a small transport-level reachability check against AniList.
func ProbeAniList(timeout time.Duration) error {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.Dial("tcp", aniListProbeAddress)
	if err != nil {
		return fmt.Errorf("probe AniList reachability: %w", err)
	}
	return conn.Close()
}
