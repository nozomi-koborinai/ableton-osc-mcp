// Package intent persists named device parameter intents (human-readable
// parameter name -> display value recipes) as atomic JSON files.
package intent

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/jsonfile"
)

const currentVersion = 1

// ErrNotFound is returned when no saved intent exists for the requested name.
var ErrNotFound = errors.New("intent not found")

// Setting is one human-readable parameter target within an intent.
type Setting struct {
	Param string `json:"param" jsonschema:"Parameter name (e.g. Frequency) or numeric index"`
	Value string `json:"value" jsonschema:"Human-readable value (e.g. 180 Hz, HP, 60 %)"`
}

// Intent is a named recipe of parameter settings applied on top of raw
// parameter tweaking.
type Intent struct {
	Version  int       `json:"version"`
	Name     string    `json:"name"`
	Settings []Setting `json:"settings"`
	SavedAt  time.Time `json:"saved_at"`
}

// Store persists named intents as individual JSON files under a directory.
type Store struct {
	dir string
	mu  sync.RWMutex
}

// NewStore creates a Store rooted at dir.
func NewStore(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("intents directory is required")
	}
	return &Store{dir: dir}, nil
}

// Dir returns the directory where intent JSON files are stored.
func (s *Store) Dir() string {
	return s.dir
}

// Path returns the sanitized JSON file path for name.
func (s *Store) Path(name string) (string, error) {
	path, err := jsonfile.ItemPath(s.dir, name)
	if err != nil {
		return "", fmt.Errorf("intent name: %w", err)
	}
	return path, nil
}

// Save atomically writes in to disk and returns the written file path.
func (s *Store) Save(in Intent) (string, error) {
	name := strings.TrimSpace(in.Name)
	path, err := s.Path(name)
	if err != nil {
		return "", err
	}
	in.Version = currentVersion
	in.Name = name
	if in.SavedAt.IsZero() {
		in.SavedAt = time.Now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := jsonfile.Write(path, in); err != nil {
		return "", fmt.Errorf("save intent %q: %w", name, err)
	}
	return path, nil
}

// Load reads the saved intent for name.
func (s *Store) Load(name string) (Intent, error) {
	path, err := s.Path(name)
	if err != nil {
		return Intent{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	var in Intent
	exists, err := jsonfile.Read(path, &in)
	if err != nil {
		return Intent{}, fmt.Errorf("load intent %q: %w", name, err)
	}
	if !exists {
		return Intent{}, fmt.Errorf("%w: %s", ErrNotFound, strings.TrimSpace(name))
	}
	if in.Version != currentVersion {
		return Intent{}, fmt.Errorf("unsupported intent version: %d", in.Version)
	}
	return in, nil
}

// List returns the sorted names of all saved intents.
func (s *Store) List() ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names, err := jsonfile.ListItemNames(s.dir)
	if err != nil {
		return nil, fmt.Errorf("list intents: %w", err)
	}
	return names, nil
}

// ResolveParamIndex maps a parameter name or numeric string to an index in
// names, trying numeric index, exact, case-insensitive, then substring match.
func ResolveParamIndex(names []string, q string) (int, bool) {
	q = strings.TrimSpace(q)
	if q == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(q); err == nil {
		if n >= 0 && n < len(names) {
			return n, true
		}
		return 0, false
	}
	ql := strings.ToLower(q)
	for i, n := range names {
		if n == q {
			return i, true
		}
	}
	for i, n := range names {
		if strings.ToLower(n) == ql {
			return i, true
		}
	}
	for i, n := range names {
		if strings.Contains(strings.ToLower(n), ql) {
			return i, true
		}
	}
	return 0, false
}
