package main

import (
	"testing"

	servicepkg "balls/pkg/service"
)

type fakeServiceManager struct {
	actions []string
	status  servicepkg.Status
	errs    map[string]error
}

func (m *fakeServiceManager) Name() string { return m.status.Name }

func (m *fakeServiceManager) Install() error   { return m.record("install") }
func (m *fakeServiceManager) Uninstall() error { return m.record("uninstall") }
func (m *fakeServiceManager) Start() error     { return m.record("start") }
func (m *fakeServiceManager) Stop() error      { return m.record("stop") }
func (m *fakeServiceManager) Restart() error   { return m.record("restart") }
func (m *fakeServiceManager) Status() servicepkg.Status {
	m.actions = append(m.actions, "status")
	return m.status
}

func (m *fakeServiceManager) record(action string) error {
	m.actions = append(m.actions, action)
	if m.errs != nil {
		if err, ok := m.errs[action]; ok {
			return err
		}
	}
	return nil
}

func TestParseCommandRoutesForegroundAndServiceCommands(t *testing.T) {
	tests := []struct {
		args     []string
		wantName string
		wantArgs []string
	}{
		{args: []string{"start"}, wantName: "start"},
		{args: []string{"status"}, wantName: "status"},
		{args: []string{"test", "Cowboy Bebop - 01.mkv"}, wantName: "test", wantArgs: []string{"Cowboy Bebop - 01.mkv"}},
		{args: []string{"service", "status"}, wantName: "service", wantArgs: []string{"status"}},
	}

	for _, tt := range tests {
		got, err := parseCommand(tt.args)
		if err != nil {
			t.Fatalf("parseCommand(%v) error = %v", tt.args, err)
		}
		if got.name != tt.wantName {
			t.Fatalf("parseCommand(%v).name = %q, want %q", tt.args, got.name, tt.wantName)
		}
		if len(got.args) != len(tt.wantArgs) {
			t.Fatalf("parseCommand(%v).args = %v, want %v", tt.args, got.args, tt.wantArgs)
		}
	}
}

func TestVersionRequestAndLine(t *testing.T) {
	for _, arg := range []string{"version", "--version", "-v"} {
		if !isVersionRequest([]string{arg}) {
			t.Fatalf("isVersionRequest([%q]) = false, want true", arg)
		}
	}
	if isVersionRequest([]string{"--version", "extra"}) {
		t.Fatal("isVersionRequest with extra argument = true, want false")
	}

	original := version
	version = "v1.2.3"
	defer func() { version = original }()
	if got := versionLine(); got != "balls v1.2.3" {
		t.Fatalf("versionLine() = %q, want %q", got, "balls v1.2.3")
	}
}

func TestParseCommandRejectsMissingSubcommandArgs(t *testing.T) {
	for _, args := range [][]string{{}, {"test"}, {"service"}} {
		if _, err := parseCommand(args); err == nil {
			t.Fatalf("parseCommand(%v) error = nil, want error", args)
		}
	}
}

func TestHandleServiceActionDispatchesAndRendersStatus(t *testing.T) {
	manager := &fakeServiceManager{
		status: servicepkg.Status{
			Supported:      true,
			Manager:        "scheduled_task",
			Name:           servicepkg.TaskName,
			Installed:      true,
			Running:        true,
			ExecutablePath: `C:\balls.exe`,
			LogPath:        `C:\daemon.log`,
		},
	}

	out, err := handleServiceAction([]string{"install"}, manager)
	if err != nil {
		t.Fatalf("handleServiceAction() error = %v", err)
	}
	if len(manager.actions) != 2 || manager.actions[0] != "install" || manager.actions[1] != "status" {
		t.Fatalf("manager actions = %v, want install then status", manager.actions)
	}
	if out == "" {
		t.Fatal("handleServiceAction() returned empty output")
	}
}
