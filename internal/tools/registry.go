package tools

import (
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// Deps carries everything the tool constructors need.
type Deps struct {
	Client         *abletonosc.Client
	TasteStore     tasteStore
	ReferenceStore referenceStore
	Diagnose       DiagnoseSettings
	Splice         SpliceLibrarySettings
}

// Register builds every MCP tool and returns them in a stable order.
func Register(deps Deps) []mcpserver.Tool {
	c := deps.Client
	return []mcpserver.Tool{
		// Song / Transport
		NewAbletonTest(c),
		NewAbletonPreviewDestructive(c),
		NewAbletonDiagnose(c, deps.Diagnose),
		NewAbletonGetTempo(c),
		NewAbletonSetTempo(c),
		NewAbletonPlay(c),
		NewAbletonStop(c),
		NewAbletonStopAllClips(c),
		NewAbletonSetSongKey(c),
		NewAbletonSetMetronome(c),
		NewAbletonGetSessionSnapshot(c),

		// Tracks
		NewAbletonGetTrackNames(c),
		NewAbletonGetTrackDevices(c),
		NewAbletonCreateMidiTrack(c),
		NewAbletonCreateAudioTrack(c),
		NewAbletonDuplicateTrack(c),
		NewAbletonDeleteTrack(c),
		NewAbletonSetTrackName(c),
		NewAbletonMuteTrack(c),
		NewAbletonSoloTrack(c),
		NewAbletonSetTrackVolume(c),
		NewAbletonArmTrack(c),
		NewAbletonGetTrackInputRouting(c),
		NewAbletonSetTrackInputRouting(c),
		NewAbletonSetMonitoring(c),
		NewAbletonDuplicateTrackForProcessing(c),
		NewAbletonGetReturnTracks(c),
		NewAbletonCreateReturnTrack(c),
		NewAbletonGetTrackSends(c),
		NewAbletonSetTrackSend(c),
		NewAbletonGetDeviceSidechain(c),
		NewAbletonSetDeviceSidechain(c),

		// Clip notation — the only way to read or change note content
		NewAbletonClipRead(c),
		NewAbletonClipWrite(c),

		// Clips
		NewAbletonFireClipSlot(c),
		NewAbletonStopClip(c),
		NewAbletonDuplicateClipTo(c),
		NewAbletonDeleteClip(c),
		NewAbletonGetClipProperties(c),
		NewAbletonSetClipPitch(c),
		NewAbletonSetClipWarp(c),
		NewAbletonSetClipRegion(c),
		NewAbletonExtractClipRegion(c),
		NewAbletonGetClipEnvelope(c),
		NewAbletonSetClipEnvelopeSteps(c),
		NewAbletonClearClipEnvelope(c),
		NewAbletonMatchClipTempo(c),
		NewAbletonAnalyzeLocalAudio(deps.ReferenceStore),
		NewAbletonFinalizeAudio(),
		NewAbletonAnalyzeAudioURL(deps.ReferenceStore),
		NewAbletonListReferenceProfiles(deps.ReferenceStore),
		NewAbletonChopDraft(),
		NewAbletonAudition(c),

		// Scenes
		NewAbletonFireScene(c),
		NewAbletonGetSceneNames(c),
		NewAbletonSetSceneName(c),
		NewAbletonCreateNamedScenes(c),
		NewAbletonSetSceneClipPresence(c),
		NewAbletonCreateSceneEnergyVariation(c),
		NewAbletonGetSoundingSnapshot(c),

		// Devices / Browser
		NewAbletonGetDeviceParameters(c),
		NewAbletonSetDeviceParameter(c),
		NewAbletonSetDeviceParameterString(c),
		NewAbletonDeleteDevice(c),
		NewAbletonGetSimpler(c),
		NewAbletonSetSimplerPlaybackMode(c),
		NewAbletonSetSimplerSlicing(c),
		NewAbletonGetSimplerSlices(c),
		NewAbletonSaveSlicePreset(c),
		NewAbletonLoadSlicePreset(c),
		NewAbletonListSlicePresets(),
		NewAbletonApplyDeviceIntent(c),
		NewAbletonListIntents(),
		NewAbletonFindBrowserItem(c),
		NewAbletonListBrowserFolder(c),
		NewAbletonLoadBrowserItem(c),
		NewAbletonLoadBrowserPath(c),
		NewAbletonLoadDevicePreset(c),
		NewAbletonGetSpliceLibrary(deps.Splice),
		NewAbletonSearchSpliceSamples(deps.Splice),
		NewAbletonLoadSpliceSample(c, deps.Splice),

		// Mix bus / Master
		NewAbletonGetTrackMeter(c),
		NewAbletonGetMasterMeter(c),
		NewAbletonGetMasterVolume(c),
		NewAbletonSetMasterVolume(c),
		NewAbletonGetMasterDevices(c),
		NewAbletonGetMasterDeviceParameters(c),
		NewAbletonSetMasterDeviceParameter(c),
		NewAbletonLoadOnMaster(c),
		NewAbletonAutogainTracks(c),
		NewAbletonCaptureMixSnapshot(c),
		NewAbletonRestoreMixSnapshot(c),

		// Bounce / Session Record
		NewAbletonGetSessionRecord(c),
		NewAbletonSetSessionRecord(c),
		NewAbletonBounceSessionPass(c),
		NewAbletonWriteArrangement(c),
		NewAbletonGetArrangement(c),
		NewAbletonMeasureMix(c, deps.ReferenceStore),

		// Recipes
		NewAbletonSetupDrumTrack(c),
		NewAbletonCompareABVariation(c),

		// A/B comparison feedback
		NewAbletonRecordVariationPreference(deps.TasteStore),
		NewAbletonRecordAuditionChoice(deps.TasteStore),
		NewAbletonGetTasteProfile(deps.TasteStore),

		// Raw OSC
		NewAbletonOscSend(c),
	}
}
