package main

import (
	"strings"
	"testing"
	"time"

	servicepkg "balls/pkg/service"
	statuspkg "balls/pkg/status"
)

func TestRenderServiceStatusRunningAndUnavailable(t *testing.T) {
	running := renderServiceStatus(servicepkg.Status{
		Supported:      true,
		Manager:        "systemd_user",
		Name:           servicepkg.UnitName,
		Installed:      true,
		Running:        true,
		ExecutablePath: "/tmp/balls",
		LogPath:        "/tmp/daemon.log",
	})
	if !strings.Contains(running, "systemd_user (running)") || !strings.Contains(running, "Installed: yes") {
		t.Fatalf("renderServiceStatus(running) = %q", running)
	}

	unavailable := renderServiceStatus(servicepkg.Status{
		Supported: false,
		Manager:   "systemd_user",
		LogPath:   "/tmp/daemon.log",
		Detail:    "systemctl --user is unavailable",
	})
	if !strings.Contains(unavailable, "(unavailable)") || !strings.Contains(unavailable, "Detail   : systemctl --user is unavailable") {
		t.Fatalf("renderServiceStatus(unavailable) = %q", unavailable)
	}
}

func TestRenderFullStatusIncludesServiceAndWatcherSections(t *testing.T) {
	now := time.Date(2026, 3, 25, 10, 0, 15, 0, time.UTC)
	out := renderFullStatus(servicepkg.Status{
		Supported: true,
		Manager:   "scheduled_task",
		Name:      servicepkg.TaskName,
		Installed: true,
		Running:   false,
	}, &statuspkg.Snapshot{
		Phase:            statuspkg.PhaseReady,
		Message:          "Ready to update AniList.",
		UpdatedAt:        now.Add(-5 * time.Second),
		PercentThreshold: 85,
	}, now)

	if !strings.Contains(out, "[balls] service: scheduled_task (stopped)") {
		t.Fatalf("renderFullStatus() missing service section:\n%s", out)
	}
	if !strings.Contains(out, "[balls] status: ready") {
		t.Fatalf("renderFullStatus() missing watcher section:\n%s", out)
	}
}
