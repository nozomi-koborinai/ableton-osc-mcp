package patchinstall

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const stockManager = `class Manager:
    def init_api(self):
        def init_song_handlers():
            self.handlers = [
                abletonosc.SongHandler(self),
                abletonosc.TrackHandler(self),
                abletonosc.DeviceHandler(self),
                abletonosc.ViewHandler(self),
            ]

    def reload_imports(self):
        try:
            importlib.reload(abletonosc.clip)
            importlib.reload(abletonosc.device)
            importlib.reload(abletonosc.song)
        except Exception:
            pass
`

const legacyPatchedManager = `class Manager:
    def init_api(self):
        def init_song_handlers():
            self.handlers = [
                abletonosc.SongHandler(self),
                abletonosc.DeviceHandler(self),
                abletonosc.BrowserHandler(self),
                abletonosc.MasterHandler(self),
                abletonosc.ViewHandler(self),
            ]

    def reload_imports(self):
        try:
            importlib.reload(abletonosc.device)
            importlib.reload(abletonosc.browser)
            importlib.reload(abletonosc.master)
            importlib.reload(abletonosc.song)
        except Exception:
            pass
`

const stockInit = `from .handler import AbletonOSCHandler
from .device import DeviceHandler
`

func fakeSourceFS() fstest.MapFS {
	m := fstest.MapFS{}
	for _, mod := range ReloadModules() {
		m[mod+".py"] = &fstest.MapFile{Data: []byte("# " + mod + "\n")}
	}
	return m
}

func makeFakeAbletonOSC(t *testing.T, root, managerText, initText string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "abletonosc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manager.py"), []byte(managerText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "abletonosc", "__init__.py"), []byte(initText), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallFreshAndIdempotent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	makeFakeAbletonOSC(t, root, stockManager, stockInit)

	res, err := Install(Options{Source: fakeSourceFS(), Target: root})
	if err != nil {
		t.Fatalf("Install fresh failed: %v", err)
	}
	if !res.ManagerPatched || !res.InitPatched {
		t.Fatalf("expected manager and init patched, got %+v", res)
	}
	if len(res.FilesWritten) != len(ReloadModules()) {
		t.Fatalf("expected %d files written, got %v", len(ReloadModules()), res.FilesWritten)
	}

	mgrBytes, err := os.ReadFile(filepath.Join(root, "manager.py"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := string(mgrBytes)
	for _, h := range Handlers() {
		want := "                abletonosc." + h.Class + "(self),"
		if !strings.Contains(mgr, want) {
			t.Errorf("manager.py missing %q", want)
		}
	}
	for _, mod := range ReloadModules() {
		want := "            importlib.reload(abletonosc." + mod + ")"
		if !strings.Contains(mgr, want) {
			t.Errorf("manager.py missing %q", want)
		}
	}
	if strings.Index(mgr, "importlib.reload(abletonosc.patch_common)") >= strings.Index(mgr, "importlib.reload(abletonosc.master)") {
		t.Errorf("patch_common must reload before master")
	}

	initBytes, err := os.ReadFile(filepath.Join(root, "abletonosc", "__init__.py"))
	if err != nil {
		t.Fatal(err)
	}
	initText := string(initBytes)
	if !strings.Contains(initText, "from . import patch_common") {
		t.Errorf("__init__.py missing patch_common import")
	}
	for _, h := range Handlers() {
		want := "from ." + h.Module + " import " + h.Class
		if !strings.Contains(initText, want) {
			t.Errorf("__init__.py missing %q", want)
		}
	}

	// Second run must be a complete no-op.
	res2, err := Install(Options{Source: fakeSourceFS(), Target: root})
	if err != nil {
		t.Fatalf("Install idempotent re-run failed: %v", err)
	}
	if res2.ManagerPatched || res2.InitPatched || len(res2.FilesWritten) != 0 {
		t.Fatalf("expected no-op on re-run, got %+v", res2)
	}
	if len(res2.FilesUnchanged) != len(ReloadModules()) {
		t.Fatalf("expected all %d files unchanged, got %v", len(ReloadModules()), res2.FilesUnchanged)
	}
}

func TestInstallUpgradesLegacyPatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	legacyInit := stockInit + "from .browser import BrowserHandler\nfrom .master import MasterHandler\n"
	makeFakeAbletonOSC(t, root, legacyPatchedManager, legacyInit)

	res, err := Install(Options{Source: fakeSourceFS(), Target: root})
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	if !res.ManagerPatched || !res.InitPatched {
		t.Fatalf("expected upgrade to patch manager and init, got %+v", res)
	}
	mgrBytes, err := os.ReadFile(filepath.Join(root, "manager.py"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := string(mgrBytes)
	for _, h := range Handlers() {
		if c := strings.Count(mgr, "abletonosc."+h.Class+"(self),"); c != 1 {
			t.Errorf("expected exactly 1 registration for %s, got %d", h.Class, c)
		}
	}
	if strings.Index(mgr, "importlib.reload(abletonosc.patch_common)") >= strings.Index(mgr, "importlib.reload(abletonosc.browser)") {
		t.Errorf("expected patch_common reload before browser on upgrade")
	}
}

func TestInstallDryRunLeavesDiskUntouched(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	makeFakeAbletonOSC(t, root, stockManager, stockInit)

	res, err := Install(Options{Source: fakeSourceFS(), Target: root, DryRun: true})
	if err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	if !res.DryRun || !res.ManagerPatched || !res.InitPatched || len(res.FilesWritten) != len(ReloadModules()) {
		t.Fatalf("unexpected dry-run result: %+v", res)
	}

	if got, _ := os.ReadFile(filepath.Join(root, "manager.py")); string(got) != stockManager {
		t.Errorf("dry-run modified manager.py")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "abletonosc", "__init__.py")); string(got) != stockInit {
		t.Errorf("dry-run modified __init__.py")
	}
	if _, err := os.Stat(filepath.Join(root, "abletonosc", "browser.py")); !os.IsNotExist(err) {
		t.Errorf("dry-run created browser.py")
	}
}

func TestInstallMissingAnchorsFailsWithoutPartialWrites(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		manager string
	}{
		{
			name:    "missing_handler_anchor",
			manager: strings.ReplaceAll(stockManager, HandlerAnchor, "abletonosc.OtherHandler(self),"),
		},
		{
			name:    "missing_reload_anchor",
			manager: strings.ReplaceAll(stockManager, ReloadAnchor, "importlib.reload(abletonosc.other)"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			makeFakeAbletonOSC(t, root, tc.manager, stockInit)

			_, err := Install(Options{Source: fakeSourceFS(), Target: root})
			if !errors.Is(err, ErrMissingAnchor) {
				t.Fatalf("expected ErrMissingAnchor, got %v", err)
			}
			// Nothing should have been copied or patched.
			if _, statErr := os.Stat(filepath.Join(root, "abletonosc", "browser.py")); !os.IsNotExist(statErr) {
				t.Errorf("expected no files written on anchor error")
			}
			if got, _ := os.ReadFile(filepath.Join(root, "abletonosc", "__init__.py")); string(got) != stockInit {
				t.Errorf("expected __init__.py untouched on anchor error")
			}
		})
	}
}

