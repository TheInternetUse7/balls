//go:build !windows

package ipc

import "net"

func dialMPV() (net.Conn, error) {
	return net.Dial("unix", "/tmp/mpvsocket")
}
