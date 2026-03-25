// Package ipc handles the connection and communication with mpv via its IPC socket.
package ipc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"runtime"

	"github.com/Microsoft/go-winio"
)

// MPVEvent represents an incoming event from mpv.
type MPVEvent struct {
	Event    string      `json:"event"`
	ID       int         `json:"id"`
	Name     string      `json:"name"`
	Data     interface{} `json:"data"`
	ExitCode int         `json:"exit_code"`
}

// mpvCommand is a raw command sent over the IPC wire.
type mpvCommand struct {
	Command []interface{} `json:"command"`
}

// Client is an active connection to the mpv IPC socket.
type Client struct {
	conn net.Conn
}

// socketPath returns the platform-correct mpv socket path.
func socketPath() string {
	if runtime.GOOS == "windows" {
		return `\\.\pipe\mpvsocket`
	}
	return "/tmp/mpvsocket"
}

// Connect dials the mpv IPC socket once and returns an active client on success.
func Connect() (*Client, error) {
	path := socketPath()

	var conn net.Conn
	var err error

	if runtime.GOOS == "windows" {
		conn, err = winio.DialPipe(path, nil)
	} else {
		conn, err = net.Dial("unix", path)
	}
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn}, nil
}

// ObserveProperties tells mpv to push events whenever filename or percent-pos changes.
func (c *Client) ObserveProperties() error {
	cmds := []mpvCommand{
		{Command: []interface{}{"observe_property", 1, "filename"}},
		{Command: []interface{}{"observe_property", 2, "percent-pos"}},
	}
	for _, cmd := range cmds {
		if err := c.send(cmd); err != nil {
			return fmt.Errorf("observe_property: %w", err)
		}
	}
	return nil
}

// Listen reads the mpv event stream and forwards decoded events to the returned
// channel. The goroutine terminates (closing the channel) when the connection
// is closed or an irrecoverable error occurs.
func (c *Client) Listen() <-chan MPVEvent {
	ch := make(chan MPVEvent, 32)
	go func() {
		defer close(ch)
		scanner := bufio.NewScanner(c.conn)
		for scanner.Scan() {
			line := scanner.Bytes()
			var ev MPVEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				// Skip malformed lines (ACK responses etc.)
				continue
			}
			ch <- ev
		}
		if err := scanner.Err(); err != nil && err != io.EOF {
			fmt.Printf("[balls/ipc] Read error: %v\n", err)
		}
	}()
	return ch
}

// Close shuts down the IPC connection.
func (c *Client) Close() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

// send serialises a command to JSON and writes it to the socket.
func (c *Client) send(cmd mpvCommand) error {
	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = c.conn.Write(data)
	return err
}
