package status

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var testEndpointSeq atomic.Int64

func testEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\balls-status-test-%d-%d`, os.Getpid(), testEndpointSeq.Add(1))
	}
	return filepath.Join(t.TempDir(), "status.sock")
}

func TestServeAtAndQueryLiveSnapshot(t *testing.T) {
	endpoint := testEndpoint(t)

	var mu sync.Mutex
	current := Snapshot{
		PID:              1234,
		Phase:            PhaseReady,
		Message:          "Ready to update AniList.",
		CurrentFile:      "Cowboy Bebop - 01.mkv",
		AnimeTitle:       "Cowboy Bebop",
		Episode:          "01",
		PlaybackPercent:  42.5,
		PercentThreshold: 85.0,
		AniListID:        "1",
		Source:           "cache",
	}
	server, err := ServeAt(endpoint, func() Snapshot {
		mu.Lock()
		defer mu.Unlock()
		return current
	})
	if err != nil {
		t.Fatalf("ServeAt() error = %v", err)
	}
	defer server.Close()

	if server.Endpoint() != endpoint {
		t.Fatalf("Endpoint() = %q, want %q", server.Endpoint(), endpoint)
	}

	got, err := QueryAt(endpoint, time.Second)
	if err != nil {
		t.Fatalf("QueryAt() error = %v", err)
	}
	if got.PID != 1234 || got.Phase != PhaseReady || got.AniListID != "1" || got.PlaybackPercent != 42.5 {
		t.Fatalf("QueryAt() = %+v, want live snapshot", got)
	}

	mu.Lock()
	current.Phase = PhaseUpdated
	current.Message = "AniList updated."
	current.LastError = "push failed"
	mu.Unlock()

	got, err = QueryAt(endpoint, time.Second)
	if err != nil {
		t.Fatalf("QueryAt(updated) error = %v", err)
	}
	if got.Phase != PhaseUpdated || got.Message != "AniList updated." || got.LastError != "push failed" {
		t.Fatalf("QueryAt(updated) = %+v, want updated snapshot", got)
	}
}

func TestServeAtRejectsActiveEndpoint(t *testing.T) {
	endpoint := testEndpoint(t)
	server, err := ServeAt(endpoint, func() Snapshot { return Snapshot{PID: 1, Phase: PhaseStarting} })
	if err != nil {
		t.Fatalf("ServeAt() error = %v", err)
	}
	defer server.Close()

	if _, err := ServeAt(endpoint, func() Snapshot { return Snapshot{PID: 2} }); err == nil {
		t.Fatal("second ServeAt() error = nil, want endpoint-in-use error")
	}
}

func TestServerCloseReleasesEndpoint(t *testing.T) {
	endpoint := testEndpoint(t)
	server, err := ServeAt(endpoint, func() Snapshot { return Snapshot{PID: 1, Phase: PhaseStarting} })
	if err != nil {
		t.Fatalf("ServeAt() error = %v", err)
	}

	server.Close()
	server.Close() // idempotent

	if _, err := QueryAt(endpoint, 300*time.Millisecond); err == nil {
		t.Fatal("QueryAt() after Close error = nil, want unavailable endpoint")
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(endpoint); !os.IsNotExist(err) {
			t.Fatalf("socket still exists after Close, stat error = %v", err)
		}
	}
}

func TestQueryAtUnavailableEndpoint(t *testing.T) {
	if _, err := QueryAt(testEndpoint(t), 200*time.Millisecond); err == nil {
		t.Fatal("QueryAt() error = nil, want unavailable endpoint error")
	}
}

func TestEndpointForIsStableAndUserScoped(t *testing.T) {
	pipeA := endpointFor("windows", `C:\Users\alice\AppData\Roaming\balls`)
	pipeA2 := endpointFor("windows", `C:\Users\alice\AppData\Roaming\balls`)
	pipeB := endpointFor("windows", `C:\Users\bob\AppData\Roaming\balls`)
	if pipeA != pipeA2 {
		t.Fatalf("windows endpoint not stable: %q != %q", pipeA, pipeA2)
	}
	if pipeA == pipeB {
		t.Fatalf("windows endpoints for different users collide: %q", pipeA)
	}
	if !strings.HasPrefix(pipeA, `\\.\pipe\balls-status-`) {
		t.Fatalf("windows endpoint = %q, want named pipe", pipeA)
	}

	sockA := endpointFor("linux", "/home/alice/.config/balls")
	sockB := endpointFor("linux", "/home/bob/.config/balls")
	if sockA == sockB || !strings.HasSuffix(sockA, "status.sock") {
		t.Fatalf("unix endpoints = %q, %q, want distinct status.sock paths", sockA, sockB)
	}
}
