package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	// Clear any env vars that might be set.
	for _, key := range []string{
		"ABLETON_OSC_HOST",
		"ABLETON_OSC_PORT",
		"ABLETON_OSC_CLIENT_HOST",
		"ABLETON_OSC_CLIENT_PORT",
		"ABLETON_OSC_TIMEOUT_MS",
		"ABLETON_OSC_TASTE_PROFILE_PATH",
		"ABLETON_OSC_REFERENCE_PROFILES_PATH",
		"ABLETON_OSC_INTENTS_DIR",
		"ABLETON_OSC_SLICE_PRESETS_DIR",
		"ABLETON_OSC_SPLICE_PATH",
	} {
		t.Setenv(key, "")
	}

	cfg := Load()

	if cfg.AbletonHost != "127.0.0.1" {
		t.Errorf("AbletonHost = %q, want %q", cfg.AbletonHost, "127.0.0.1")
	}
	if cfg.AbletonPort != 11000 {
		t.Errorf("AbletonPort = %d, want %d", cfg.AbletonPort, 11000)
	}
	if cfg.AbletonClientHost != "" {
		t.Errorf("AbletonClientHost = %q, want empty", cfg.AbletonClientHost)
	}
	if cfg.AbletonClientPort != 11001 {
		t.Errorf("AbletonClientPort = %d, want %d", cfg.AbletonClientPort, 11001)
	}
	if cfg.Timeout != 500*time.Millisecond {
		t.Errorf("Timeout = %v, want %v", cfg.Timeout, 500*time.Millisecond)
	}
	if !strings.HasSuffix(cfg.TasteProfilePath, filepath.Join("ableton-osc-mcp", "taste-profile.json")) {
		t.Errorf("TasteProfilePath = %q", cfg.TasteProfilePath)
	}
	if !strings.HasSuffix(cfg.ReferenceProfilesPath, filepath.Join("ableton-osc-mcp", "reference-profiles.json")) {
		t.Errorf("ReferenceProfilesPath = %q", cfg.ReferenceProfilesPath)
	}
	if !strings.HasSuffix(cfg.IntentsDir, filepath.Join("ableton-osc-mcp", "intents")) {
		t.Errorf("IntentsDir = %q", cfg.IntentsDir)
	}
	if !strings.HasSuffix(cfg.SlicePresetsDir, filepath.Join("ableton-osc-mcp", "slice-presets")) {
		t.Errorf("SlicePresetsDir = %q", cfg.SlicePresetsDir)
	}
	if cfg.SplicePath != "" {
		t.Errorf("SplicePath = %q, want empty (auto-detect)", cfg.SplicePath)
	}
}

func TestLoadFromEnv(t *testing.T) {
	t.Setenv("ABLETON_OSC_HOST", "192.168.1.100")
	t.Setenv("ABLETON_OSC_PORT", "12000")
	t.Setenv("ABLETON_OSC_CLIENT_HOST", "0.0.0.0")
	t.Setenv("ABLETON_OSC_CLIENT_PORT", "12001")
	t.Setenv("ABLETON_OSC_TIMEOUT_MS", "1000")
	t.Setenv("ABLETON_OSC_TASTE_PROFILE_PATH", "/tmp/taste-profile.json")
	t.Setenv("ABLETON_OSC_REFERENCE_PROFILES_PATH", "/tmp/my-refs.json")
	t.Setenv("ABLETON_OSC_INTENTS_DIR", "/tmp/my-intents")
	t.Setenv("ABLETON_OSC_SLICE_PRESETS_DIR", "/tmp/my-presets")
	t.Setenv("ABLETON_OSC_SPLICE_PATH", "/tmp/Splice")

	cfg := Load()

	if cfg.AbletonHost != "192.168.1.100" {
		t.Errorf("AbletonHost = %q, want %q", cfg.AbletonHost, "192.168.1.100")
	}
	if cfg.AbletonPort != 12000 {
		t.Errorf("AbletonPort = %d, want %d", cfg.AbletonPort, 12000)
	}
	if cfg.AbletonClientHost != "0.0.0.0" {
		t.Errorf("AbletonClientHost = %q, want %q", cfg.AbletonClientHost, "0.0.0.0")
	}
	if cfg.AbletonClientPort != 12001 {
		t.Errorf("AbletonClientPort = %d, want %d", cfg.AbletonClientPort, 12001)
	}
	if cfg.Timeout != 1000*time.Millisecond {
		t.Errorf("Timeout = %v, want %v", cfg.Timeout, 1000*time.Millisecond)
	}
	if cfg.TasteProfilePath != "/tmp/taste-profile.json" {
		t.Errorf("TasteProfilePath = %q, want custom path", cfg.TasteProfilePath)
	}
	if cfg.ReferenceProfilesPath != "/tmp/my-refs.json" {
		t.Errorf("ReferenceProfilesPath = %q, want /tmp/my-refs.json", cfg.ReferenceProfilesPath)
	}
	if cfg.IntentsDir != "/tmp/my-intents" {
		t.Errorf("IntentsDir = %q, want /tmp/my-intents", cfg.IntentsDir)
	}
	if cfg.SlicePresetsDir != "/tmp/my-presets" {
		t.Errorf("SlicePresetsDir = %q, want /tmp/my-presets", cfg.SlicePresetsDir)
	}
	if cfg.SplicePath != "/tmp/Splice" {
		t.Errorf("SplicePath = %q, want /tmp/Splice", cfg.SplicePath)
	}
}

func TestLoadInvalidEnvFallsBackToDefaults(t *testing.T) {
	t.Setenv("ABLETON_OSC_PORT", "not-a-number")
	t.Setenv("ABLETON_OSC_TIMEOUT_MS", "-100")

	cfg := Load()

	if cfg.AbletonPort != 11000 {
		t.Errorf("AbletonPort = %d, want %d (default)", cfg.AbletonPort, 11000)
	}
	if cfg.Timeout != 500*time.Millisecond {
		t.Errorf("Timeout = %v, want %v (default)", cfg.Timeout, 500*time.Millisecond)
	}
}
