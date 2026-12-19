//go:build !windows

package status

import (
	"fmt"
	"net"
	"os"
	"time"
)

func listenStatus(endpoint string) (net.Listener, error) {
	if err := ensureParentDir(endpoint); err != nil {
		return nil, err
	}

	if conn, err := net.DialTimeout("unix", endpoint, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("status endpoint %s is already in use", endpoint)
	}
	if err := os.Remove(endpoint); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("remove stale status socket %s: %w", endpoint, err)
	}

	listener, err := net.Listen("unix", endpoint)
	if err != nil {
		return nil, fmt.Errorf("listen on status endpoint %s: %w", endpoint, err)
	}
	if err := os.Chmod(endpoint, 0o600); err != nil {
		_ = listener.Close()
		_ = os.Remove(endpoint)
		return nil, fmt.Errorf("secure status socket %s: %w", endpoint, err)
	}
	return &unixListener{Listener: listener, path: endpoint}, nil
}

func dialStatus(endpoint string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", endpoint, timeout)
}

type unixListener struct {
	net.Listener
	path string
}

func (l *unixListener) Close() error {
	err := l.Listener.Close()
	_ = os.Remove(l.path)
	return err
}
