package tools

import (
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// Deps carries everything the tool constructors need.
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
		// Song / Transport
		newAbletonTest(c),
		newAbletonPreviewDestructive(c),
		newAbletonDiagnose(c, deps.Diagnose),
		newAbletonGetTempo(c),
		newAbletonSetTempo(c),
		newAbletonPlay(c),
		newAbletonStop(c),
		newAbletonStopAllClips(c),
		newAbletonSetSongKey(c),
		newAbletonSetMetronome(c),
		newAbletonGetSessionSnapshot(c),

		// Tracks
		newAbletonGetTrackNames(c),
		newAbletonGetTrackDevices(c),
		newAbletonCreateMidiTrack(c),
		newAbletonCreateAudioTrack(c),
		newAbletonDuplicateTrack(c),
		newAbletonDeleteTrack(c),
		newAbletonSetTrackName(c),
		newAbletonMuteTrack(c),
		newAbletonSoloTrack(c),
		newAbletonSetTrackVolume(c),
		newAbletonArmTrack(c),
		newAbletonGetTrackInputRouting(c),
		newAbletonSetTrackInputRouting(c),
		newAbletonSetMonitoring(c),
		newAbletonDuplicateTrackForProcessing(c),
		newAbletonGetReturnTracks(c),
		newAbletonCreateReturnTrack(c),
		newAbletonGetTrackSends(c),
		newAbletonSetTrackSend(c),
		newAbletonGetDeviceSidechain(c),
		newAbletonSetDeviceSidechain(c),

		// Clip notation — the only way to read or change note content
		newAbletonClipRead(c),
		newAbletonClipWrite(c),

		// Clips
		newAbletonFireClipSlot(c),
		newAbletonStopClip(c),
		newAbletonDuplicateClipTo(c),
		newAbletonDeleteClip(c),
		newAbletonGetClipProperties(c),
		newAbletonSetClipPitch(c),
		newAbletonSetClipWarp(c),
		newAbletonSetClipRegion(c),
		newAbletonExtractClipRegion(c),
		newAbletonGetClipEnvelope(c),
		newAbletonSetClipEnvelopeSteps(c),
		newAbletonClearClipEnvelope(c),
		newAbletonMatchClipTempo(c),
		newAbletonAnalyzeLocalAudio(deps.ReferenceStore),
		newAbletonFinalizeAudio(),
		newAbletonAnalyzeAudioURL(deps.ReferenceStore),
		newAbletonListReferenceProfiles(deps.ReferenceStore),
		newAbletonChopDraft(),
		newAbletonAudition(c),

		// Scenes
		newAbletonFireScene(c),
		newAbletonGetSceneNames(c),
		newAbletonSetSceneName(c),
		newAbletonCreateNamedScenes(c),
		newAbletonSetSceneClipPresence(c),
		newAbletonCreateSceneEnergyVariation(c),
		newAbletonGetSoundingSnapshot(c),

		// Devices / Browser
		newAbletonGetDeviceParameters(c),
		newAbletonSetDeviceParameter(c),
		newAbletonSetDeviceParameterString(c),
		newAbletonDeleteDevice(c),
		newAbletonGetSimpler(c),
		newAbletonSetSimplerPlaybackMode(c),
		newAbletonSetSimplerSlicing(c),
		newAbletonGetSimplerSlices(c),
		newAbletonSaveSlicePreset(c, deps.SlicePresetStore),
		newAbletonLoadSlicePreset(c, deps.SlicePresetStore),
		newAbletonListSlicePresets(deps.SlicePresetStore),
		newAbletonApplyDeviceIntent(c, deps.IntentStore),
		newAbletonListIntents(deps.IntentStore),
		newAbletonFindBrowserItem(c),
		newAbletonListBrowserFolder(c),
		newAbletonLoadBrowserItem(c),
		newAbletonLoadBrowserPath(c),
		newAbletonLoadDevicePreset(c),
		newAbletonGetSpliceLibrary(deps.Splice),
		newAbletonSearchSpliceSamples(deps.Splice),
		newAbletonLoadSpliceSample(c, deps.Splice),

		// Mix bus / Master
		newAbletonGetTrackMeter(c),
		newAbletonGetMasterMeter(c),
		newAbletonGetMasterVolume(c),
		newAbletonSetMasterVolume(c),
		newAbletonGetMasterDevices(c),
		newAbletonGetMasterDeviceParameters(c),
		newAbletonSetMasterDeviceParameter(c),
		newAbletonLoadOnMaster(c),
		newAbletonAutogainTracks(c),
		newAbletonCaptureMixSnapshot(c),
		newAbletonRestoreMixSnapshot(c),

		// Bounce / Session Record
		newAbletonGetSessionRecord(c),
		newAbletonSetSessionRecord(c),
		newAbletonBounceSessionPass(c),
		newAbletonWriteArrangement(c),
		newAbletonGetArrangement(c),
		newAbletonMeasureMix(c, deps.ReferenceStore),

		// Recipes
		newAbletonSetupDrumTrack(c),
		newAbletonCompareABVariation(c),

		// A/B comparison feedback
		newAbletonRecordVariationPreference(deps.TasteStore),
		newAbletonRecordAuditionChoice(deps.TasteStore),
		newAbletonGetTasteProfile(deps.TasteStore),

		// Raw OSC
		newAbletonOscSend(tr),
	}
}
