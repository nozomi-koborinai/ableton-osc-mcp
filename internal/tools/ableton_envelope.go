package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// Mixer envelope parameter indices when device_index is -1.
const (
	MixerParamVolume  = 0
	MixerParamPanning = 1
	// MixerParamSendBase + N selects send N (return A = 2, B = 3, …).
	MixerParamSendBase = 2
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

type ClipEnvelopeTarget struct {
	TrackIndex     int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex      int `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	DeviceIndex    int `json:"device_index" jsonschema:"Device index, or -1 for mixer (volume/panning/sends)"`
	ParameterIndex int `json:"parameter_index" jsonschema:"For mixer (-1): 0=volume, 1=panning, 2+N=send N. For devices: parameter index from get_device_parameters"`
}

type GetClipEnvelopeInput struct {
	ClipEnvelopeTarget
	StartBeats *float64 `json:"start_beats,omitempty" jsonschema:"Sample window start (default 0)"`
	EndBeats   *float64 `json:"end_beats,omitempty" jsonschema:"Sample window end (default clip length)"`
	StepBeats  *float64 `json:"step_beats,omitempty" jsonschema:"Sample step (default 0.25 beats)"`
}

type GetClipEnvelopeOutput struct {
	TrackIndex     int              `json:"track_index"`
	ClipIndex      int              `json:"clip_index"`
	DeviceIndex    int              `json:"device_index"`
	ParameterIndex int              `json:"parameter_index"`
	ParamName      string           `json:"param_name,omitempty"`
	Exists         bool             `json:"exists"`
	Samples        []EnvelopeSample `json:"samples,omitempty" jsonschema:"Sampled envelope via value_at_time (Live 11 cannot list breakpoints)"`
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

func convertClipEnvelope(in live.ClipEnvelope) GetClipEnvelopeOutput {
	samples := make([]EnvelopeSample, 0, len(in.Samples))
	for _, s := range in.Samples {
		samples = append(samples, EnvelopeSample{Time: s.Time, Value: s.Value})
	}
	return GetClipEnvelopeOutput{
		TrackIndex:     in.TrackIndex,
		ClipIndex:      in.ClipIndex,
		DeviceIndex:    in.DeviceIndex,
		ParameterIndex: in.ParameterIndex,
		ParamName:      in.ParamName,
		Exists:         in.Exists,
		Samples:        samples,
		Hint:           in.Hint,
	}
}

func parseEnvelopeGet(res []any, deviceIndex, parameterIndex int) (GetClipEnvelopeOutput, error) {
	in, err := live.ParseClipEnvelope(res, deviceIndex, parameterIndex)
	return convertClipEnvelope(in), mapEnvelopeError(err)
}

func newAbletonGetClipEnvelope(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[GetClipEnvelopeInput, GetClipEnvelopeOutput]{
		Name:        "ableton_get_clip_envelope",
		Description: "Ableton Live: sample a Session clip automation envelope (volume/panning/send or device param). Live 11 cannot list breakpoints — returns a time/value grid via value_at_time. device_index=-1 selects mixer (0=volume, 1=panning, 2+N=send N). Requires the browser patch.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input GetClipEnvelopeInput) (GetClipEnvelopeOutput, error) {
			if err := validateEnvelopeTarget(input.ClipEnvelopeTarget); err != nil {
				return GetClipEnvelopeOutput{}, err
			}
			in, err := client.ClipEnvelope(ctx,
				input.TrackIndex, input.ClipIndex, input.DeviceIndex, input.ParameterIndex,
				live.EnvelopeWindow{
					StartBeats: input.StartBeats,
					EndBeats:   input.EndBeats,
					StepBeats:  input.StepBeats,
				})
			if err != nil {
				var se *live.StatusError
				if errors.As(err, &se) {
					return convertClipEnvelope(in), mapEnvelopeError(err)
				}
				return GetClipEnvelopeOutput{}, wrapActionable(err, "envelope_unavailable",
					"Install/update the browser patch and restart or hot-reload AbletonOSC, then retry.")
			}
			return convertClipEnvelope(in), nil
		},
	})
}

type SetClipEnvelopeStepsInput struct {
	ClipEnvelopeTarget
	Steps []EnvelopeStep `json:"steps" jsonschema:"Automation steps to insert (time/duration/value)"`
	Clear bool           `json:"clear,omitempty" jsonschema:"If true, clear the existing envelope before inserting"`
}

type SetClipEnvelopeStepsOutput struct {
	TrackIndex     int    `json:"track_index"`
	ClipIndex      int    `json:"clip_index"`
	DeviceIndex    int    `json:"device_index"`
	ParameterIndex int    `json:"parameter_index"`
	ParamName      string `json:"param_name,omitempty"`
	StepsSet       int    `json:"steps_set"`
}

func convertSetEnvelopeSteps(in live.SetClipEnvelopeResult) SetClipEnvelopeStepsOutput {
	return SetClipEnvelopeStepsOutput{
		TrackIndex:     in.TrackIndex,
		ClipIndex:      in.ClipIndex,
		DeviceIndex:    in.DeviceIndex,
		ParameterIndex: in.ParameterIndex,
		ParamName:      in.ParamName,
		StepsSet:       in.StepsSet,
	}
}

func parseEnvelopeSetSteps(res []any) (SetClipEnvelopeStepsOutput, error) {
	in, err := live.ParseSetClipEnvelopeSteps(res)
	return convertSetEnvelopeSteps(in), mapEnvelopeError(err)
}

func newAbletonSetClipEnvelopeSteps(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetClipEnvelopeStepsInput, SetClipEnvelopeStepsOutput]{
		Name:        "ableton_set_clip_envelope_steps",
		Description: "Ableton Live: write Session clip automation steps (volume, panning, send, or device param). Creates the envelope if needed. Optional clear=true replaces existing points. device_index=-1 is mixer (0=volume, 1=panning, 2+N=send N). Requires the browser patch. Arrangement clips are not supported.",
		Annotations: mcpserver.Destructive(),
		Handler: func(ctx context.Context, input SetClipEnvelopeStepsInput) (SetClipEnvelopeStepsOutput, error) {
			if err := validateEnvelopeTarget(input.ClipEnvelopeTarget); err != nil {
				return SetClipEnvelopeStepsOutput{}, err
			}
			if len(input.Steps) == 0 {
				return SetClipEnvelopeStepsOutput{}, errors.New("steps must not be empty")
			}
			steps := make([]live.EnvelopeStep, 0, len(input.Steps))
			for _, s := range input.Steps {
				if s.Duration < 0 {
					return SetClipEnvelopeStepsOutput{}, errors.New("step duration must be >= 0")
				}
				steps = append(steps, live.EnvelopeStep{Time: s.Time, Duration: s.Duration, Value: s.Value})
			}
			in, err := client.SetClipEnvelopeSteps(ctx,
				input.TrackIndex, input.ClipIndex, input.DeviceIndex, input.ParameterIndex,
				input.Clear, steps)
			if err != nil {
				var se *live.StatusError
				if errors.As(err, &se) {
					return convertSetEnvelopeSteps(in), mapEnvelopeError(err)
				}
				return SetClipEnvelopeStepsOutput{}, wrapActionable(err, "envelope_unavailable",
					"Install/update the browser patch and restart or hot-reload AbletonOSC, then retry.")
			}
			return convertSetEnvelopeSteps(in), nil
		},
	})
}

type ClearClipEnvelopeInput struct {
	ClipEnvelopeTarget
	All     bool `json:"all,omitempty" jsonschema:"If true, clear every envelope on the clip (ignores device/parameter)"`
	Confirm bool `json:"confirm,omitempty" jsonschema:"Must be true to execute"`
}

type ClearClipEnvelopeOutput struct {
	TrackIndex int    `json:"track_index"`
	ClipIndex  int    `json:"clip_index"`
	Status     string `json:"status"`
	ParamName  string `json:"param_name,omitempty"`
}

func newAbletonClearClipEnvelope(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ClearClipEnvelopeInput, ClearClipEnvelopeOutput]{
		Name:        "ableton_clear_clip_envelope",
		Description: "Ableton Live: clear one Session clip envelope (or all with all=true). Requires confirm=true. Requires the browser patch.",
		Annotations: mcpserver.DestructiveIdempotent(),
		Handler: func(ctx context.Context, input ClearClipEnvelopeInput) (ClearClipEnvelopeOutput, error) {
			if input.TrackIndex < 0 || input.ClipIndex < 0 {
				return ClearClipEnvelopeOutput{}, errors.New("track_index and clip_index must be >= 0")
			}
			summary := fmt.Sprintf("clear envelopes on clip [%d,%d]", input.TrackIndex, input.ClipIndex)
			if !input.All {
				summary = fmt.Sprintf("clear envelope device=%d param=%d on clip [%d,%d]",
					input.DeviceIndex, input.ParameterIndex, input.TrackIndex, input.ClipIndex)
			}
			if err := requireConfirm(input.Confirm, "clear_clip_envelope", summary); err != nil {
				return ClearClipEnvelopeOutput{}, err
			}
			var (
				res live.ClearClipEnvelopeResult
				err error
			)
			if input.All {
				res, err = client.ClearAllClipEnvelopes(ctx, input.TrackIndex, input.ClipIndex)
			} else {
				if err := validateEnvelopeTarget(input.ClipEnvelopeTarget); err != nil {
					return ClearClipEnvelopeOutput{}, err
				}
				res, err = client.ClearClipEnvelope(ctx, input.TrackIndex, input.ClipIndex, input.DeviceIndex, input.ParameterIndex)
			}
			out := ClearClipEnvelopeOutput{
				TrackIndex: res.TrackIndex,
				ClipIndex:  res.ClipIndex,
				Status:     res.Status,
				ParamName:  res.ParamName,
			}
			if err != nil {
				var se *live.StatusError
				if errors.As(err, &se) {
					return out, mapEnvelopeError(err)
				}
				return out, wrapActionable(err, "envelope_unavailable",
					"Install/update the browser patch and restart or hot-reload AbletonOSC, then retry.")
			}
			return out, nil
		},
	})
}

func validateEnvelopeTarget(t ClipEnvelopeTarget) error {
	if t.TrackIndex < 0 || t.ClipIndex < 0 {
		return errors.New("track_index and clip_index must be >= 0")
	}
	if t.DeviceIndex < -1 {
		return errors.New("device_index must be >= -1 (-1 = mixer)")
	}
	if t.ParameterIndex < 0 {
		return errors.New("parameter_index must be >= 0")
	}
	return nil
}
