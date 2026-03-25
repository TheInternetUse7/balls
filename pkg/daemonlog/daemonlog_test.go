package daemonlog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type errWriter struct{}

func (errWriter) Write(p []byte) (int, error) {
	return 0, errors.New("broken console")
}

func TestPrepareLogFileCreatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.log")

	file, err := prepareLogFile(path, MaxSizeBytes)
	if err != nil {
		t.Fatalf("prepareLogFile() error = %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("daemon log was not created: %v", err)
	}
}

func TestRotateIfNeededMovesLargeLogToBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.log")
	backup := path + ".1"

	if err := os.WriteFile(path, []byte("0123456789"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := rotateIfNeeded(path, 5); err != nil {
		t.Fatalf("rotateIfNeeded() error = %v", err)
	}

	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup log was not created: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("original log still exists after rotation, err = %v", err)
	}
}

func TestFanoutWriterKeepsPrimaryWriteWhenMirrorFails(t *testing.T) {
	var primary bytes.Buffer
	writer := &fanoutWriter{
		primary: &primary,
		mirror:  errWriter{},
	}

	if _, err := writer.Write([]byte("hello")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if got := primary.String(); got != "hello" {
		t.Fatalf("primary log = %q, want %q", got, "hello")
	}
}
