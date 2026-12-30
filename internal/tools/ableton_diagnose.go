package tools

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

type DiagnoseSettings struct {
	Host       string
	Port       int
	ClientPort int
	Timeout    time.Duration
}

type DiagnoseInput struct {
	Quick bool `json:"quick,omitempty" jsonschema:"If true, run only a fast /live/test connection ping without probing patches or feature capabilities"`
}

type DiagnoseConfigOutput struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	ClientPort int    `json:"client_port"`
	TimeoutMs  int    `json:"timeout_ms"`
}

type DiagnoseCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type LiveVersionInfo struct {
	Major int    `json:"major"`
	Minor int    `json:"minor"`
	Label string `json:"label" jsonschema:"e.g. 11.0 (bugfix not reported by Live's API)"`
}

type CapabilityInfo struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Detail   string `json:"detail"`
	NextStep string `json:"next_step,omitempty" jsonschema:"What to do when ok=false"`
}

type DiagnoseOutput struct {
	Ready           bool                 `json:"ready" jsonschema:"true when AbletonOSC, browser patch, and master patch all respond (or when quick=true and AbletonOSC responds)"`
	Connected       bool                 `json:"connected" jsonschema:"true when stock AbletonOSC /live/test responds"`
	ReplyPortBusy   bool                 `json:"reply_port_busy" jsonschema:"true when another process holds the UDP reply port, so nothing about Live or the patches could be checked"`
	BrowserPatch    bool                 `json:"browser_patch"`
	MasterPatch     bool                 `json:"master_patch"`
	LiveVersion     *LiveVersionInfo     `json:"live_version,omitempty"`
	Capabilities    []CapabilityInfo     `json:"capabilities" jsonschema:"Feature availability so agents can avoid unsupported paths before they fail"`
	Config          DiagnoseConfigOutput `json:"config"`
	Checks          []DiagnoseCheck      `json:"checks"`
	Recommendations []string             `json:"recommendations"`
}

func newAbletonDiagnose(client *live.Client, settings DiagnoseSettings) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DiagnoseInput, DiagnoseOutput]{
		Name:        "ableton_diagnose",
		Description: "Ableton Live: check AbletonOSC connectivity (set quick=true for a fast /live/test ping) or run a full diagnostic covering browser/master patches, Live version, and feature capabilities (e.g. create_audio_clip needs Live 12.0.5+).",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, in DiagnoseInput) (DiagnoseOutput, error) {
			return diagnoseAbleton(ctx, client, settings, in.Quick), nil
		},
	})
}

func diagnoseAbleton(ctx context.Context, client *live.Client, settings DiagnoseSettings, quick bool) DiagnoseOutput {
	timeout := settings.Timeout
	if timeout <= 0 {
		timeout = 500 * time.Millisecond
	}

	out := DiagnoseOutput{
		Config: DiagnoseConfigOutput{
			Host:       settings.Host,
			Port:       settings.Port,
			ClientPort: settings.ClientPort,
			TimeoutMs:  int(timeout / time.Millisecond),
		},
		Checks:          make([]DiagnoseCheck, 0, 4),
		Capabilities:    []CapabilityInfo{},
		Recommendations: []string{},
	}

	oscProbe, oscErr := client.ProbeAbletonOSC(ctx)
	out.Checks = append(out.Checks, DiagnoseCheck{Name: "ableton_osc", OK: oscProbe.OK, Detail: oscProbe.Detail})
	out.Connected = oscProbe.OK
	if errors.Is(oscErr, osc.ErrReplyPortInUse) {
		// Replies cannot arrive, so nothing below could tell a missing patch
		// from a busy port. Stop here rather than advise reinstalling things.
		out.ReplyPortBusy = true
		out.Recommendations = []string{fmt.Sprintf(
			"UDP reply port %d is held by another process, most likely an ableton-osc-mcp started by a different Claude/Cursor session. "+
				"Close that session (or find the holder with `lsof -nP -iUDP:%d`), then call again; this server does not need a restart.",
			settings.ClientPort, settings.ClientPort)}
		return out
	}

	if quick {
		out.Ready = out.Connected
		if !out.Connected {
			out.Recommendations = []string{
				"Enable AbletonOSC under Preferences → Link/Tempo/MIDI → Control Surface, then fully restart Ableton Live.",
				fmt.Sprintf("Confirm Live is reachable at %s:%d (replies to client port %d).", out.Config.Host, out.Config.Port, out.Config.ClientPort),
			}
		}
		return out
	}

	browserProbe := client.ProbeBrowserPatch(ctx)
	out.Checks = append(out.Checks, DiagnoseCheck{Name: "browser_patch", OK: browserProbe.OK, Detail: browserProbe.Detail})
	out.BrowserPatch = browserProbe.OK

	masterProbe := client.ProbeMasterPatch(ctx)
	out.Checks = append(out.Checks, DiagnoseCheck{Name: "master_patch", OK: masterProbe.OK, Detail: masterProbe.Detail})
	out.MasterPatch = masterProbe.OK

	if out.Connected {
		ver, verProbe := client.LiveVersion(ctx)
		if ver != nil {
			out.LiveVersion = &LiveVersionInfo{Major: ver.Major, Minor: ver.Minor, Label: ver.Label}
		}
		out.Checks = append(out.Checks, DiagnoseCheck{Name: "live_version", OK: verProbe.OK, Detail: verProbe.Detail})
	}

	out.Capabilities = probeCapabilities(ctx, client, out)
	out.Ready = out.Connected && out.BrowserPatch && out.MasterPatch
	out.Recommendations = buildDiagnoseRecommendations(out)
	return out
}

