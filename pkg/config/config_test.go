package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func configureTestEnv(t *testing.T) {
	t.Helper()

	base := t.TempDir()

	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", base)
	case "darwin":
		home := filepath.Join(base, "home")
		if err := os.MkdirAll(home, 0o755); err != nil {
			t.Fatalf("create home dir: %v", err)
		}
		t.Setenv("HOME", home)
	default:
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
	}
}

func TestLoadCreatesDefaultConfig(t *testing.T) {
	configureTestEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.PercentThreshold != DefaultPercentThreshold {
		t.Fatalf("PercentThreshold = %v, want %v", cfg.PercentThreshold, DefaultPercentThreshold)
	}

	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatalf("config.json was not created: %v", err)
	}
}

func TestLoadRejectsInvalidThreshold(t *testing.T) {
	configureTestEnv(t)

	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error = %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{\n  \"percent_threshold\": 101\n}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err = Load()
	if err == nil {
		t.Fatal("Load() error = nil, want invalid threshold error")
	}
	if !strings.Contains(err.Error(), "percent_threshold") {
		t.Fatalf("Load() error = %v, want percent_threshold validation message", err)
	}
}

func TestLoadReadsOptionalChibiPath(t *testing.T) {
	configureTestEnv(t)

	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error = %v", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	want := filepath.Join(t.TempDir(), "chibi", "chibi.exe")
	data, err := json.MarshalIndent(map[string]any{
		"percent_threshold": 90,
		"chibi_path":        "  " + want + "  ",
	}, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.PercentThreshold != 90 {
		t.Fatalf("PercentThreshold = %v, want 90", cfg.PercentThreshold)
	}
	if cfg.ChibiPath != want {
		t.Fatalf("ChibiPath = %q, want %q", cfg.ChibiPath, want)
	}
}
