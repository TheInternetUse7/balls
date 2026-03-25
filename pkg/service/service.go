package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"balls/pkg/config"
	statuspkg "balls/pkg/status"
)

const (
	TaskName             = "BALLS"
	UnitName             = "balls.service"
	WindowsLauncherName  = TaskName + ".vbs"
	windowsLauncherExec  = "' BALLS_EXE="
	windowsStartupFolder = "Microsoft\\Windows\\Start Menu\\Programs\\Startup"
	windowsStartTimeout  = 3 * time.Second
	windowsPollInterval  = 100 * time.Millisecond
)

// Manager controls OS-native background integration.
type Manager interface {
	Name() string
	Install() error
	Uninstall() error
	Start() error
	Stop() error
	Restart() error
	Status() Status
}

// Status is the current service-manager view of BALLS.
type Status struct {
	Supported      bool
	Manager        string
	Name           string
	Installed      bool
	Running        bool
	ExecutablePath string
	LogPath        string
	Detail         string
}

// State returns a short, user-facing state label.
func (s Status) State() string {
	if !s.Supported {
		return "unavailable"
	}
	if !s.Installed {
		return "not installed"
	}
	if s.Running {
		return "running"
	}
	return "stopped"
}

type runner interface {
	LookPath(file string) (string, error)
	CombinedOutput(name string, args ...string) ([]byte, error)
}

type snapshotStore interface {
	Read() (*statuspkg.Snapshot, error)
}

type execRunner struct{}

func (execRunner) LookPath(file string) (string, error) {
	return exec.LookPath(file)
}

func (execRunner) CombinedOutput(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// New returns the service manager appropriate for the current platform.
func New() (Manager, error) {
	executablePath, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve executable path: %w", err)
	}
	executablePath = filepath.Clean(executablePath)

	logPath, err := logPath()
	if err != nil {
		return nil, err
	}

	return newManager(runtime.GOOS, execRunner{}, executablePath, logPath)
}

func newManager(goos string, r runner, executablePath, daemonLogPath string) (Manager, error) {
	switch goos {
	case "linux":
		unitPath, err := userUnitPath()
		if err != nil {
			return nil, err
		}
		return &systemdUserManager{
			runner:         r,
			executablePath: executablePath,
			daemonLogPath:  daemonLogPath,
			unitPath:       unitPath,
		}, nil
	case "windows":
		launcherPath, err := windowsLauncherPath()
		if err != nil {
			return nil, err
		}
		statusStore, err := statuspkg.NewStore()
		if err != nil {
			return nil, fmt.Errorf("open status store: %w", err)
		}
		return &windowsStartupManager{
			runner:         r,
			executablePath: executablePath,
			daemonLogPath:  daemonLogPath,
			launcherPath:   launcherPath,
			statusStore:    statusStore,
			now:            time.Now,
			sleep:          time.Sleep,
			startTimeout:   windowsStartTimeout,
			pollInterval:   windowsPollInterval,
		}, nil
	default:
		return &unsupportedManager{
			goos:           goos,
			executablePath: executablePath,
			daemonLogPath:  daemonLogPath,
		}, nil
	}
}

type unsupportedManager struct {
	goos           string
	executablePath string
	daemonLogPath  string
}

func (m *unsupportedManager) Name() string { return "" }

func (m *unsupportedManager) Install() error {
	return fmt.Errorf("background integration is unsupported on %s", m.goos)
}
func (m *unsupportedManager) Uninstall() error {
	return fmt.Errorf("background integration is unsupported on %s", m.goos)
}
func (m *unsupportedManager) Start() error {
	return fmt.Errorf("background integration is unsupported on %s", m.goos)
}
func (m *unsupportedManager) Stop() error {
	return fmt.Errorf("background integration is unsupported on %s", m.goos)
}
func (m *unsupportedManager) Restart() error {
	return fmt.Errorf("background integration is unsupported on %s", m.goos)
}

