package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

type diagnoseQuerierStub struct {
	results map[string]struct {
		values []any
		err    error
	}
}

func (s diagnoseQuerierStub) Send(_ context.Context, _ string, _ ...any) error {
	return nil
}

func (s diagnoseQuerierStub) Query(_ context.Context, address string, _ ...any) ([]any, error) {
	result, ok := s.results[address]
	if !ok {
		// Unknown address → simulate missing handler (no response).
		return nil, fmt.Errorf("%w: %s", osc.ErrQueryTimeout, address)
	}
	return result.values, result.err
}

func readyDiagnoseStub() diagnoseQuerierStub {
	missingArgs := []any{"error", "missing_args"}
	return diagnoseQuerierStub{results: map[string]struct {
		values []any
		err    error
	}{
		"/live/test": {values: []any{"ok"}},
		"/live/browser/list_folder": {values: []any{
			"roots",
			"Drums|loadable=False|folder=True",
			"Instruments|loadable=False|folder=True",
		}},
		"/live/master/get/volume":                        {values: []any{float32(0.85)}},
		"/live/application/get/version":                  {values: []any{int32(11), int32(0)}},
		"/live/clip_slot/create_audio_clip":              {values: missingArgs},
		"/live/device/get/parameters/value_string":       {values: missingArgs},
		"/live/device/set/parameter/string":              {values: missingArgs},
		"/live/device/delete":                            {values: missingArgs},
		"/live/device/simpler/get":                       {values: missingArgs},
		"/live/device/simpler/set/slices":                {values: missingArgs},
		"/live/song/get/return_tracks":                   {values: []any{int32(0)}},
		"/live/device/get/available_input_routing_types": {values: missingArgs},
		"/live/clip/envelope/get":                        {values: missingArgs},
		"/live/track/get/volume_db":                      {values: missingArgs},
	}}
}

func TestDiagnoseAbletonReady(t *testing.T) {
	t.Parallel()

	got := diagnoseAbleton(context.Background(), live.New(readyDiagnoseStub()), DiagnoseSettings{
		Host:       "127.0.0.1",
		Port:       11000,
		ClientPort: 11001,
		Timeout:    500 * time.Millisecond,
	}, false)

	if !got.Ready || !got.Connected || !got.BrowserPatch || !got.MasterPatch {
		t.Fatalf("diagnoseAbleton() flags = ready=%v connected=%v browser=%v master=%v",
			got.Ready, got.Connected, got.BrowserPatch, got.MasterPatch)
	}
	if got.LiveVersion == nil || got.LiveVersion.Label != "11.0" {
		t.Fatalf("LiveVersion = %+v, want 11.0", got.LiveVersion)
	}
	if got.Config.TimeoutMs != 500 {
		t.Errorf("TimeoutMs = %d, want 500", got.Config.TimeoutMs)
	}
	if len(got.Checks) < 4 {
		t.Fatalf("Checks len = %d, want >= 4", len(got.Checks))
	}

	caps := map[string]CapabilityInfo{}
	for _, c := range got.Capabilities {
		caps[c.Name] = c
	}
	if caps["create_audio_clip"].OK {
		t.Error("create_audio_clip should be false on Live 11")
	}
	if caps["create_audio_clip"].NextStep == "" {
		t.Error("create_audio_clip should include next_step")
	}
	if !caps["simpler_control"].OK {
		t.Error("simpler_control should be present")
	}
	if caps["drum_pad_sample_load"].OK {
		t.Error("drum_pad_sample_load must stay unavailable")
	}

	joined := strings.Join(got.Recommendations, "\n")
	if !strings.Contains(joined, "create_audio_clip") && !strings.Contains(joined, "12.0.5") {
		t.Errorf("recommendations should mention Live 11 limitation: %s", joined)
	}
}

func TestDiagnoseAbletonReportsMissingPieces(t *testing.T) {
	t.Parallel()

	client := diagnoseQuerierStub{results: map[string]struct {
		values []any
		err    error
	}{
		"/live/test": {values: []any{"ok"}},
		"/live/browser/list_folder": {
			err: fmt.Errorf("%w: /live/browser/list_folder", osc.ErrQueryTimeout),
		},
		"/live/master/get/volume": {
			err: fmt.Errorf("%w: /live/master/get/volume", osc.ErrQueryTimeout),
		},
		"/live/application/get/version": {values: []any{int32(11), int32(0)}},
	}}

	got := diagnoseAbleton(context.Background(), live.New(client), DiagnoseSettings{
		Host:       "127.0.0.1",
		Port:       11000,
		ClientPort: 11001,
		Timeout:    500 * time.Millisecond,
	}, false)

	if got.Ready {
		t.Fatal("Ready = true, want false")
	}
	if !got.Connected {
		t.Fatal("Connected = false, want true")
	}
	if got.BrowserPatch || got.MasterPatch {
		t.Fatalf("patches should fail: browser=%v master=%v", got.BrowserPatch, got.MasterPatch)
	}

	joined := strings.Join(got.Recommendations, "\n")
	if !strings.Contains(joined, "browser patch") {
		t.Errorf("recommendations missing browser guidance: %s", joined)
	}
	if !strings.Contains(joined, "master patch") {
		t.Errorf("recommendations missing master guidance: %s", joined)
	}
	if !strings.Contains(joined, "ABLETON_OSC_TIMEOUT_MS") {
		t.Errorf("recommendations missing timeout guidance: %s", joined)
	}
}

