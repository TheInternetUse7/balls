//go:build !windows

package status

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServeAtReplacesStaleUnixSocket(t *testing.T) {
	endpoint := filepath.Join(t.TempDir(), "status.sock")
	listener, err := net.Listen("unix", endpoint)
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := os.Stat(endpoint); err != nil {
		t.Fatalf("stale socket was not left behind: %v", err)
	}

	server, err := ServeAt(endpoint, func() Snapshot { return Snapshot{PID: 7, Phase: PhaseWatching} })
	if err != nil {
		t.Fatalf("ServeAt() over stale socket error = %v", err)
	}
	defer server.Close()

	info, err := os.Stat(endpoint)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %o, want 600", info.Mode().Perm())
	}

	got, err := QueryAt(endpoint, time.Second)
	if err != nil {
		t.Fatalf("QueryAt() error = %v", err)
	}
	if got.PID != 7 || got.Phase != PhaseWatching {
		t.Fatalf("QueryAt() = %+v, want PID 7 watching", got)
	}
}