func TestInstallInvalidTarget(t *testing.T) {
	t.Parallel()
	_, err := Install(Options{Source: fakeSourceFS(), Target: t.TempDir()})
	if !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("expected ErrInvalidTarget, got %v", err)
	}
}

func TestInstallAutoDetectsTarget(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	detectedDir := filepath.Join(home, "Music", "Ableton", "User Library", "Remote Scripts", "AbletonOSC")
	makeFakeAbletonOSC(t, detectedDir, stockManager, stockInit)

	res, err := Install(Options{
		Source:  fakeSourceFS(),
		HomeDir: home,
		GOOS:    "darwin",
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("auto-detect failed: %v", err)
	}
	if res.TargetDir != detectedDir {
		t.Fatalf("expected TargetDir %q, got %q", detectedDir, res.TargetDir)
	}
}

func TestInstallAutoDetectNotFound(t *testing.T) {
	t.Parallel()
	_, err := Install(Options{
		Source:  fakeSourceFS(),
		HomeDir: t.TempDir(),
		GOOS:    "darwin",
	})
	if !errors.Is(err, ErrTargetNotFound) {
		t.Fatalf("expected ErrTargetNotFound, got %v", err)
	}
}

func TestPatchManagerPreservesCRLF(t *testing.T) {
	t.Parallel()
	crlf := strings.ReplaceAll(stockManager, "\n", "\r\n")
	patched, changed, err := PatchManagerText(crlf)
	if err != nil || !changed {
		t.Fatalf("expected changed=true, err=nil; got changed=%v err=%v", changed, err)
	}
	if strings.Contains(strings.ReplaceAll(patched, "\r\n", ""), "\n") {
		t.Errorf("found bare LF in CRLF-patched manager.py")
	}
}

func TestAccessorsReturnDefensiveCopies(t *testing.T) {
	t.Parallel()
	mods := ReloadModules()
	origMod := mods[0]
	mods[0] = "mutated"
	if got := ReloadModules()[0]; got != origMod {
		t.Fatalf("ReloadModules() was mutated: got %q, want %q", got, origMod)
	}

	handlers := Handlers()
	origHandler := handlers[0]
	handlers[0] = HandlerSpec{Module: "mutated", Class: "Mutated"}
	if got := Handlers()[0]; got != origHandler {
		t.Fatalf("Handlers() was mutated: got %+v, want %+v", got, origHandler)
	}
}
