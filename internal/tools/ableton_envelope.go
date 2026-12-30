package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// Mixer envelope parameter indices when device_index is -1.
const (
	MixerParamVolume   = 0
	MixerParamPanning  = 1
	MixerParamSendBase = 2 // MixerParamSendBase + N selects send N (return A = 2, B = 3, …).
)

// EnvelopeStep is one automation step: hold `value` from `time` for `duration` beats.
type EnvelopeStep struct {
	Time     float64 `json:"time" jsonschema:"Start time in beats"`
	Duration float64 `json:"duration" jsonschema:"Step length in beats (use a small value e.g. 0.01 for a point)"`
	Value    float64 `json:"value" jsonschema:"Normalized parameter value (same scale as device/mixer params)"`
}

type EnvelopeSample struct {
	Time  float64 `json:"time"`
	Value float64 `json:"value"`
}

type ClipEnvelopeInput struct {
	Action         string         `json:"action" jsonschema:"Action: get (sample via value_at_time), set_steps (write steps), clear (clear one envelope), or clear_all (clear all envelopes on the clip)" schema:"enum=get,enum=set_steps,enum=clear,enum=clear_all"`
	TrackIndex     int            `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex      int            `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	DeviceIndex    *int           `json:"device_index,omitempty" jsonschema:"Required for get/set_steps/clear: device index, or -1 for mixer (0=volume, 1=panning, 2+N=send N); ignored for clear_all" schema:"minimum=-1"`
	ParameterIndex *int           `json:"parameter_index,omitempty" jsonschema:"Required for get/set_steps/clear: parameter index (mixer: 0=volume, 1=panning, 2+N=send N; device: from ableton_device_params); ignored for clear_all" schema:"minimum=0"`
	StartBeats     *float64       `json:"start_beats,omitempty" jsonschema:"For get: sample window start in beats (default 0)"`
	EndBeats       *float64       `json:"end_beats,omitempty" jsonschema:"For get: sample window end in beats (default clip length)"`
	StepBeats      *float64       `json:"step_beats,omitempty" jsonschema:"For get: sample step in beats (default 0.25)"`
	Steps          []EnvelopeStep `json:"steps,omitempty" jsonschema:"For set_steps: automation steps to insert"`
	Clear          bool           `json:"clear,omitempty" jsonschema:"For set_steps: if true, clear existing envelope before inserting"`
	Confirm        bool           `json:"confirm,omitempty" jsonschema:"For clear and clear_all: must be true to execute; omit/false returns a preview without clearing"`
}

type ClipEnvelopeOutput struct {
	Action         string           `json:"action"`
	TrackIndex     int              `json:"track_index"`
	ClipIndex      int              `json:"clip_index"`
	DeviceIndex    *int             `json:"device_index,omitempty"`
	ParameterIndex *int             `json:"parameter_index,omitempty"`
	ParamName      string           `json:"param_name,omitempty"`
	Exists         *bool            `json:"exists,omitempty"`
	Samples        []EnvelopeSample `json:"samples,omitempty" jsonschema:"Sampled envelope via value_at_time (action=get)"`
	StepsSet       *int             `json:"steps_set,omitempty"`
	Status         string           `json:"status,omitempty"`
	Hint           string           `json:"hint,omitempty"`
}

func mapEnvelopeError(err error) error {
	var se *live.StatusError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case "no_clip":
		return actionable("no_clip", se.Message,
			"Create or select a Session clip first, then retry.")
	case "envelope_write_failed":
		return actionable("envelope_write_failed", se.Message,
			"Use a Session clip (not Arrangement), ensure the parameter is on the same track, then retry.")
	case "envelope_clear_failed":
		return actionable("envelope_clear_failed", se.Message,
			"Retry on a Session clip, or clear the envelope manually in Live.")
	default:
		return actionable(se.Code, se.Message,
			"Check track/clip/device/parameter indices (mixer uses device_index=-1).")
	}
}

