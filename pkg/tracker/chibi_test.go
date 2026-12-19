package tracker

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newFakeClient(t *testing.T, handler func(args []string) (string, string, error)) *Client {
	t.Helper()
	client := New("chibi")
	client.run = func(args ...string) ([]byte, []byte, error) {
		stdout, stderr, err := handler(args)
		return []byte(stdout), []byte(stderr), err
	}
	return client
}

func TestDecodeSearchResults(t *testing.T) {
	results, err := decodeSearchResults([]byte(`{
  "Page": {
    "media": [
      {
        "id": 1,
        "format": "TV",
        "synonyms": ["Cowboy Bebop"],
        "title": {
          "romaji": "Cowboy Bebop",
          "english": "Cowboy Bebop",
          "native": "カウボーイビバップ"
        }
      }
    ]
  }
}`))
	if err != nil {
		t.Fatalf("decodeSearchResults() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].ID != "1" {
		t.Fatalf("results[0].ID = %q, want %q", results[0].ID, "1")
	}
	if results[0].Title != "Cowboy Bebop" {
		t.Fatalf("results[0].Title = %q, want %q", results[0].Title, "Cowboy Bebop")
	}
	if len(results[0].Titles.All()) != 2 {
		t.Fatalf("len(results[0].Titles.All()) = %d, want 2 unique titles", len(results[0].Titles.All()))
	}
}

func TestDecodeListEntries(t *testing.T) {
	entries, err := decodeListEntries([]byte(`[
  {
    "id": 20,
    "title": "Naruto",
    "type": "ANIME",
    "format": "TV",
    "status": "CURRENT",
    "progress": 198,
    "total": 220,
    "score": 0
  }
]`))
	if err != nil {
		t.Fatalf("decodeListEntries() error = %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	if entries[0].ID != "20" {
		t.Fatalf("entries[0].ID = %q, want %q", entries[0].ID, "20")
	}
	if entries[0].Status != "CURRENT" {
		t.Fatalf("entries[0].Status = %q, want %q", entries[0].Status, "CURRENT")
	}
	if entries[0].Progress != 198 {
		t.Fatalf("entries[0].Progress = %d, want %d", entries[0].Progress, 198)
	}
	if entries[0].Title != "Naruto" {
		t.Fatalf("entries[0].Title = %q, want %q", entries[0].Title, "Naruto")
	}
	if entries[0].Format != "TV" || entries[0].Total != 220 {
		t.Fatalf("entries[0] = %+v, want format TV and total 220", entries[0])
	}
	if got := entries[0].Titles.All(); len(got) != 1 || got[0] != "Naruto" {
		t.Fatalf("Titles.All() = %v, want [Naruto]", got)
	}
}

func TestDecodeInfoResult(t *testing.T) {
	info, err := decodeInfoResult([]byte(`{
  "Media": {
    "id": 1,
    "format": "TV",
    "synonyms": ["Bebop"],
    "title": {
      "romaji": "Cowboy Bebop",
      "english": "Cowboy Bebop",
      "native": "カウボーイビバップ"
    }
  }
}`))
	if err != nil {
		t.Fatalf("decodeInfoResult() error = %v", err)
	}
	if info.ID != "1" {
		t.Fatalf("info.ID = %q, want %q", info.ID, "1")
	}
	if info.Format != "TV" {
		t.Fatalf("info.Format = %q, want %q", info.Format, "TV")
	}
	if info.Title != "Cowboy Bebop" {
		t.Fatalf("info.Title = %q, want %q", info.Title, "Cowboy Bebop")
	}
	if len(info.Titles.All()) != 3 {
		t.Fatalf("len(info.Titles.All()) = %d, want 3", len(info.Titles.All()))
	}
}

func TestResolveBinaryUsesConfiguredPath(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "chibi-custom.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o755); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	client := New(exe)
	got, err := client.ResolveBinary()
	if err != nil {
		t.Fatalf("ResolveBinary() error = %v", err)
	}
	want, err := filepath.Abs(exe)
	if err != nil {
		t.Fatalf("Abs() error = %v", err)
	}
	if got != want {
		t.Fatalf("ResolveBinary() = %q, want %q", got, want)
	}
}

func TestResolveBinaryRejectsMissingConfiguredPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "chibi.exe")
	client := New(missing)
	if _, err := client.ResolveBinary(); err == nil || !strings.Contains(err.Error(), "chibi_path") {
		t.Fatalf("ResolveBinary() error = %v, want chibi_path error", err)
	}
}