func (m *unsupportedManager) Status() Status {
	return Status{
		Supported:      false,
		Manager:        "unsupported",
		ExecutablePath: m.executablePath,
		LogPath:        m.daemonLogPath,
		Detail:         fmt.Sprintf("background integration is unsupported on %s", m.goos),
	}
}

type systemdUserManager struct {
	runner         runner
	executablePath string
	daemonLogPath  string
	unitPath       string
}

func (m *systemdUserManager) Name() string { return UnitName }

func (m *systemdUserManager) Install() error {
	if err := m.ensureAvailable(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.unitPath), 0o755); err != nil {
		return fmt.Errorf("create systemd user dir: %w", err)
	}
	if err := os.WriteFile(m.unitPath, []byte(renderSystemdUnit(m.executablePath)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", m.unitPath, err)
	}
	if _, err := m.runSystemctl("daemon-reload"); err != nil {
		return err
	}
	if _, err := m.runSystemctl("enable", "--now", UnitName); err != nil {
		return err
	}
	return nil
}

func (m *systemdUserManager) Uninstall() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return nil
	}
	_, _ = m.runSystemctl("disable", "--now", UnitName)
	if err := os.Remove(m.unitPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", m.unitPath, err)
	}
	if _, err := m.runSystemctl("daemon-reload"); err != nil {
		return err
	}
	return nil
}

func (m *systemdUserManager) Start() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return fmt.Errorf("%s is not installed", UnitName)
	}
	_, err := m.runSystemctl("start", UnitName)
	return err
}

func (m *systemdUserManager) Stop() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return nil
	}
	_, err := m.runSystemctl("stop", UnitName)
	return err
}

func (m *systemdUserManager) Restart() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return fmt.Errorf("%s is not installed", UnitName)
	}
	_, err := m.runSystemctl("restart", UnitName)
	return err
}

func (m *systemdUserManager) Status() Status {
	status := Status{
		Supported:      true,
		Manager:        "systemd_user",
		Name:           UnitName,
		ExecutablePath: m.executablePath,
		LogPath:        m.daemonLogPath,
	}

	if err := m.ensureAvailable(); err != nil {
		status.Supported = false
		status.Detail = err.Error()
		return status
	}

	out, err := m.runSystemctl("show", UnitName, "--property=LoadState,ActiveState,FragmentPath")
	if err != nil {
		status.Detail = err.Error()
		return status
	}

	props := parseProperties(string(out))
	loadState := strings.ToLower(props["loadstate"])
	status.Installed = loadState != "" && loadState != "not-found"
	status.Running = strings.EqualFold(props["activestate"], "active")

	fragmentPath := props["fragmentpath"]
	if fragmentPath == "" {
		fragmentPath = m.unitPath
	}
	if status.Installed {
		if execPath, err := readUnitExecPath(fragmentPath); err == nil && execPath != "" {
			status.ExecutablePath = execPath
		}
	}

	return status
}

func (m *systemdUserManager) ensureAvailable() error {
	if _, err := m.runner.LookPath("systemctl"); err != nil {
		return fmt.Errorf("systemctl is not available")
	}
	out, err := m.runner.CombinedOutput("systemctl", "--user", "show-environment")
	if err != nil {
		return formatCommandError("systemctl --user is unavailable", out, err)
	}
	return nil
}

func (m *systemdUserManager) runSystemctl(args ...string) ([]byte, error) {
	out, err := m.runner.CombinedOutput("systemctl", append([]string{"--user"}, args...)...)
	if err != nil {
		return out, formatCommandError("systemctl --user failed", out, err)
	}
	return out, nil
}

type windowsStartupManager struct {
	runner         runner
	executablePath string
	daemonLogPath  string
	launcherPath   string
	statusStore    snapshotStore
	now            func() time.Time
	sleep          func(time.Duration)
	startTimeout   time.Duration
	pollInterval   time.Duration
}

func (m *windowsStartupManager) Name() string { return WindowsLauncherName }