func probeCapabilities(ctx context.Context, client *live.Client, diag DiagnoseOutput) []CapabilityInfo {
	caps := make([]CapabilityInfo, 0, len(live.PatchCapabilities)+2)

	// create_audio_clip: handler in browser patch; Live API only on 12.0.5+.
	// Live only reports major.minor, so we treat major>=12 as "likely".
	createHandler := diag.BrowserPatch && client.HasCreateAudioClipHandler(ctx)
	createAPI := diag.LiveVersion != nil && diag.LiveVersion.Major >= 12
	switch {
	case createHandler && createAPI:
		caps = append(caps, CapabilityInfo{
			Name:   "create_audio_clip",
			OK:     true,
			Detail: "handler present; Live " + diag.LiveVersion.Label + " (needs 12.0.5+ bugfix)",
		})
	case createHandler && !createAPI:
		label := "unknown"
		if diag.LiveVersion != nil {
			label = diag.LiveVersion.Label
		}
		caps = append(caps, CapabilityInfo{
			Name:     "create_audio_clip",
			OK:       false,
			Detail:   "handler present but Live " + label + " lacks ClipSlot.create_audio_clip",
			NextStep: "Use ableton_browser_load (mode=path) onto an audio track, or upgrade to Live 12.0.5+.",
		})
	default:
		caps = append(caps, CapabilityInfo{
			Name:     "create_audio_clip",
			OK:       false,
			Detail:   "browser patch handler missing or AbletonOSC not connected",
			NextStep: "Run `ableton-osc-mcp install-patch` and restart Live.",
		})
	}

	for _, p := range live.PatchCapabilities {
		ok := diag.BrowserPatch && client.HandlerPresent(ctx, p.Address)
		info := CapabilityInfo{Name: p.Name, OK: ok}
		if ok {
			info.Detail = "handler present"
		} else {
			info.Detail = "handler missing or patch not loaded"
			info.NextStep = p.NextStep
		}
		caps = append(caps, info)
	}

	// Explicitly document Live API impossibility (removed after validation).
	caps = append(caps, CapabilityInfo{
		Name:     "drum_pad_sample_load",
		OK:       false,
		Detail:   "not available: Live 11 LOM cannot load a raw sample onto a specific Drum Rack pad without replacing the rack",
		NextStep: "Load a kit with filled pads in Live, or drag samples onto pads manually.",
	})

	return caps
}

func buildDiagnoseRecommendations(out DiagnoseOutput) []string {
	recs := make([]string, 0, 6)

	if !out.Connected {
		recs = append(recs,
			"Enable AbletonOSC under Preferences → Link/Tempo/MIDI → Control Surface, then fully restart Ableton Live.",
			fmt.Sprintf("Confirm Live is reachable at %s:%d (replies to client port %d).", out.Config.Host, out.Config.Port, out.Config.ClientPort),
		)
	}
	if out.Connected && !out.BrowserPatch {
		recs = append(recs,
			"Install the browser patch via `ableton-osc-mcp install-patch`, then fully restart Ableton Live.",
		)
	}
	if out.Connected && !out.MasterPatch {
		recs = append(recs,
			"Install the master patch via `ableton-osc-mcp install-patch`, then fully restart Ableton Live.",
		)
	}
	if out.LiveVersion != nil && out.LiveVersion.Major < 12 {
		recs = append(recs,
			fmt.Sprintf("Live %s: create_audio_clip and Splice path-load into Session slots are unavailable — prefer ableton_browser_load or upgrade to Live 12.0.5+.", out.LiveVersion.Label),
		)
	}
	if (!out.Connected || !out.BrowserPatch || !out.MasterPatch) && out.Config.TimeoutMs <= 500 {
		recs = append(recs,
			"If the set is heavy, try raising ABLETON_OSC_TIMEOUT_MS (for example 2000).",
		)
	}
	if out.Ready {
		recs = append(recs, "AbletonOSC and both patches look ready. Check capabilities[] before using Live-version-gated features.")
	}
	return recs
}