func TestResolveBinaryUsesPathCandidateWhenUnset(t *testing.T) {
	dir := t.TempDir()
	name := "chibi"
	if runtime.GOOS == "windows" {
		name = "chibi.exe"
	}
	exe := filepath.Join(dir, name)
	if err := os.WriteFile(exe, []byte("stub"), 0o755); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	client := New("")
	got, err := client.ResolveBinary()
	if err != nil {
		t.Fatalf("ResolveBinary() error = %v", err)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(exe)) {
		t.Fatalf("ResolveBinary() = %q, want %q", got, exe)
	}
}

func TestCheckVersionRequiresV2(t *testing.T) {
	v2 := newFakeClient(t, func(args []string) (string, string, error) {
		return "v2.0.1\n", "", nil
	})
	info, err := v2.CheckVersion()
	if err != nil {
		t.Fatalf("CheckVersion() error = %v", err)
	}
	if info.Major != 2 || info.Minor != 0 || info.Patch != 1 || info.Raw != "v2.0.1" {
		t.Fatalf("CheckVersion() = %+v, want v2.0.1", info)
	}

	v1 := newFakeClient(t, func(args []string) (string, string, error) {
		return "chibi version develop\n", "", nil
	})
	if _, err := v1.CheckVersion(); err == nil || !strings.Contains(err.Error(), "Chibi v2 is required") {
		t.Fatalf("CheckVersion() v1 error = %v, want v2-required message", err)
	}

	v3 := newFakeClient(t, func(args []string) (string, string, error) {
		return "v3.0.0\n", "", nil
	})
	if _, err := v3.CheckVersion(); err == nil || !strings.Contains(err.Error(), "Chibi v2 is required") {
		t.Fatalf("CheckVersion() v3 error = %v, want v2-required message", err)
	}
}

func TestFormatChibiErrorExtractsJSONError(t *testing.T) {
	err := formatChibiError(
		"chibi push failed",
		nil,
		[]byte("{\n  \"error\": \"authentication required: run chibi auth login\"\n}\n"),
		errors.New("exit status 1"),
	)
	if !strings.Contains(err.Error(), "chibi push failed") || !strings.Contains(err.Error(), "authentication required: run chibi auth login") {
		t.Fatalf("formatChibiError() = %v, want action and inner error", err)
	}
}

func TestLookupTitlesBatchesAndCaches(t *testing.T) {
	var calls int
	client := newFakeClient(t, func(args []string) (string, string, error) {
		calls++
		if len(args) == 0 || args[0] != "query" {
			t.Fatalf("unexpected args = %v", args)
		}
		var vars struct {
			IDs []int `json:"ids"`
		}
		if err := json.Unmarshal([]byte(args[3]), &vars); err != nil {
			t.Fatalf("decode vars %q: %v", args[3], err)
		}
		if len(vars.IDs) != 2 || vars.IDs[0] != 1 || vars.IDs[1] != 20 {
			t.Fatalf("vars ids = %v, want [1 20]", vars.IDs)
		}
		return `{
  "Page": {
    "media": [
      {"id": 1, "title": {"romaji": "Cowboy Bebop", "english": "Cowboy Bebop", "native": "カウボーイビバップ"}, "synonyms": ["Bebop"]},
      {"id": 20, "title": {"romaji": "NARUTO", "english": "Naruto", "native": "NARUTO -ナルト-"}, "synonyms": []}
    ]
  }
}`, "", nil
	})

	got, err := client.LookupTitles([]string{"1", "20", "1"})
	if err != nil {
		t.Fatalf("LookupTitles() error = %v", err)
	}
	if len(got) != 2 || got["1"].Romaji != "Cowboy Bebop" || got["20"].English != "Naruto" {
		t.Fatalf("LookupTitles() = %+v", got)
	}
	if len(got["1"].Synonyms) != 1 || got["1"].Synonyms[0] != "Bebop" {
		t.Fatalf("synonyms = %v, want [Bebop]", got["1"].Synonyms)
	}

	if _, err := client.LookupTitles([]string{"1", "20"}); err != nil {
		t.Fatalf("LookupTitles(cached) error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("query calls = %d, want 1 cached call", calls)
	}
}

func TestListUsesAllStatusesAndAnimeType(t *testing.T) {
	var gotArgs []string
	client := newFakeClient(t, func(args []string) (string, string, error) {
		gotArgs = append([]string(nil), args...)
		return `[]`, "", nil
	})
	if _, err := client.List(); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	joined := strings.Join(gotArgs, " ")
	for _, want := range []string{"ls", "--type ANIME", "--status all", "--json"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("List() args = %v, want %q", gotArgs, want)
		}
	}
}

