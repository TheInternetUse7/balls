// Package status serves the watcher's live runtime snapshot over a local IPC
// endpoint (named pipe on Windows, Unix socket elsewhere).
package status

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"balls/pkg/config"
)

// DefaultQueryTimeout is the default timeout for a status IPC query.
const DefaultQueryTimeout = 2 * time.Second

const serverWriteTimeout = time.Second

// Phase is the current watcher lifecycle state.
type Phase string

const (
	PhaseStarting      Phase = "starting"
	PhaseWaitingForMPV Phase = "waiting_for_mpv"
	PhaseWatching      Phase = "watching"
	PhaseResolving     Phase = "resolving"
	PhaseReady         Phase = "ready"
	PhaseStaged        Phase = "staged"
	PhaseUpdated       Phase = "updated"
	PhaseError         Phase = "error"
)

// Snapshot is the live watcher status returned by the status endpoint.
type Snapshot struct {
	PID              int     `json:"pid"`
	Phase            Phase   `json:"phase"`
	Message          string  `json:"message"`
	CurrentFile      string  `json:"current_file"`
	AnimeTitle       string  `json:"anime_title"`
	Episode          string  `json:"episode"`
	PlaybackPercent  float64 `json:"playback_percent"`
	PercentThreshold float64 `json:"percent_threshold"`
	AniListID        string  `json:"anilist_id"`
	Source           string  `json:"source"`
	LastError        string  `json:"last_error"`
}

// Endpoint returns the user-scoped local IPC endpoint for the watcher status.
func Endpoint() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return endpointFor(runtime.GOOS, dir), nil
}

func endpointFor(goos, configDir string) string {
	if goos == "windows" {
		sum := sha256.Sum256([]byte(configDir))
		id := hex.EncodeToString(sum[:8])
		return `\\.\pipe\balls-status-` + id
	}
	return filepath.Join(configDir, "status.sock")
}

// Provider returns the current watcher snapshot.
type Provider func() Snapshot

// Server serves status snapshots to local clients.
type Server struct {
	endpoint  string
	listener  net.Listener
	provider  Provider
	closed    chan struct{}
	closeOnce sync.Once
}

// Serve starts a status server on the default endpoint for the current user.
func Serve(provider Provider) (*Server, error) {
	endpoint, err := Endpoint()
	if err != nil {
		return nil, err
	}
	return ServeAt(endpoint, provider)
}

// ServeAt starts a status server on a specific endpoint. Intended for tests.
func ServeAt(endpoint string, provider Provider) (*Server, error) {
	if provider == nil {
		return nil, fmt.Errorf("status provider is required")
	}
	listener, err := listenStatus(endpoint)
	if err != nil {
		return nil, err
	}
	s := &Server{
		endpoint: endpoint,
		listener: listener,
		provider: provider,
		closed:   make(chan struct{}),
	}
	go s.acceptLoop()
	return s, nil
}

// Endpoint returns the endpoint the server is listening on.
func (s *Server) Endpoint() string {
	return s.endpoint
}

// Close stops the server and releases its endpoint.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		_ = s.listener.Close()
		<-s.closed
	})
}

func (s *Server) acceptLoop() {
	defer close(s.closed)
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(serverWriteTimeout))
	_ = json.NewEncoder(conn).Encode(s.provider())
}

// Client queries a watcher status endpoint.
type Client struct {
	Endpoint string
	Timeout  time.Duration
}

// NewClient returns a client for the default endpoint for the current user.
func NewClient() (*Client, error) {
	endpoint, err := Endpoint()
	if err != nil {
		return nil, err
	}
	return &Client{Endpoint: endpoint, Timeout: DefaultQueryTimeout}, nil
}

// Query fetches the current watcher snapshot.
func (c *Client) Query() (*Snapshot, error) {
	return QueryAt(c.Endpoint, c.Timeout)
}

// QueryAt fetches the current watcher snapshot from a specific endpoint.
func QueryAt(endpoint string, timeout time.Duration) (*Snapshot, error) {
	if timeout <= 0 {
		timeout = DefaultQueryTimeout
	}
	conn, err := dialStatus(endpoint, timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	var snap Snapshot
	if err := json.NewDecoder(conn).Decode(&snap); err != nil {
		return nil, fmt.Errorf("decode watcher status: %w", err)
	}
	return &snap, nil
}

func ensureParentDir(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create status endpoint dir: %w", err)
	}
	return nil
}
