package main

import (
	"log"
	"os"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/config"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/preset"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/reference"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/taste"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/tools"
)

// These are injected at build time by GoReleaser.
// e.g. -ldflags "-X main.version=v0.1.0 -X main.commit=... -X main.date=..."
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if exitCode, handled := maybeRunCLI(os.Args[1:], os.Stdout, os.Stderr); handled {
		os.Exit(exitCode)
	}

	// MCP uses stdout, so logs go to stderr.
	log.SetOutput(os.Stderr)

	cfg := config.Load()

	log.Printf("Starting ableton-osc-mcp %s (commit=%s, date=%s)", version, commit, date)

	ableton, err := osc.NewClient(
		cfg.AbletonHost, cfg.AbletonPort, cfg.AbletonClientPort, cfg.Timeout,
		osc.WithLocalHost(cfg.AbletonClientHost),
	)
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		_ = ableton.Close()
	}()
	liveClient := live.New(ableton)

	tasteStore, err := taste.NewStore(cfg.TasteProfilePath)
	if err != nil {
		log.Fatal(err)
	}

	referenceStore, err := reference.NewStore(cfg.ReferenceProfilesPath)
	if err != nil {
		log.Fatal(err)
	}

	intentStore, err := intent.NewStore(cfg.IntentsDir)
	if err != nil {
		log.Fatal(err)
	}

	slicePresetStore, err := preset.NewStore(cfg.SlicePresetsDir)
	if err != nil {
		log.Fatal(err)
	}

	toolDeps := tools.Deps{
		Live:             liveClient,
		Transport:        ableton,
		TasteStore:       tasteStore,
		ReferenceStore:   referenceStore,
		IntentStore:      intentStore,
		SlicePresetStore: slicePresetStore,
		Diagnose: tools.DiagnoseSettings{
			Host:       cfg.AbletonHost,
			Port:       cfg.AbletonPort,
			ClientPort: cfg.AbletonClientPort,
			Timeout:    cfg.Timeout,
		},
		Splice: tools.SpliceLibrarySettings{ConfiguredPath: cfg.SplicePath},
	}
	toolList := tools.Register(toolDeps)
	resourceList := tools.RegisterResources(toolDeps)

	// Expose tools and read-only resources via MCP (stdio). The reply port is
	// bound on the first call and held for the length of each call; see osc.Client.Hold.
	s := mcpserver.New("ableton-osc-mcp", version, toolList,
		mcpserver.WithResources(resourceList),
		mcpserver.WithCallScope(ableton.Hold))
	if err := mcpserver.ServeStdio(s); err != nil {
		log.Fatal(err)
	}
}