func (m *windowsStartupManager) Install() error {
	if err := m.ensureAvailable(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.launcherPath), 0o755); err != nil {
		return fmt.Errorf("create Startup dir: %w", err)
	}
	if err := os.WriteFile(m.launcherPath, []byte(renderWindowsStartupLauncher(m.executablePath)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", m.launcherPath, err)
	}
	return m.Start()
}

func (m *windowsStartupManager) Uninstall() error {
	if err := m.ensureAvailable(); err != nil {
		return err
	}
	if err := m.Stop(); err != nil {
		return err
	}
	if err := os.Remove(m.launcherPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", m.launcherPath, err)
	}
	return nil
}

func (m *windowsStartupManager) Start() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return fmt.Errorf("%s is not installed", WindowsLauncherName)
	}
	if status.Running {
		return nil
	}

	out, err := m.runner.CombinedOutput("wscript", "//B", "//Nologo", m.launcherPath)
	if err != nil {
		return formatCommandError("wscript failed", out, err)
	}
	return m.waitForRunning()
}

func (m *windowsStartupManager) Stop() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return nil
	}

	pid, err := m.runningPID()
	if err != nil || pid == 0 {
		return err
	}

	out, runErr := m.runner.CombinedOutput("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
	if runErr != nil && !isMissingProcessOutput(string(out)) {
		return formatCommandError("taskkill failed", out, runErr)
	}
	return nil
}

func (m *windowsStartupManager) Restart() error {
	status := m.Status()
	if !status.Supported {
		return errors.New(status.Detail)
	}
	if !status.Installed {
		return fmt.Errorf("%s is not installed", WindowsLauncherName)
	}
	if err := m.Stop(); err != nil {
		return err
	}
	return m.Start()
}

func (m *windowsStartupManager) Status() Status {
	status := Status{
		Supported:      true,
		Manager:        "startup_folder",
		Name:           WindowsLauncherName,
		ExecutablePath: m.executablePath,
		LogPath:        m.daemonLogPath,
	}

	if err := m.ensureAvailable(); err != nil {
		status.Supported = false
		status.Detail = err.Error()
		return status
	}

	info, err := os.Stat(m.launcherPath)
	if os.IsNotExist(err) {
		return status
	}
	if err != nil {
		status.Detail = fmt.Sprintf("stat %s: %v", m.launcherPath, err)
		return status
	}
	status.Installed = info.Mode().IsRegular()
	if execPath, err := readWindowsLauncherExecPath(m.launcherPath); err == nil && execPath != "" {
		status.ExecutablePath = execPath
	}

	pid, err := m.runningPID()
	if err != nil {
		status.Detail = err.Error()
		return status
	}
	status.Running = pid > 0

	detail := "launcher: " + m.launcherPath
	if m.legacyTaskExists() {
		detail += "; legacy scheduled task BALLS also exists"
	}
	status.Detail = detail
	return status
}

func (m *windowsStartupManager) ensureAvailable() error {
	for _, tool := range []string{"wscript", "tasklist", "taskkill"} {
		if _, err := m.runner.LookPath(tool); err != nil {
			return fmt.Errorf("%s is not available", tool)
		}
	}
	return nil
}

func (m *windowsStartupManager) runningPID() (int, error) {
	if m.statusStore == nil {
		return 0, nil
	}

	snap, err := m.statusStore.Read()
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read status snapshot: %w", err)
	}
	if snap == nil || snap.PID <= 0 {
		return 0, nil
	}

	now := time.Now
	if m.now != nil {
		now = m.now
	}
	if statuspkg.IsStale(*snap, now()) {
		return 0, nil
	}

	running, err := m.isPIDRunning(snap.PID)
	if err != nil {
		return 0, err
	}
	if !running {
		return 0, nil
	}
	return snap.PID, nil
}

func (m *windowsStartupManager) waitForRunning() error {
	deadline := time.Now().Add(m.startTimeoutValue())
	for {
		pid, err := m.runningPID()
		if err != nil {
			return err
		}
		if pid > 0 {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("BALLS started but no fresh watcher heartbeat was observed within %s", m.startTimeoutValue())
		}
		m.sleepFor(m.pollIntervalValue())
	}
}

