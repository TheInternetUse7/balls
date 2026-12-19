//go:build windows

package status

import (
	"fmt"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

func listenStatus(endpoint string) (net.Listener, error) {
	listener, err := winio.ListenPipe(endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("listen on status endpoint %s (another BALLS instance may already be running): %w", endpoint, err)
	}
	return listener, nil
}

func dialStatus(endpoint string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(endpoint, &timeout)
}
