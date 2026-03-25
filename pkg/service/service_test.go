package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	statuspkg "balls/pkg/status"
)

type stubResponse struct {
	output string
	err    error
}

type stubRunner struct {
	lookups   map[string]error
	responses map[string]stubResponse
	calls     []string
}

func (r *stubRunner) LookPath(file string) (string, error) {
	r.calls = append(r.calls, "lookpath "+file)
	if err, ok := r.lookups[file]; ok && err != nil {
		return "", err
	}
	return file, nil
}

func (r *stubRunner) CombinedOutput(name string, args ...string) ([]byte, error) {
	key := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, key)
	if resp, ok := r.responses[key]; ok {
		return []byte(resp.output), resp.err
	}
	return nil, nil
}

type fakeSnapshotStore struct {
	snap *statuspkg.Snapshot
	err  error
	seq  []fakeSnapshotRead
	pos  int
}

func (s *fakeSnapshotStore) Read() (*statuspkg.Snapshot, error) {
	if len(s.seq) > 0 {
		idx := s.pos
		if idx >= len(s.seq) {
			idx = len(s.seq) - 1
		}
		entry := s.seq[idx]
		s.pos++
		return entry.snap, entry.err
	}
	return s.snap, s.err
}

type fakeSnapshotRead struct {
	snap *statuspkg.Snapshot
	err  error
}

func TestRenderSystemdUnit(t *testing.T) {
	got := renderSystemdUnit("/tmp/My Balls/balls")
	if !strings.Contains(got, "ExecStart=\"/tmp/My Balls/balls\" start") {
		t.Fatalf("unit file missing quoted ExecStart:\n%s", got)
	}
	if !strings.Contains(got, "Restart=on-failure") || !strings.Contains(got, "WantedBy=default.target") {
		t.Fatalf("unit file missing required service settings:\n%s", got)
	}
}

func TestRenderWindowsStartupLauncher(t *testing.T) {
	got := renderWindowsStartupLauncher(`C:\Program Files\BALLS\balls.exe`)
	if !strings.Contains(got, windowsLauncherExec+`C:\Program Files\BALLS\balls.exe`) {
		t.Fatalf("launcher missing executable marker:\n%s", got)
	}
	if !strings.Contains(got, `shell.Run """C:\Program Files\BALLS\balls.exe"" start", 0, False`) {
		t.Fatalf("launcher missing hidden run command:\n%s", got)
	}
}

func TestSystemdManagerInstallWritesUnitAndEnables(t *testing.T) {
	runner := &stubRunner{
		responses: map[string]stubResponse{
			"systemctl --user show-environment":           {},
			"systemctl --user daemon-reload":              {},
			"systemctl --user enable --now balls.service": {},
		},
	}
	unitPath := filepath.Join(t.TempDir(), "balls.service")
	manager := &systemdUserManager{
		runner:         runner,
		executablePath: "/tmp/balls",
		daemonLogPath:  "/tmp/daemon.log",
		unitPath:       unitPath,
	}

	if err := manager.Install(); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	data, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(data), "ExecStart=\"/tmp/balls\" start") {
		t.Fatalf("unit file missing ExecStart:\n%s", string(data))
	}
	if len(runner.calls) < 3 {
		t.Fatalf("runner calls = %v, want daemon-reload + enable", runner.calls)
	}
}

func TestSystemdManagerStatusNotInstalled(t *testing.T) {
	runner := &stubRunner{
		responses: map[string]stubResponse{
			"systemctl --user show-environment": {},
			"systemctl --user show balls.service --property=LoadState,ActiveState,FragmentPath": {
				output: "LoadState=not-found\nActiveState=inactive\nFragmentPath=\n",
			},
		},
	}
	manager := &systemdUserManager{
		runner:         runner,
		executablePath: "/tmp/balls",
		daemonLogPath:  "/tmp/daemon.log",
		unitPath:       filepath.Join(t.TempDir(), "balls.service"),
	}

	status := manager.Status()
	if !status.Supported || status.Installed || status.Running {
		t.Fatalf("Status() = %+v, want supported but not installed", status)
	}
}

func TestWindowsStartupManagerInstallWritesLauncherAndStartsHidden(t *testing.T) {
	launcherPath := filepath.Join(t.TempDir(), "Startup", WindowsLauncherName)
	statusStore := &fakeSnapshotStore{
		seq: []fakeSnapshotRead{
			{err: os.ErrNotExist},
			{snap: &statuspkg.Snapshot{
				PID:       4242,
				UpdatedAt: time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC),
			}},
		},
	}
	runner := &stubRunner{
		lookups: map[string]error{
			"schtasks": errors.New("missing"),
		},
		responses: map[string]stubResponse{
			"wscript //B //Nologo " + launcherPath: {},
			`tasklist /FI PID eq 4242 /FO CSV /NH`: {
				output: `"balls.exe","4242","Console","1","10,000 K"` + "\n",
			},
		},
	}
	manager := &windowsStartupManager{
		runner:         runner,
		executablePath: `C:\Program Files\BALLS\balls.exe`,
		daemonLogPath:  `C:\Users\a\AppData\Roaming\balls\daemon.log`,
		launcherPath:   launcherPath,
		statusStore:    statusStore,
		now:            func() time.Time { return time.Date(2026, 3, 25, 10, 0, 5, 0, time.UTC) },
		sleep:          func(time.Duration) {},
		startTimeout:   50 * time.Millisecond,
		pollInterval:   time.Millisecond,
	}

	if err := manager.Install(); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	data, err := os.ReadFile(launcherPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(data), `shell.Run """C:\Program Files\BALLS\balls.exe"" start", 0, False`) {
		t.Fatalf("launcher missing hidden run command:\n%s", string(data))
	}
	if !containsCall(runner.calls, "wscript //B //Nologo "+launcherPath) {
		t.Fatalf("runner calls = %v, want hidden wscript launch", runner.calls)
	}
}

