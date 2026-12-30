package jsonfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

type sampleDoc struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Count   int    `json:"count"`
}

func TestWriteAndReadRoundTrip(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "doc.json")
	in := sampleDoc{Version: 1, Name: "alpha", Count: 42}
	if err := Write(path, in); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("file perm = %o, want 0600", perm)
		}
	}

	// No temp files should be left behind.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "doc.json" {
		t.Errorf("unexpected directory contents: %v", entries)
	}

	var out sampleDoc
	exists, err := Read(path, &out)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if !exists {
		t.Fatal("Read() exists = false, want true")
	}
	if out != in {
		t.Errorf("Read() = %+v, want %+v", out, in)
	}
}

func TestReadMissingAndCorrupt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var doc sampleDoc
	exists, err := Read(filepath.Join(dir, "missing.json"), &doc)
	if err != nil || exists {
		t.Fatalf("Read(missing) = (%v, %v), want (false, nil)", exists, err)
	}

	corruptPath := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	exists, err = Read(corruptPath, &doc)
	if err == nil || exists {
		t.Fatalf("Read(corrupt) = (%v, %v), want (false, error)", exists, err)
	}

	if _, err := Read[sampleDoc](corruptPath, nil); err == nil {
		t.Error("Read(nil dst) should error")
	}
	if err := Write("", doc); err == nil {
		t.Error("Write(empty path) should error")
	}
}

func TestWriteOverwritesAtomicallyUnderConcurrency(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "concurrent.json")
	if err := Write(path, sampleDoc{Version: 1, Name: "init", Count: 0}); err != nil {
		t.Fatalf("initial Write() error = %v", err)
	}

	const writers = 8
	const iters = 15
	var wg sync.WaitGroup
	errCh := make(chan error, writers*iters*2)

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				doc := sampleDoc{Version: 1, Name: fmt.Sprintf("w%d", id), Count: i}
				if err := Write(path, doc); err != nil {
					errCh <- fmt.Errorf("write: %w", err)
					return
				}
				var got sampleDoc
				exists, err := Read(path, &got)
				if err != nil {
					errCh <- fmt.Errorf("read: %w", err)
					return
				}
				if !exists || got.Version != 1 {
					errCh <- fmt.Errorf("unexpected read state: exists=%v doc=%+v", exists, got)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
}

func TestSanitizeNameAndItemPath(t *testing.T) {
	t.Parallel()

	got, err := SanitizeName("HP 180Hz / bright!")
	if err != nil {
		t.Fatalf("SanitizeName() error = %v", err)
	}
	if got != "HP 180Hz _ bright_" {
		t.Errorf("SanitizeName() = %q", got)
	}

	// Path traversal components must be neutralized and never escape dir.
	dir := t.TempDir()
	p, err := ItemPath(dir, "my chop/../evil*name")
	if err != nil {
		t.Fatalf("ItemPath() error = %v", err)
	}
	if filepath.Dir(p) != dir {
		t.Errorf("ItemPath escaped dir: %q not in %q", p, dir)
	}
	if filepath.Base(p) != "my chop___evil_name.json" {
		t.Errorf("ItemPath base = %q", filepath.Base(p))
	}

	for _, bad := range []string{"", "   ", ".", "..", "...", "../..", "///"} {
		if _, err := SanitizeName(bad); err == nil {
			t.Errorf("SanitizeName(%q) = nil error, want error", bad)
		}
	}
	if _, err := ItemPath("", "ok"); err == nil {
		t.Error("ItemPath with empty dir should error")
	}
}

func TestListJSONNames(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	names, err := ListJSONNames(filepath.Join(dir, "missing"))
	if err != nil || len(names) != 0 {
		t.Fatalf("ListJSONNames(missing) = (%v, %v), want ([], nil)", names, err)
	}

	for _, name := range []string{"zeta.json", "alpha.json", ".tmp-123.json", "readme.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o700); err != nil {
		t.Fatal(err)
	}

	names, err = ListJSONNames(dir)
	if err != nil {
		t.Fatalf("ListJSONNames() error = %v", err)
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "zeta" {
		t.Errorf("ListJSONNames() = %v, want [alpha zeta]", names)
	}
}