func TestUpdateProgressHappyPath(t *testing.T) {
	var calls []string
	client := newFakeClient(t, func(args []string) (string, string, error) {
		calls = append(calls, args[0])
		switch args[0] {
		case "status":
			return `{"database":"state.db","last_pull":"2026-12-19T10:00:00Z","pending_changes":0,"user":"tester"}`, "", nil
		case "update":
			return `{"staged":true,"entry":{"id":1,"status":"CURRENT","progress":6}}`, "", nil
		case "diff":
			return `[{"entry":{"id":1,"type":"ANIME","status":"CURRENT","progress":6},"original":{"id":1,"type":"ANIME","status":"CURRENT","progress":5},"original_available":true}]`, "", nil
		case "push":
			return `{"pushed":1}`, "", nil
		default:
			t.Fatalf("unexpected command = %v", args)
			return "", "", nil
		}
	})

	result, err := client.UpdateProgress("1", "06")
	if err != nil {
		t.Fatalf("UpdateProgress() error = %v", err)
	}
	if !result.Staged || !result.Pushed || result.PushedCount != 1 || result.PushErr != nil {
		t.Fatalf("UpdateProgress() = %+v, want staged and pushed", result)
	}
	if got := strings.Join(calls, ","); got != "status,update,diff,push" {
		t.Fatalf("command order = %s, want status,update,diff,push", got)
	}
}

func TestUpdateProgressSkipsPushWhenQueueAlreadyDirty(t *testing.T) {
	var calls []string
	client := newFakeClient(t, func(args []string) (string, string, error) {
		calls = append(calls, args[0])
		switch args[0] {
		case "status":
			return `{"pending_changes":2}`, "", nil
		case "update":
			return `{"staged":true}`, "", nil
		default:
			t.Fatalf("unexpected command = %v", args)
			return "", "", nil
		}
	})

	result, err := client.UpdateProgress("1", "6")
	if err != nil {
		t.Fatalf("UpdateProgress() error = %v", err)
	}
	if !result.Staged || result.Pushed || !result.SkippedPush || result.PendingBefore != 2 {
		t.Fatalf("UpdateProgress() = %+v, want staged without push", result)
	}
	if got := strings.Join(calls, ","); got != "status,update" {
		t.Fatalf("commands = %s, want status,update", got)
	}
}

func TestUpdateProgressSkipsPushWhenDiffHasOtherEdits(t *testing.T) {
	var pushed bool
	client := newFakeClient(t, func(args []string) (string, string, error) {
		switch args[0] {
		case "status":
			return `{"pending_changes":0}`, "", nil
		case "update":
			return `{"staged":true}`, "", nil
		case "diff":
			return `[
  {"entry":{"id":1,"type":"ANIME","status":"CURRENT","progress":6}},
  {"entry":{"id":2,"type":"ANIME","status":"CURRENT","progress":2}}
]`, "", nil
		case "push":
			pushed = true
			return `{"pushed":2}`, "", nil
		default:
			t.Fatalf("unexpected command = %v", args)
			return "", "", nil
		}
	})

	result, err := client.UpdateProgress("1", "6")
	if err != nil {
		t.Fatalf("UpdateProgress() error = %v", err)
	}
	if !result.Staged || result.Pushed || result.PushErr == nil {
		t.Fatalf("UpdateProgress() = %+v, want staged with verification error", result)
	}
	if pushed {
		t.Fatal("push was called despite unrelated pending edits")
	}
}

func TestUpdateProgressLeavesStagedPushFailure(t *testing.T) {
	client := newFakeClient(t, func(args []string) (string, string, error) {
		switch args[0] {
		case "status":
			return `{"pending_changes":0}`, "", nil
		case "update":
			return `{"staged":true}`, "", nil
		case "diff":
			return `[{"entry":{"id":1,"type":"ANIME","status":"CURRENT","progress":6}}]`, "", nil
		case "push":
			return "", `{"error":"authentication required: run chibi auth login"}`, errors.New("exit status 1")
		default:
			t.Fatalf("unexpected command = %v", args)
			return "", "", nil
		}
	})

	result, err := client.UpdateProgress("1", "6")
	if err != nil {
		t.Fatalf("UpdateProgress() error = %v, want staged result", err)
	}
	if !result.Staged || result.Pushed || result.PushErr == nil {
		t.Fatalf("UpdateProgress() = %+v, want staged with push error", result)
	}
	if !strings.Contains(result.PushErr.Error(), "authentication required") {
		t.Fatalf("PushErr = %v, want auth message", result.PushErr)
	}
}

func TestUpdateProgressRejectsInvalidEpisodeBeforeChibi(t *testing.T) {
	client := newFakeClient(t, func(args []string) (string, string, error) {
		t.Fatalf("unexpected chibi invocation = %v", args)
		return "", "", nil
	})
	if _, err := client.UpdateProgress("1", "abc"); err == nil {
		t.Fatal("UpdateProgress() error = nil, want invalid episode error")
	}
}