func TestWindowsStartupManagerStatusParsesLauncherAndRunningPID(t *testing.T) {
	launcherPath := filepath.Join(t.TempDir(), WindowsLauncherName)
	if err := os.WriteFile(launcherPath, []byte(renderWindowsStartupLauncher(`C:\Program Files\BALLS\balls.exe`)), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	runner := &stubRunner{
		lookups: map[string]error{
			"schtasks": errors.New("missing"),
		},
		responses: map[string]stubResponse{
			`tasklist /FI PID eq 4242 /FO CSV /NH`: {
				output: `"balls.exe","4242","Console","1","10,000 K"` + "\n",
			},
		},
	}
	manager := &windowsStartupManager{
		runner:         runner,
		executablePath: `C:\Current\balls.exe`,
		daemonLogPath:  `C:\Users\a\AppData\Roaming\balls\daemon.log`,
		launcherPath:   launcherPath,
		statusStore: &fakeSnapshotStore{snap: &statuspkg.Snapshot{
			PID:       4242,
			UpdatedAt: now.Add(-5 * time.Second),
		}},
		now: func() time.Time { return now },
	}

	status := manager.Status()
	if !status.Supported || !status.Installed || !status.Running {
		t.Fatalf("Status() = %+v, want installed running launcher", status)
	}
	if status.ExecutablePath != `C:\Program Files\BALLS\balls.exe` {
		t.Fatalf("ExecutablePath = %q, want parsed launcher path", status.ExecutablePath)
	}
	if !strings.Contains(status.Detail, launcherPath) {
		t.Fatalf("Detail = %q, want launcher path", status.Detail)
	}
}

func TestWindowsStartupManagerStopAndUninstallAreIdempotent(t *testing.T) {
	launcherPath := filepath.Join(t.TempDir(), WindowsLauncherName)
	if err := os.WriteFile(launcherPath, []byte(renderWindowsStartupLauncher(`C:\Program Files\BALLS\balls.exe`)), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	runner := &stubRunner{
		lookups: map[string]error{
			"schtasks": errors.New("missing"),
		},
	}
	manager := &windowsStartupManager{
		runner:         runner,
		executablePath: `C:\Current\balls.exe`,
		daemonLogPath:  `C:\Users\a\AppData\Roaming\balls\daemon.log`,
		launcherPath:   launcherPath,
		statusStore:    &fakeSnapshotStore{err: os.ErrNotExist},
		now:            time.Now,
	}

	if err := manager.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if err := manager.Uninstall(); err != nil {
		t.Fatalf("Uninstall() error = %v", err)
	}
	if _, err := os.Stat(launcherPath); !os.IsNotExist(err) {
		t.Fatalf("launcher still exists after uninstall, err = %v", err)
	}
}

func TestWindowsStartupManagerStartWaitsForFreshHeartbeat(t *testing.T) {
	launcherPath := filepath.Join(t.TempDir(), WindowsLauncherName)
	if err := os.WriteFile(launcherPath, []byte(renderWindowsStartupLauncher(`C:\Program Files\BALLS\balls.exe`)), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	now := time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC)
	statusStore := &fakeSnapshotStore{
		seq: []fakeSnapshotRead{
			{err: os.ErrNotExist},
			{snap: &statuspkg.Snapshot{PID: 5150, UpdatedAt: now.Add(-5 * time.Second)}},
		},
	}
	runner := &stubRunner{
		lookups: map[string]error{
			"schtasks": errors.New("missing"),
		},
		responses: map[string]stubResponse{
			"wscript //B //Nologo " + launcherPath: {},
			`tasklist /FI PID eq 5150 /FO CSV /NH`: {
				output: `"balls.exe","5150","Console","1","10,000 K"` + "\n",
			},
		},
	}
	manager := &windowsStartupManager{
		runner:         runner,
		executablePath: `C:\Program Files\BALLS\balls.exe`,
		daemonLogPath:  `C:\Users\a\AppData\Roaming\balls\daemon.log`,
		launcherPath:   launcherPath,
		statusStore:    statusStore,
		now:            func() time.Time { return now },
		sleep:          func(time.Duration) {},
		startTimeout:   50 * time.Millisecond,
		pollInterval:   time.Millisecond,
	}

	if err := manager.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
}

func TestNewManagerReturnsUnsupportedForOtherPlatforms(t *testing.T) {
	manager, err := newManager("darwin", &stubRunner{}, "/tmp/balls", "/tmp/daemon.log")
	if err != nil {
		t.Fatalf("newManager() error = %v", err)
	}
	status := manager.Status()
	if status.Supported {
		t.Fatalf("Status() = %+v, want unsupported", status)
	}
}

func containsCall(calls []string, want string) bool {
	for _, call := range calls {
		if call == want {
			return true
		}
	}
	return false
}
