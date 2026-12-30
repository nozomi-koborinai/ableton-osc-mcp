package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/patchinstall"
)

func TestMaybeRunCLIZeroArgsStartsMCPServer(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	code, handled := maybeRunCLI(nil, &out, &errBuf)
	if handled || code != 0 || out.Len() != 0 || errBuf.Len() != 0 {
		t.Fatalf("zero-arg invocation must pass through to stdio MCP server; got code=%d handled=%v out=%q err=%q", code, handled, out.String(), errBuf.String())
	}
}

func TestMaybeRunCLIVersion(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"--version", "version", "-v"} {
		var out, errBuf bytes.Buffer
		code, handled := maybeRunCLI([]string{arg}, &out, &errBuf)
		if !handled || code != 0 {
			t.Fatalf("%s: expected handled=true code=0, got handled=%v code=%d", arg, handled, code)
		}
		if !strings.Contains(out.String(), "ableton-osc-mcp") || !strings.Contains(out.String(), version) {
			t.Errorf("%s: unexpected version output %q", arg, out.String())
		}
	}
}

func TestMaybeRunCLIInstallPatchUsesEmbeddedFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "abletonosc"), 0o755); err != nil {
		t.Fatal(err)
	}
	stockManager := `class Manager:
    def init_api(self):
        self.handlers = [
            abletonosc.DeviceHandler(self),
        ]

    def reload_imports(self):
        importlib.reload(abletonosc.device)
`
	if err := os.WriteFile(filepath.Join(root, "manager.py"), []byte(stockManager), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "abletonosc", "__init__.py"), []byte("from .device import DeviceHandler\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry-run first
	var out, errBuf bytes.Buffer
	code, handled := maybeRunCLI([]string{"install-patch", "--target", root, "--dry-run"}, &out, &errBuf)
	if !handled || code != 0 {
		t.Fatalf("dry-run failed: code=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "[dry-run]") {
		t.Errorf("expected [dry-run] marker in output: %s", out.String())
	}

	// Real install
	out.Reset()
	errBuf.Reset()
	code, handled = maybeRunCLI([]string{"install-patch", "--target", root}, &out, &errBuf)
	if !handled || code != 0 {
		t.Fatalf("install-patch failed: code=%d stderr=%s", code, errBuf.String())
	}

	// Verify all embedded files were copied into target/abletonosc/.
	sub, err := fs.Sub(remoteScriptFS, "remote-script/abletonosc")
	if err != nil {
		t.Fatal(err)
	}
	for _, mod := range patchinstall.PatchReloadModules {
		embedded, err := fs.ReadFile(sub, mod+".py")
		if err != nil {
			t.Fatalf("embedded %s.py missing: %v", mod, err)
		}
		installed, err := os.ReadFile(filepath.Join(root, "abletonosc", mod+".py"))
		if err != nil {
			t.Fatalf("installed %s.py missing: %v", mod, err)
		}
		if !bytes.Equal(embedded, installed) {
			t.Errorf("installed %s.py differs from embedded source", mod)
		}
	}
}

func TestMaybeRunCLIInstallPatchHelpExitsZero(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"--help", "-h"} {
		var out, errBuf bytes.Buffer
		code, handled := maybeRunCLI([]string{"install-patch", arg}, &out, &errBuf)
		if !handled || code != 0 {
			t.Fatalf("install-patch %s: expected handled=true code=0, got handled=%v code=%d", arg, handled, code)
		}
		if !strings.Contains(errBuf.String(), "Usage of install-patch") {
			t.Errorf("install-patch %s: expected usage text, got %q", arg, errBuf.String())
		}
	}
}

func TestMaybeRunCLIUnknownCommandExitsNonZero(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	code, handled := maybeRunCLI([]string{"bogus-cmd"}, &out, &errBuf)
	if !handled || code != 2 {
		t.Fatalf("expected handled=true code=2, got handled=%v code=%d", handled, code)
	}
}
