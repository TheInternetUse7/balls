//go:build windows

package ipc

import (
	"net"

	"github.com/Microsoft/go-winio"
)

func dialMPV() (net.Conn, error) {
	return winio.DialPipe(`\\.\pipe\mpvsocket`, nil)
}