func newAbletonClipEnvelope(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ClipEnvelopeInput, ClipEnvelopeOutput]{
		Name:        "ableton_clip_envelope",
		Description: "Ableton Live: read, write, or clear Session clip automation envelopes (volume/panning/send via device_index=-1 where 0=volume, 1=panning, 2+N=send N, or device params via device_index >= 0). Requires the browser patch. clear and clear_all require confirm=true.",
		Annotations: mcpserver.Destructive(),
		Handler: func(ctx context.Context, in ClipEnvelopeInput) (ClipEnvelopeOutput, error) {
			if in.TrackIndex < 0 || in.ClipIndex < 0 {
				return ClipEnvelopeOutput{}, errors.New("track_index and clip_index must be >= 0")
			}
			action := strings.ToLower(strings.TrimSpace(in.Action))
			switch action {
			case "get":
				devIdx, paramIdx, err := resolveEnvelopeIndices(in.DeviceIndex, in.ParameterIndex)
				if err != nil {
					return ClipEnvelopeOutput{}, err
				}
				res, err := client.ClipEnvelope(ctx,
					in.TrackIndex, in.ClipIndex, devIdx, paramIdx,
					live.EnvelopeWindow{
						StartBeats: in.StartBeats,
						EndBeats:   in.EndBeats,
						StepBeats:  in.StepBeats,
					})
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return ClipEnvelopeOutput{}, mapEnvelopeError(err)
					}
					return ClipEnvelopeOutput{}, wrapActionable(err, "envelope_unavailable",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart AbletonOSC, then retry.")
				}
				samples := make([]EnvelopeSample, 0, len(res.Samples))
				for _, s := range res.Samples {
					samples = append(samples, EnvelopeSample{Time: s.Time, Value: s.Value})
				}
				di, pi, ex := res.DeviceIndex, res.ParameterIndex, res.Exists
				return ClipEnvelopeOutput{
					Action:         "get",
					TrackIndex:     res.TrackIndex,
					ClipIndex:      res.ClipIndex,
					DeviceIndex:    &di,
					ParameterIndex: &pi,
					ParamName:      res.ParamName,
					Exists:         &ex,
					Samples:        samples,
					Hint:           res.Hint,
				}, nil

			case "set_steps":
				devIdx, paramIdx, err := resolveEnvelopeIndices(in.DeviceIndex, in.ParameterIndex)
				if err != nil {
					return ClipEnvelopeOutput{}, err
				}
				if len(in.Steps) == 0 {
					return ClipEnvelopeOutput{}, errors.New("steps must not be empty")
				}
				steps := make([]live.EnvelopeStep, 0, len(in.Steps))
				for _, s := range in.Steps {
					if s.Duration < 0 {
						return ClipEnvelopeOutput{}, errors.New("step duration must be >= 0")
					}
					steps = append(steps, live.EnvelopeStep{Time: s.Time, Duration: s.Duration, Value: s.Value})
				}
				res, err := client.SetClipEnvelopeSteps(ctx,
					in.TrackIndex, in.ClipIndex, devIdx, paramIdx,
					in.Clear, steps)
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return ClipEnvelopeOutput{}, mapEnvelopeError(err)
					}
					return ClipEnvelopeOutput{}, wrapActionable(err, "envelope_unavailable",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart AbletonOSC, then retry.")
				}
				di, pi, ss := res.DeviceIndex, res.ParameterIndex, res.StepsSet
				return ClipEnvelopeOutput{
					Action:         "set_steps",
					TrackIndex:     res.TrackIndex,
					ClipIndex:      res.ClipIndex,
					DeviceIndex:    &di,
					ParameterIndex: &pi,
					ParamName:      res.ParamName,
					StepsSet:       &ss,
				}, nil

			case "clear", "clear_all":
				all := action == "clear_all"
				var devIdx, paramIdx int
				if !all {
					var err error
					devIdx, paramIdx, err = resolveEnvelopeIndices(in.DeviceIndex, in.ParameterIndex)
					if err != nil {
						return ClipEnvelopeOutput{}, err
					}
				}
				summary := fmt.Sprintf("clear all envelopes on clip [%d,%d]", in.TrackIndex, in.ClipIndex)
				if !all {
					summary = fmt.Sprintf("clear envelope device=%d param=%d on clip [%d,%d]",
						devIdx, paramIdx, in.TrackIndex, in.ClipIndex)
				}
				if err := requireConfirm(in.Confirm, "clear_clip_envelope", summary); err != nil {
					return ClipEnvelopeOutput{}, err
				}
				var (
					res live.ClearClipEnvelopeResult
					err error
				)
				if all {
					res, err = client.ClearAllClipEnvelopes(ctx, in.TrackIndex, in.ClipIndex)
				} else {
					res, err = client.ClearClipEnvelope(ctx, in.TrackIndex, in.ClipIndex, devIdx, paramIdx)
				}
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return ClipEnvelopeOutput{}, mapEnvelopeError(err)
					}
					return ClipEnvelopeOutput{}, wrapActionable(err, "envelope_unavailable",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart AbletonOSC, then retry.")
				}
				return ClipEnvelopeOutput{
					Action:     action,
					TrackIndex: res.TrackIndex,
					ClipIndex:  res.ClipIndex,
					Status:     res.Status,
					ParamName:  res.ParamName,
				}, nil

			default:
				return ClipEnvelopeOutput{}, fmt.Errorf("action must be get, set_steps, clear, or clear_all, got %q", in.Action)
			}
		},
	})
}

func resolveEnvelopeIndices(deviceIndex, parameterIndex *int) (int, int, error) {
	if deviceIndex == nil {
		return 0, 0, errors.New("device_index is required (use -1 for mixer, >= 0 for a device)")
	}
	if parameterIndex == nil {
		return 0, 0, errors.New("parameter_index is required")
	}
	if err := validateEnvelopeIndices(*deviceIndex, *parameterIndex); err != nil {
		return 0, 0, err
	}
	return *deviceIndex, *parameterIndex, nil
}

func validateEnvelopeIndices(deviceIndex, parameterIndex int) error {
	if deviceIndex < -1 {
		return errors.New("device_index must be >= -1 (-1 = mixer)")
	}
	if parameterIndex < 0 {
		return errors.New("parameter_index must be >= 0")
	}
	return nil
}
