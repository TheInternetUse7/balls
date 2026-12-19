package config

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const DefaultPercentThreshold = 85.0

// Config represents the persistent settings stored in config.json.
type Config struct {
	PercentThreshold float64 `json:"percent_threshold"`
	ChibiPath        string  `json:"chibi_path,omitempty"`
}

// Dir returns the platform-appropriate configuration directory for BALLS.
func Dir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("APPDATA")
		if base == "" {
			return "", fmt.Errorf("%%APPDATA%% is not set")
		}
		return filepath.Join(base, "balls"), nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "balls"), nil
	default: // linux / bsd
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, ".config")
		}
		return filepath.Join(base, "balls"), nil
	}
}

// Load reads (or creates) the config database from the standard config dir.
func Load() (*Config, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}

	path := filepath.Join(dir, "config.json")
	cfg := &Config{PercentThreshold: DefaultPercentThreshold}

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		out, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal default config: %w", err)
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", path, err)
		}
		return cfg, nil
	} else if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := validate(cfg); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", path, err)
	}
	return cfg, nil
}

func validate(cfg *Config) error {
	cfg.ChibiPath = strings.TrimSpace(cfg.ChibiPath)
	if math.IsNaN(cfg.PercentThreshold) || math.IsInf(cfg.PercentThreshold, 0) {
		return fmt.Errorf("percent_threshold must be a finite number")
	}
	if cfg.PercentThreshold <= 0 || cfg.PercentThreshold > 100 {
		return fmt.Errorf("percent_threshold must be greater than 0 and at most 100")
	}
	return nil
}
