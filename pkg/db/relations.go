// Package db manages the persistent local JSON database that caches successful
// anime ID resolutions and allows manual alias overrides.
//
// The database is stored at:
//   - Windows: %APPDATA%\balls\relations.json
//   - Linux:   $XDG_CONFIG_HOME/balls/relations.json  (fallback ~/.config/balls/)
//   - macOS:   ~/Library/Application Support/balls/relations.json
package db

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// Relation is one cached resolution.
type Relation struct {
	AniListID string `json:"anilist_id"`
	Title     string `json:"title"`  // The canonical AniList title for display/logging.
	Source    string `json:"source"` // How this was resolved: "cache", "active_list", "search", "manual".
}

// DB is the in-memory representation of relations.json.
type DB struct {
	mu   sync.RWMutex
	path string
	// Relations maps a normalised key ("title|season") to a Relation.
	Relations map[string]Relation `json:"relations"`
}

// Load reads (or creates) the relations database from the standard config dir.
func Load() (*DB, error) {
	dir, err := configDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}

	path := filepath.Join(dir, "relations.json")
	d := &DB{
		path:      path,
		Relations: make(map[string]Relation),
	}

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return d, nil // Fresh database.
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, d); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return d, nil
}

// Lookup returns a cached relation for the normalised key, if one exists.
func (d *DB) Lookup(key string) (Relation, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	r, ok := d.Relations[key]
	return r, ok
}

// Put stores a relation and persists the database to disk.
func (d *DB) Put(key string, r Relation) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Relations[key] = r
	return d.flush()
}

// Path returns the filesystem path of the database.
func (d *DB) Path() string { return d.path }

// flush writes the current in-memory state to disk. Caller must hold mu.
func (d *DB) flush() error {
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(d.path, data, 0o644)
}

// configDir returns the platform-appropriate configuration directory for BALLS.
func configDir() (string, error) {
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
