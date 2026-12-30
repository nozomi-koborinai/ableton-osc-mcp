package patchinstall

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
)

const (
	// HandlerAnchor is the stock AbletonOSC manager.py line after which patch handlers are registered.
	HandlerAnchor = "abletonosc.DeviceHandler(self),"
	// ReloadAnchor is the stock AbletonOSC manager.py line after which patch modules are reloaded.
	ReloadAnchor = "importlib.reload(abletonosc.device)"
)

// HandlerSpec pairs a Remote Script Python module name with its handler class name.
type HandlerSpec struct {
	Module string
	Class  string
}

// patchReloadModules lists the patch modules reloaded by manager.py in order.
// patch_common must reload before handler modules that import from it.
var patchReloadModules = []string{
	"patch_common",
	"browser",
	"device_ext",
	"simpler",
	"envelope",
	"arrangement",
	"mixer_db",
	"master",
}

// patchHandlers lists the modular handler classes registered in manager.py and abletonosc/__init__.py.
var patchHandlers = []HandlerSpec{
	{Module: "browser", Class: "BrowserHandler"},
	{Module: "device_ext", Class: "DeviceExtHandler"},
	{Module: "simpler", Class: "SimplerHandler"},
	{Module: "envelope", Class: "EnvelopeHandler"},
	{Module: "arrangement", Class: "ArrangementHandler"},
	{Module: "mixer_db", Class: "MixerDBHandler"},
	{Module: "master", Class: "MasterHandler"},
}

// ReloadModules returns a defensive copy of the patch modules reloaded by manager.py in order.
func ReloadModules() []string {
	return slices.Clone(patchReloadModules)
}

// Handlers returns a defensive copy of the modular handler classes registered in manager.py.
func Handlers() []HandlerSpec {
	return slices.Clone(patchHandlers)
}

var (
	// ErrInvalidTarget indicates the target directory does not look like an AbletonOSC install.
	ErrInvalidTarget = errors.New("not a valid AbletonOSC install directory")
	// ErrMissingAnchor indicates manager.py is missing an expected stock AbletonOSC anchor line.
	ErrMissingAnchor = errors.New("missing expected AbletonOSC anchor in manager.py")
	// ErrTargetNotFound indicates auto-detection could not locate AbletonOSC.
	ErrTargetNotFound = errors.New("could not auto-detect AbletonOSC directory")
)

// Options configures a patch installation run.
type Options struct {
	// Source holds the embedded Remote Script Python files (patch_common.py, browser.py, ...).
	Source fs.FS
	// Target is the AbletonOSC root directory. When empty, DefaultCandidateDirs is searched.
	Target string
	// DryRun computes and validates all changes without writing any files.
	DryRun bool
	// HomeDir overrides os.UserHomeDir for testing auto-detection and ~ expansion.
	HomeDir string
	// GOOS overrides runtime.GOOS for testing platform candidate ordering.
	GOOS string
}

// Result summarizes what Install did (or would do when DryRun is true).
type Result struct {
	TargetDir      string
	DryRun         bool
	FilesWritten   []string
	FilesUnchanged []string
	ManagerPatched bool
	InitPatched    bool
}

// DefaultCandidateDirs returns standard Ableton User Library locations for AbletonOSC.
func DefaultCandidateDirs(homeDir, goos string) []string {
	if homeDir == "" {
		return nil
	}
	macPath := filepath.Join(homeDir, "Music", "Ableton", "User Library", "Remote Scripts", "AbletonOSC")
	winPath := filepath.Join(homeDir, "Documents", "Ableton", "User Library", "Remote Scripts", "AbletonOSC")
	if goos == "windows" {
		return []string{winPath, macPath}
	}
	return []string{macPath, winPath}
}

// DetectTarget returns the first candidate directory containing manager.py and abletonosc/__init__.py.
func DetectTarget(homeDir, goos string) (string, error) {
	candidates := DefaultCandidateDirs(homeDir, goos)
	for _, dir := range candidates {
		if isAbletonOSCDir(dir) {
			return dir, nil
		}
	}
	return "", fmt.Errorf(
		"%w (searched: %s); pass --target /path/to/AbletonOSC or install stock AbletonOSC first",
		ErrTargetNotFound,
		strings.Join(candidates, ", "),
	)
}

