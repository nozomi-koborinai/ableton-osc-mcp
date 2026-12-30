package tools

import (
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// Deps carries everything the tool and resource constructors need.
type Deps struct {
	Live             *live.Client
	Transport        osc.Transport
	TasteStore       TasteStore
	ReferenceStore   ReferenceStore
	IntentStore      IntentStore
	SlicePresetStore SlicePresetStore
	Diagnose         DiagnoseSettings
	Splice           SpliceLibrarySettings
}

// Register builds every MCP tool and returns them in a stable order.
func Register(deps Deps) []mcpserver.Tool {
	c := deps.Live
	if c == nil && deps.Transport != nil {
		c = live.New(deps.Transport)
	}
	tr := deps.Transport
	if tr == nil && c != nil {
		tr = c.Transport()
	}
	return []mcpserver.Tool{
		// Diagnostics & Session Overview
		newAbletonDiagnose(c, deps.Diagnose),
		newAbletonSnapshot(c),

		// Song & Transport
		newAbletonTransport(c),
		newAbletonSong(c),

		// Tracks
		newAbletonTrackCreate(c),
		newAbletonTrackState(c),
		newAbletonTrackManage(c),

		// Mixer, Sends, Metering & Master (unified via track_index=-1)
		newAbletonMixerLevel(c),
		newAbletonMeter(c),
		newAbletonMixSnapshot(c),
		newAbletonAutogain(c),

		// Clips, Notation & Envelopes
		newAbletonClipRead(c),
		newAbletonClipWrite(c),
		newAbletonClipAction(c),
		newAbletonClipProperties(c),
		newAbletonClipExtractRegion(c),
		newAbletonClipEnvelope(c),
		newAbletonChopDraft(),

		// Scenes
		newAbletonSceneFire(c),
		newAbletonSceneManage(c),

		// Devices, Sidechain, Intents & Simpler (unified Track/Master)
		newAbletonDevices(c),
		newAbletonDeviceParams(c),
		newAbletonDeviceSidechain(c),
		newAbletonDeviceIntent(c, deps.IntentStore),
		newAbletonSimpler(c),
		newAbletonSlicePreset(c, deps.SlicePresetStore),

		// Browser & Local Splice Library
		newAbletonBrowserBrowse(c),
		newAbletonBrowserLoad(c),
		newAbletonSpliceSearch(deps.Splice),
		newAbletonSpliceLoad(c, deps.Splice),

		// Arrangement, Recording & Measurement
		newAbletonGetArrangement(c),
		newAbletonWriteArrangement(c),
		newAbletonBounceSessionPass(c),
		newAbletonMeasureMix(c, deps.ReferenceStore),

		// Audition, Variations, Recipes & Taste Profile
		newAbletonAudition(c),
		newAbletonCompareABVariation(c),
		newAbletonSetupDrumTrack(c),
		newAbletonTaste(deps.TasteStore),

		// Offline / Reference Audio Analysis & Delivery Finalize
		newAbletonAnalyzeAudio(deps.ReferenceStore),
		newAbletonReferenceProfiles(deps.ReferenceStore),
		newAbletonFinalizeAudio(),

		// Raw OSC Escape Hatch
		newAbletonOscSend(tr),
	}
}
