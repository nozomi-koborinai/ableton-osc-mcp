// Package preset persists Simpler slice map presets as atomic JSON files.
package preset

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/jsonfile"
)

const currentVersion = 1

// ErrNotFound is returned when no saved slice preset exists for the requested name.
var ErrNotFound = errors.New("slice preset not found")

// SlicePreset captures a Simpler's manual slice map plus the slicing/playback
// context, so a chop can be reproduced later on the same sample.
type SlicePreset struct {
	Version             int       `json:"version"`
	Name                string    `json:"name"`
	SampleRate          int       `json:"sample_rate"`
	SampleLength        int       `json:"sample_length"`
	PlaybackMode        int       `json:"playback_mode"`
	SlicingStyle        int       `json:"slicing_style"`
	SlicingBeatDivision int       `json:"slicing_beat_division"`
	Slices              []int     `json:"slices"`
	SavedAt             time.Time `json:"saved_at"`
}

// Store persists named slice presets as individual JSON files under a directory.
type Store struct {
	dir string
	mu  sync.RWMutex
}

// NewStore creates a Store rooted at dir.
func NewStore(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("slice presets directory is required")
	}
	return &Store{dir: dir}, nil
}

// Dir returns the directory where preset JSON files are stored.
func (s *Store) Dir() string {
	return s.dir
}

// Path returns the sanitized JSON file path for name.
func (s *Store) Path(name string) (string, error) {
	path, err := jsonfile.ItemPath(s.dir, name)
	if err != nil {
		return "", fmt.Errorf("preset name: %w", err)
	}
	return path, nil
}

// Save atomically writes p to disk and returns the written file path.
func (s *Store) Save(p SlicePreset) (string, error) {
	name := strings.TrimSpace(p.Name)
	path, err := s.Path(name)
	if err != nil {
		return "", err
	}
	p.Version = currentVersion
	p.Name = name
	if p.SavedAt.IsZero() {
		p.SavedAt = time.Now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := jsonfile.Write(path, p); err != nil {
		return "", fmt.Errorf("save slice preset %q: %w", name, err)
	}
	return path, nil
}

// Load reads the saved slice preset for name.
func (s *Store) Load(name string) (SlicePreset, error) {
	path, err := s.Path(name)
	if err != nil {
		return SlicePreset{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	var p SlicePreset
	exists, err := jsonfile.Read(path, &p)
	if err != nil {
		return SlicePreset{}, fmt.Errorf("load slice preset %q: %w", name, err)
	}
	if !exists {
		return SlicePreset{}, fmt.Errorf("%w: %s", ErrNotFound, strings.TrimSpace(name))
	}
	if p.Version != currentVersion {
		return SlicePreset{}, fmt.Errorf("unsupported slice preset version: %d", p.Version)
	}
	return p, nil
}

// List returns the sorted names of all saved slice presets.
func (s *Store) List() ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names, err := jsonfile.ListItemNames(s.dir)
	if err != nil {
		return nil, fmt.Errorf("list slice presets: %w", err)
	}
	return names, nil
}