func isAbletonOSCDir(dir string) bool {
	return isRegularFile(filepath.Join(dir, "manager.py")) &&
		isRegularFile(filepath.Join(dir, "abletonosc", "__init__.py"))
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func expandHome(path, homeDir string) string {
	if path == "~" && homeDir != "" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if homeDir != "" {
			return filepath.Join(homeDir, path[2:])
		}
	}
	return path
}

func detectNewline(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func splitLines(text string) ([]string, string, bool) {
	nl := detectNewline(text)
	trailing := strings.HasSuffix(text, "\n")
	trimmed := strings.TrimSuffix(text, nl)
	if trimmed == "" && text == "" {
		return nil, nl, false
	}
	// Normalize any lone \r\n if mixed; split on \n after stripping \r for clean line handling.
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	if trailing {
		norm = strings.TrimSuffix(norm, "\n")
	}
	if norm == "" {
		return []string{}, nl, trailing
	}
	return strings.Split(norm, "\n"), nl, trailing
}

func findAnchorLine(lines []string, needle string) int {
	for i, line := range lines {
		if strings.Contains(line, needle) {
			return i
		}
	}
	return -1
}

func leadingIndent(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	return line[:len(line)-len(trimmed)]
}

func insertAfterOrdered(lines []string, anchor string, entries []string, desc string) ([]string, bool, error) {
	anchorIdx := findAnchorLine(lines, anchor)
	if anchorIdx < 0 {
		return nil, false, fmt.Errorf(
			"%w: %s (%q) not found; upstream AbletonOSC may have changed its layout",
			ErrMissingAnchor, desc, anchor,
		)
	}

	indent := leadingIndent(lines[anchorIdx])
	out := append([]string(nil), lines...)
	changed := false
	prevNeedle := anchor

	for _, entry := range entries {
		if findAnchorLine(out, entry) >= 0 {
			prevNeedle = entry
			continue
		}
		prevIdx := findAnchorLine(out, prevNeedle)
		if prevIdx < 0 {
			prevIdx = findAnchorLine(out, anchor)
		}
		insertAt := prevIdx + 1
		out = append(out, "")
		copy(out[insertAt+1:], out[insertAt:])
		out[insertAt] = indent + entry
		changed = true
		prevNeedle = entry
	}
	return out, changed, nil
}

// PatchManagerText returns the patched manager.py content and whether any lines were added.
// It fails with ErrMissingAnchor if either stock anchor is absent.
func PatchManagerText(text string) (string, bool, error) {
	lines, nl, trailing := splitLines(text)

	handlerEntries := make([]string, 0, len(patchHandlers))
	for _, h := range patchHandlers {
		handlerEntries = append(handlerEntries, fmt.Sprintf("abletonosc.%s(self),", h.Class))
	}
	reloadEntries := make([]string, 0, len(patchReloadModules))
	for _, mod := range patchReloadModules {
		reloadEntries = append(reloadEntries, fmt.Sprintf("importlib.reload(abletonosc.%s)", mod))
	}

	lines, handlersChanged, err := insertAfterOrdered(lines, HandlerAnchor, handlerEntries, "init_api DeviceHandler registration")
	if err != nil {
		return "", false, err
	}
	lines, reloadsChanged, err := insertAfterOrdered(lines, ReloadAnchor, reloadEntries, "reload_imports device reload")
	if err != nil {
		return "", false, err
	}

	if !handlersChanged && !reloadsChanged {
		return text, false, nil
	}

	result := strings.Join(lines, nl)
	if trailing {
		result += nl
	}
	return result, true, nil
}

// PatchInitText returns the patched abletonosc/__init__.py content and whether any imports were added.
func PatchInitText(text string) (string, bool) {
	lines, nl, _ := splitLines(text)

	required := make([]string, 0, 1+len(patchHandlers))
	required = append(required, "from . import patch_common")
	for _, h := range patchHandlers {
		required = append(required, fmt.Sprintf("from .%s import %s", h.Module, h.Class))
	}

	existing := make(map[string]bool, len(lines))
	for _, line := range lines {
		existing[strings.TrimSpace(line)] = true
	}

	var missing []string
	for _, stmt := range required {
		if !existing[stmt] {
			missing = append(missing, stmt)
		}
	}
	if len(missing) == 0 {
		return text, false
	}

	out := append(append([]string(nil), lines...), missing...)
	return strings.Join(out, nl) + nl, true
}

// Install copies the embedded Python patch files into AbletonOSC and patches manager.py + __init__.py.
func Install(opts Options) (Result, error) {
	if opts.Source == nil {
		return Result{}, errors.New("patch source filesystem is required")
	}

	homeDir := opts.HomeDir
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}

	target := strings.TrimSpace(opts.Target)
	if target == "" {
		detected, err := DetectTarget(homeDir, goos)
		if err != nil {
			return Result{}, err
		}
		target = detected
	} else {
		target = expandHome(target, homeDir)
	}

	absTarget, err := filepath.Abs(target)
	if err != nil {
		return Result{}, fmt.Errorf("resolve target path: %w", err)
	}

	managerPath := filepath.Join(absTarget, "manager.py")
	initPath := filepath.Join(absTarget, "abletonosc", "__init__.py")
	if !isRegularFile(managerPath) || !isRegularFile(initPath) {
		return Result{}, fmt.Errorf("%w: %s (expected manager.py and abletonosc/__init__.py)", ErrInvalidTarget, absTarget)
	}

	// Validate manager.py anchors before writing anything so failures never leave partial installs.
	managerBytes, err := os.ReadFile(managerPath)
	if err != nil {
		return Result{}, fmt.Errorf("read manager.py: %w", err)
	}
	patchedManager, managerChanged, err := PatchManagerText(string(managerBytes))
	if err != nil {
		return Result{}, err
	}

	initBytes, err := os.ReadFile(initPath)
	if err != nil {
		return Result{}, fmt.Errorf("read abletonosc/__init__.py: %w", err)
	}
	patchedInit, initChanged := PatchInitText(string(initBytes))

	entries, err := fs.ReadDir(opts.Source, ".")
	if err != nil {
		return Result{}, fmt.Errorf("read embedded patch files: %w", err)
	}

	type filePlan struct {
		name    string
		content []byte
		write   bool
	}
	var plans []filePlan
	foundModules := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".py") {
			continue
		}
		content, err := fs.ReadFile(opts.Source, entry.Name())
		if err != nil {
			return Result{}, fmt.Errorf("read embedded %s: %w", entry.Name(), err)
		}
		destPath := filepath.Join(absTarget, "abletonosc", entry.Name())
		existing, readErr := os.ReadFile(destPath)
		needsWrite := readErr != nil || !bytes.Equal(existing, content)
		plans = append(plans, filePlan{
			name:    entry.Name(),
			content: content,
			write:   needsWrite,
		})
		foundModules[strings.TrimSuffix(entry.Name(), ".py")] = true
	}

	for _, mod := range patchReloadModules {
		if !foundModules[mod] {
			return Result{}, fmt.Errorf("embedded patch source missing required module %s.py", mod)
		}
	}

	sort.Slice(plans, func(i, j int) bool { return plans[i].name < plans[j].name })

	res := Result{
		TargetDir:      absTarget,
		DryRun:         opts.DryRun,
		ManagerPatched: managerChanged,
		InitPatched:    initChanged,
	}
	for _, p := range plans {
		if p.write {
			res.FilesWritten = append(res.FilesWritten, p.name)
		} else {
			res.FilesUnchanged = append(res.FilesUnchanged, p.name)
		}
	}

	if opts.DryRun {
		return res, nil
	}

	for _, p := range plans {
		if !p.write {
			continue
		}
		destPath := filepath.Join(absTarget, "abletonosc", p.name)
		if err := os.WriteFile(destPath, p.content, 0o644); err != nil {
			return Result{}, fmt.Errorf("write %s: %w", destPath, err)
		}
	}
	if initChanged {
		if err := os.WriteFile(initPath, []byte(patchedInit), 0o644); err != nil {
			return Result{}, fmt.Errorf("write %s: %w", initPath, err)
		}
	}
	if managerChanged {
		if err := os.WriteFile(managerPath, []byte(patchedManager), 0o644); err != nil {
			return Result{}, fmt.Errorf("write %s: %w", managerPath, err)
		}
	}

	return res, nil
}