func (m *windowsStartupManager) startTimeoutValue() time.Duration {
	if m.startTimeout > 0 {
		return m.startTimeout
	}
	return windowsStartTimeout
}

func (m *windowsStartupManager) pollIntervalValue() time.Duration {
	if m.pollInterval > 0 {
		return m.pollInterval
	}
	return windowsPollInterval
}

func (m *windowsStartupManager) sleepFor(d time.Duration) {
	if m.sleep != nil {
		m.sleep(d)
		return
	}
	time.Sleep(d)
}

func (m *windowsStartupManager) isPIDRunning(pid int) (bool, error) {
	out, err := m.runner.CombinedOutput("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH")
	if err != nil {
		return false, formatCommandError("tasklist failed", out, err)
	}
	return !isMissingProcessOutput(string(out)), nil
}

func (m *windowsStartupManager) legacyTaskExists() bool {
	if _, err := m.runner.LookPath("schtasks"); err != nil {
		return false
	}
	out, err := m.runner.CombinedOutput("schtasks", "/Query", "/TN", TaskName)
	if err != nil {
		return !isMissingTaskOutput(string(out))
	}
	return true
}

func renderSystemdUnit(executablePath string) string {
	return "[Unit]\n" +
		"Description=BALLS Background Watcher\n\n" +
		"[Service]\n" +
		"Type=simple\n" +
		"ExecStart=" + strconv.Quote(executablePath) + " start\n" +
		"Restart=on-failure\n\n" +
		"[Install]\n" +
		"WantedBy=default.target\n"
}

func renderWindowsStartupLauncher(executablePath string) string {
	command := `"` + executablePath + `" start`
	return windowsLauncherExec + executablePath + "\n" +
		"Set shell = CreateObject(\"WScript.Shell\")\n" +
		"shell.Run \"" + escapeVBString(command) + "\", 0, False\n"
}

func escapeVBString(value string) string {
	return strings.ReplaceAll(value, `"`, `""`)
}

func parseProperties(raw string) map[string]string {
	props := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		props[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
	return props
}

func readUnitExecPath(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "ExecStart=") {
			continue
		}
		return parseExecutable(strings.TrimPrefix(line, "ExecStart=")), nil
	}
	return "", nil
}

func readWindowsLauncherExecPath(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, windowsLauncherExec) {
			continue
		}
		return strings.TrimSpace(strings.TrimPrefix(line, windowsLauncherExec)), nil
	}
	return "", nil
}

func parseExecutable(commandLine string) string {
	commandLine = strings.TrimSpace(commandLine)
	if commandLine == "" {
		return ""
	}
	if strings.HasPrefix(commandLine, "\"") {
		commandLine = strings.TrimPrefix(commandLine, "\"")
		if idx := strings.Index(commandLine, "\""); idx >= 0 {
			return commandLine[:idx]
		}
	}
	fields := strings.Fields(commandLine)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], "\"")
}

func formatCommandError(prefix string, output []byte, err error) error {
	text := strings.TrimSpace(string(output))
	if text == "" {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %w\nOutput: %s", prefix, err, text)
}

func isMissingTaskOutput(output string) bool {
	output = strings.ToLower(output)
	return strings.Contains(output, "cannot find the file specified") ||
		strings.Contains(output, "cannot find the task")
}

func isMissingProcessOutput(output string) bool {
	output = strings.ToLower(output)
	return strings.Contains(output, "no tasks are running") ||
		strings.Contains(output, "no running instance") ||
		strings.Contains(output, "process") && strings.Contains(output, "not found")
}

func userUnitPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "systemd", "user", UnitName), nil
}

func windowsLauncherPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, filepath.FromSlash(windowsStartupFolder), WindowsLauncherName), nil
}

func logPath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "daemon.log"), nil
}
