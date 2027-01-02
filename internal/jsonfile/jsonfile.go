// Package jsonfile provides atomic JSON file persistence and safe named-file
// directory helpers shared by local domain stores.
package jsonfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

var (
	unsafeNameChars   = regexp.MustCompile(`[^\p{L}\p{M}\p{N}_.\- ]+`)
	legacyUnsafeChars = regexp.MustCompile(`[^a-zA-Z0-9_.\- ]+`)
)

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

// maxStemBytes keeps a file name, hash and extension included, well inside
// the 255 bytes common file systems allow.
const maxStemBytes = 200

// SanitizeName turns a user-provided item name into a safe single-component
// base filename (without the .json suffix). Letters and digits of any script
// are kept. When other characters had to be replaced, a hash of the full name
// follows a "~", so that two names never share a file. Names without a letter,
// digit or symbol are rejected.
func SanitizeName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", errors.New("name is required")
	}
	if !strings.ContainsFunc(clean, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSymbol(r)
	}) {
		if _, err := legacyName(clean); err != nil {
			return "", err
		}
	}
	stem := unsafeNameChars.ReplaceAllString(clean, "_")
	for strings.Contains(stem, "..") {
		stem = strings.ReplaceAll(stem, "..", "_")
	}
	stem = strings.TrimSpace(strings.TrimLeft(stem, "."))
	if stem == clean && len(stem) <= maxStemBytes {
		return stem, nil
	}
	if len(stem) > maxStemBytes {
		cut := maxStemBytes
		for cut > 0 && !utf8.RuneStart(stem[cut]) {
			cut--
		}
		stem = stem[:cut]
	}
	sum := sha256.Sum256([]byte(clean))
	return stem + "~" + hex.EncodeToString(sum[:6]), nil
}

// legacyName is the file name earlier versions gave raw: ASCII only, and the
// same for names that differed only in what was replaced.
func legacyName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", errors.New("name is required")
	}
	clean = legacyUnsafeChars.ReplaceAllString(clean, "_")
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

// storedName reads the "name" field every item file carries.
func storedName(path string) (name string, exists bool, err error) {
	var doc struct {
		Name string `json:"name"`
	}
	exists, err = Read(path, &doc)
	return strings.TrimSpace(doc.Name), exists, err
}

// ItemPath resolves an item name to <dir>/<clean>.json and guarantees the
// result stays directly inside dir. An item an earlier version saved under its
// old file name keeps that file, so it stays readable and is updated in place.
func ItemPath(dir, rawName string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("directory is required")
	}
	clean, err := SanitizeName(rawName)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, clean+".json")
	legacy, err := legacyName(rawName)
	if err != nil || legacy == clean {
		return path, nil
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	legacyPath := filepath.Join(dir, legacy+".json")
	stored, exists, err := storedName(legacyPath)
	if err != nil {
		return legacyPath, nil // reading it reports what is wrong
	}
	if exists && (stored == "" || strings.EqualFold(stored, strings.TrimSpace(rawName))) {
		return legacyPath, nil
	}
	return path, nil
}

// ListItemNames lists the sorted names of the items in dir: the name each was
// saved under, or the file name when that name would not lead back to the file.
func ListItemNames(dir string) ([]string, error) {
	stems, err := ListJSONNames(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(stems))
	for _, stem := range stems {
		path := filepath.Join(dir, stem+".json")
		name := stem
		if stored, _, err := storedName(path); err == nil && stored != "" && stored != stem {
			if resolved, err := ItemPath(dir, stored); err == nil && resolved == path {
				name = stored
			}
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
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
