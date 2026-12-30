// Package jsonfile provides atomic JSON file persistence and safe named-file
// directory helpers shared by local domain stores.
package jsonfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

var unsafeNameChars = regexp.MustCompile(`[^a-zA-Z0-9_.\- ]+`)

// Read decodes a JSON file at path into dst.
// When the file does not exist, Read returns (false, nil).
func Read[T any](path string, dst *T) (bool, error) {
	if dst == nil {
		return false, errors.New("jsonfile: destination pointer is nil")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	return true, nil
}

// Write encodes value as indented JSON with a trailing newline and atomically
// replaces path via a same-directory temporary file, fsync, 0600 permissions,
// and rename.
func Write(path string, value any) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("jsonfile: path is required")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode json for %s: %w", path, err)
	}
	data = append(data, '\n')

	temp, err := os.CreateTemp(dir, ".tmp-*.json")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tempPath := temp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tempPath)
		}
	}()

	if err := temp.Chmod(filePerm); err != nil {
		_ = temp.Close()
		return fmt.Errorf("chmod temp file for %s: %w", path, err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync temp file for %s: %w", path, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	renamed = true
	return nil
}

// SanitizeName turns a user-provided item name into a safe single-component
// base filename (without the .json suffix). Path traversal segments, leading
// dots, and blank names are rejected.
func SanitizeName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", errors.New("name is required")
	}
	clean = unsafeNameChars.ReplaceAllString(clean, "_")
	for strings.Contains(clean, "..") {
		clean = strings.ReplaceAll(clean, "..", "_")
	}
	clean = strings.TrimLeft(clean, ".")
	clean = strings.TrimSpace(clean)
	if clean == "" || strings.Trim(clean, "._ ") == "" {
		return "", fmt.Errorf("invalid name %q", raw)
	}
	return clean, nil
}

// ItemPath resolves a sanitized item name to <dir>/<clean>.json and guarantees
// the result stays directly inside dir.
func ItemPath(dir, rawName string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("directory is required")
	}
	clean, err := SanitizeName(rawName)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, clean+".json"), nil
}

// ListJSONNames lists sorted base names (without ".json") of non-hidden JSON
// files directly inside dir. Returns an empty slice when dir does not exist.
func ListJSONNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read directory %s: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(name, ".json"))
	}
	sort.Strings(names)
	return names, nil
}