func TestDiagnoseAbletonConnectionFailure(t *testing.T) {
	t.Parallel()

	client := diagnoseQuerierStub{results: map[string]struct {
		values []any
		err    error
	}{
		"/live/test": {err: fmt.Errorf("%w: /live/test", osc.ErrQueryTimeout)},
		"/live/browser/list_folder": {
			err: fmt.Errorf("%w: /live/browser/list_folder", osc.ErrQueryTimeout),
		},
		"/live/master/get/volume": {
			err: fmt.Errorf("%w: /live/master/get/volume", osc.ErrQueryTimeout),
		},
	}}

	got := diagnoseAbleton(context.Background(), live.New(client), DiagnoseSettings{
		Host:       "127.0.0.1",
		Port:       11000,
		ClientPort: 11001,
		Timeout:    500 * time.Millisecond,
	}, false)

	if got.Connected || got.Ready {
		t.Fatalf("should be disconnected: connected=%v ready=%v", got.Connected, got.Ready)
	}
	joined := strings.Join(got.Recommendations, "\n")
	if !strings.Contains(joined, "Control Surface") {
		t.Errorf("recommendations missing connection guidance: %s", joined)
	}
}

func TestDiagnoseCreateAudioClipOnLive12(t *testing.T) {
	t.Parallel()
	stub := readyDiagnoseStub()
	stub.results["/live/application/get/version"] = struct {
		values []any
		err    error
	}{values: []any{int32(12), int32(1)}}

	got := diagnoseAbleton(context.Background(), live.New(stub), DiagnoseSettings{Timeout: 500 * time.Millisecond}, false)
	for _, c := range got.Capabilities {
		if c.Name == "create_audio_clip" && !c.OK {
			t.Fatalf("create_audio_clip should be ok on Live 12: %+v", c)
		}
	}
}

// busyReplyPortQuerier fails every query the way osc.Client does while
// another process holds the reply port.
type busyReplyPortQuerier struct{}

func (busyReplyPortQuerier) Send(context.Context, string, ...any) error {
	return nil
}

func (busyReplyPortQuerier) Query(context.Context, string, ...any) ([]any, error) {
	return nil, fmt.Errorf("%w: UDP 127.0.0.1:11001 is held by another process", osc.ErrReplyPortInUse)
}

func TestDiagnoseBusyReplyPortDoesNotBlameLiveOrPatches(t *testing.T) {
	t.Parallel()

	got := diagnoseAbleton(context.Background(), live.New(busyReplyPortQuerier{}), DiagnoseSettings{
		Host:       "127.0.0.1",
		Port:       11000,
		ClientPort: 11001,
		Timeout:    500 * time.Millisecond,
	}, false)

	if got.Ready || got.Connected {
		t.Fatalf("ready=%v connected=%v, want both false", got.Ready, got.Connected)
	}
	if !got.ReplyPortBusy {
		t.Error("ReplyPortBusy = false, want true")
	}
	if len(got.Recommendations) == 0 || !strings.Contains(got.Recommendations[0], "11001") {
		t.Errorf("first recommendation should name the busy port 11001, got %q", got.Recommendations)
	}
	// Nothing is known about Live or the patches while replies cannot arrive,
	// so advice to reinstall them would send the person to the wrong fix.
	for _, rec := range got.Recommendations {
		if strings.Contains(rec, "patch") || strings.Contains(rec, "Control Surface") {
			t.Errorf("misleading recommendation while the reply port is busy: %q", rec)
		}
	}
	for _, c := range got.Capabilities {
		if strings.Contains(c.NextStep, "patch") {
			t.Errorf("capability %s advises %q while the reply port is busy", c.Name, c.NextStep)
		}
	}
}

func TestDiagnoseReportsTheDBMixerCapability(t *testing.T) {
	t.Parallel()

	find := func(out DiagnoseOutput) *CapabilityInfo {
		for i := range out.Capabilities {
			if out.Capabilities[i].Name == "mixer_db" {
				return &out.Capabilities[i]
			}
		}
		return nil
	}
	settings := DiagnoseSettings{Host: "127.0.0.1", Port: 11000, ClientPort: 11001, Timeout: 500 * time.Millisecond}

	ready := find(diagnoseAbleton(context.Background(), live.New(readyDiagnoseStub()), settings, false))
	if ready == nil || !ready.OK {
		t.Fatalf("mixer_db with the handlers installed = %+v, want ok", ready)
	}

	old := readyDiagnoseStub()
	delete(old.results, "/live/track/get/volume_db")
	missing := find(diagnoseAbleton(context.Background(), live.New(old), settings, false))
	if missing == nil || missing.OK || !strings.Contains(missing.NextStep, "install-patch") {
		t.Fatalf("mixer_db on an old patch = %+v, want not ok with a next step naming install-patch", missing)
	}
}

func TestDiagnoseAbletonQuickMode(t *testing.T) {
	t.Parallel()
	stub := diagnoseQuerierStub{results: map[string]struct {
		values []any
		err    error
	}{
		"/live/test": {values: []any{"ok"}},
	}}
	got := diagnoseAbleton(context.Background(), live.New(stub), DiagnoseSettings{Timeout: 500 * time.Millisecond}, true)
	if !got.Connected || !got.Ready || len(got.Checks) != 1 || len(got.Capabilities) != 0 {
		t.Fatalf("quick mode = %+v", got)
	}
}
