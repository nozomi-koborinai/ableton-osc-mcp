package jsonfile

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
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
	if !strings.HasPrefix(got, "HP 180Hz _ bright_~") {
		t.Errorf("SanitizeName() = %q", got)
	}
	for _, plain := range []string{"hp-clean", "HP 180.v2", "ベース1", "ドラム ループ", "ガ"} {
		if got, err := SanitizeName(plain); err != nil || got != plain {
			t.Errorf("SanitizeName(%q) = %q, %v; want it unchanged", plain, got, err)
		}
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
	if !strings.HasPrefix(filepath.Base(p), "my chop___evil_name~") {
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

func TestItemNamesDoNotCollide(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	long := strings.Repeat("長", 150)
	names := []string{"ベース1", "ドラム1", "a/b", "a_b", "a:b", "🔥", long + "1", long + "2"}
	for i, name := range names {
		p, err := ItemPath(dir, name)
		if err != nil {
			t.Fatalf("ItemPath(%q): %v", name, err)
		}
		if err := Write(p, sampleDoc{Name: name, Count: i}); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range names {
		p, _ := ItemPath(dir, name)
		var got sampleDoc
		if ok, err := Read(p, &got); !ok || err != nil || got.Count != i {
			t.Errorf("%q reads %+v, %v", name, got, err)
		}
	}
	listed, err := ListItemNames(dir)
	if err != nil || len(listed) != len(names) {
		t.Fatalf("ListItemNames() = %v, %v", listed, err)
	}
	for _, name := range listed {
		p, _ := ItemPath(dir, name)
		var got sampleDoc
		if ok, _ := Read(p, &got); !ok || got.Name != name {
			t.Errorf("listed name %q does not lead to its item", name)
		}
	}
}

func TestLegacyItemFilesStayReadable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for stem, name := range map[string]string{"_1": "ベース1", "a_b": "a/b", "plain": "plain", "renamed": "other"} {
		if err := Write(filepath.Join(dir, stem+".json"), sampleDoc{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	for name, stem := range map[string]string{"ベース1": "_1", "a/b": "a_b", "a_b": "a_b", "plain": "plain"} {
		if p, err := ItemPath(dir, name); err != nil || p != filepath.Join(dir, stem+".json") {
			t.Errorf("ItemPath(%q) = %q, %v; want %s.json", name, p, err, stem)
		}
	}
	// Another name that used to share the file gets one of its own.
	if p, _ := ItemPath(dir, "ドラム1"); p != filepath.Join(dir, "ドラム1.json") {
		t.Errorf("ItemPath(ドラム1) = %q", p)
	}
	listed, err := ListItemNames(dir)
	if want := []string{"a/b", "plain", "renamed", "ベース1"}; err != nil || !reflect.DeepEqual(listed, want) {
		t.Errorf("ListItemNames() = %v, %v; want %v", listed, err, want)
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
