package daemonlog

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"balls/pkg/config"
)

const MaxSizeBytes int64 = 5 * 1024 * 1024

// Stream mirrors stdout and stderr to daemon.log while preserving console output.
type Stream struct {
	origStdout *os.File
	origStderr *os.File
	stdoutR    *os.File
	stdoutW    *os.File
	stderrR    *os.File
	stderrW    *os.File
	logFile    *os.File
	wg         sync.WaitGroup
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

type fanoutWriter struct {
	primary io.Writer
	mirror  io.Writer
}

func (w *fanoutWriter) Write(p []byte) (int, error) {
	if _, err := w.primary.Write(p); err != nil {
		return 0, err
	}
	if w.mirror != nil {
		_, _ = w.mirror.Write(p)
	}
	return len(p), nil
}

// Path returns the daemon log file path in the BALLS config directory.
func Path() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "daemon.log"), nil
}

// Start initializes daemon.log, rotates it if needed, and mirrors stdout/stderr
// into the log file.
func Start() (*Stream, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	return startAt(path, MaxSizeBytes)
}

func startAt(path string, maxSizeBytes int64) (*Stream, error) {
	logFile, err := prepareLogFile(path, maxSizeBytes)
	if err != nil {
		return nil, err
	}

	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = logFile.Close()
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}

	s := &Stream{
		origStdout: os.Stdout,
		origStderr: os.Stderr,
		stdoutR:    stdoutR,
		stdoutW:    stdoutW,
		stderrR:    stderrR,
		stderrW:    stderrW,
		logFile:    logFile,
	}

	sharedLog := &lockedWriter{w: logFile}

	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		_, _ = io.Copy(&fanoutWriter{primary: sharedLog, mirror: s.origStdout}, s.stdoutR)
	}()
	go func() {
		defer s.wg.Done()
		_, _ = io.Copy(&fanoutWriter{primary: sharedLog, mirror: s.origStderr}, s.stderrR)
	}()

	os.Stdout = s.stdoutW
	os.Stderr = s.stderrW

	return s, nil
}

// Close restores stdout/stderr and stops log mirroring.
func (s *Stream) Close() error {
	if s == nil {
		return nil
	}

	os.Stdout = s.origStdout
	os.Stderr = s.origStderr

	if s.stdoutW != nil {
		_ = s.stdoutW.Close()
	}
	if s.stderrW != nil {
		_ = s.stderrW.Close()
	}

	s.wg.Wait()

	if s.stdoutR != nil {
		_ = s.stdoutR.Close()
	}
	if s.stderrR != nil {
		_ = s.stderrR.Close()
	}
	if s.logFile != nil {
		return s.logFile.Close()
	}
	return nil
}

func prepareLogFile(path string, maxSizeBytes int64) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create daemon log dir: %w", err)
	}
	if err := rotateIfNeeded(path, maxSizeBytes); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open daemon log: %w", err)
	}
	return file, nil
}

func rotateIfNeeded(path string, maxSizeBytes int64) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat daemon log: %w", err)
	}
	if info.Size() <= maxSizeBytes {
		return nil
	}

	backup := path + ".1"
	_ = os.Remove(backup)
	if err := os.Rename(path, backup); err != nil {
		return fmt.Errorf("rotate daemon log: %w", err)
	}
	return nil
}
