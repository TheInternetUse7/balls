package main

import (
	"fmt"
	"strings"
	"time"

	servicepkg "balls/pkg/service"
	statuspkg "balls/pkg/status"
)

func renderServiceStatus(status servicepkg.Status) string {
	var b strings.Builder

	fmt.Fprintf(&b, "[balls] service: %s (%s)\n", status.Manager, status.State())
	if status.Name != "" {
		fmt.Fprintf(&b, "        Name     : %s\n", status.Name)
	}
	fmt.Fprintf(&b, "        Installed: %s\n", yesNo(status.Installed))
	fmt.Fprintf(&b, "        Running  : %s\n", yesNo(status.Running))
	if status.ExecutablePath != "" {
		fmt.Fprintf(&b, "        Exec     : %s\n", status.ExecutablePath)
	}
	if status.LogPath != "" {
		fmt.Fprintf(&b, "        Logs     : %s\n", status.LogPath)
	}
	if status.Detail != "" {
		fmt.Fprintf(&b, "        Detail   : %s\n", status.Detail)
	}
	return b.String()
}

func renderFullStatus(serviceStatus servicepkg.Status, snap *statuspkg.Snapshot, now time.Time) string {
	var b strings.Builder
	b.WriteString(renderServiceStatus(serviceStatus))
	b.WriteString("\n")
	if snap == nil {
		b.WriteString(renderMissingStatus())
		return b.String()
	}
	b.WriteString(renderSnapshotStatus(snap, now))
	return b.String()
}

func yesNo(ok bool) string {
	if ok {
		return "yes"
	}
	return "no"
}
