package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// IntentStore persists named device-parameter intents.
type IntentStore interface {
	Dir() string
	Save(item intent.Intent) (string, error)
	Load(name string) (intent.Intent, error)
	List() ([]string, error)
}

// IntentSetting is one human-readable parameter target within an intent.
type IntentSetting struct {
	Param string `json:"param" jsonschema:"Parameter name (e.g. Frequency) or numeric index"`
	Value string `json:"value" jsonschema:"Human-readable value (e.g. 180 Hz, HP, 60 %)"`
}

type ApplyIntentResult struct {
	Param        string  `json:"param"`
	ParamIndex   int     `json:"param_index"`
	Requested    string  `json:"requested"`
	Status       string  `json:"status"`
	Value        float64 `json:"value,omitempty"`
	DisplayValue string  `json:"display_value,omitempty"`
	Error        string  `json:"error,omitempty"`
}

type ApplyDeviceIntentInput struct {
	TrackIndex  int             `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int             `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	Name        string          `json:"name,omitempty" jsonschema:"Intent name. With settings: also save under this name. Without settings: load and apply this saved intent"`
	Settings    []IntentSetting `json:"settings,omitempty" jsonschema:"Inline parameter settings to apply (and save when name is given)"`
}

type ApplyDeviceIntentOutput struct {
	TrackIndex  int                 `json:"track_index"`
	DeviceIndex int                 `json:"device_index"`
	Name        string              `json:"name,omitempty"`
	Applied     int                 `json:"applied"`
	Failed      int                 `json:"failed"`
	Results     []ApplyIntentResult `json:"results"`
	SavedPath   string              `json:"saved_path,omitempty"`
}

func toIntentSettings(in []IntentSetting) []intent.Setting {
	out := make([]intent.Setting, len(in))
	for i, s := range in {
		out[i] = intent.Setting{Param: s.Param, Value: s.Value}
	}
	return out
}

func newAbletonApplyDeviceIntent(client *live.Client, store IntentStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ApplyDeviceIntentInput, ApplyDeviceIntentOutput]{
		Name:        "ableton_apply_device_intent",
		Description: "Ableton Live: apply a set of human-readable parameter settings (an intent, e.g. HP 180 Hz, or Beat Repeat Insert / 1/16 / Chance 60%) to a device in one call, resolving parameters by name. Provide inline settings and/or a name to save (with settings) or load+apply (without settings). Requires the browser patch",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input ApplyDeviceIntentInput) (ApplyDeviceIntentOutput, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return ApplyDeviceIntentOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			name := strings.TrimSpace(input.Name)
			settings := toIntentSettings(input.Settings)
			saveIt := false
			switch {
			case len(settings) == 0 && name == "":
				return ApplyDeviceIntentOutput{}, errors.New("provide settings and/or a saved intent name")
			case len(settings) == 0:
				if store == nil {
					return ApplyDeviceIntentOutput{}, errors.New("intent store is not configured")
				}
				loaded, err := store.Load(name)
				if err != nil {
					return ApplyDeviceIntentOutput{}, err
				}
				settings = loaded.Settings
			case name != "":
				saveIt = true
			}
			if len(settings) == 0 {
				return ApplyDeviceIntentOutput{}, errors.New("intent has no settings")
			}

			names, err := client.DeviceParameterNames(ctx, input.TrackIndex, input.DeviceIndex)
			if err != nil {
				return ApplyDeviceIntentOutput{}, fmt.Errorf("get parameter names: %w", err)
			}

			out := ApplyDeviceIntentOutput{
				TrackIndex:  input.TrackIndex,
				DeviceIndex: input.DeviceIndex,
				Name:        name,
			}
			for _, s := range settings {
				r := ApplyIntentResult{Param: s.Param, Requested: s.Value, ParamIndex: -1}
				idx, ok := intent.ResolveParamIndex(names, s.Param)
				if !ok {
					r.Status = "unknown_param"
					r.Error = "no parameter matched"
					out.Failed++
					out.Results = append(out.Results, r)
					continue
				}
				r.ParamIndex = idx
				value := strings.TrimSpace(s.Value)
				parsed, perr := client.SetDeviceParameterString(ctx, input.TrackIndex, input.DeviceIndex, idx, value)
				if perr != nil {
					if parsed.Status != "" {
						r.Status = parsed.Status
					} else {
						r.Status = "error"
					}
					r.Error = perr.Error()
					out.Failed++
				} else {
					r.Status = parsed.Status
					r.Value = parsed.Value
					r.DisplayValue = parsed.DisplayValue
					out.Applied++
				}
				out.Results = append(out.Results, r)
			}

			if saveIt {
				if store == nil {
					return out, errors.New("intent store is not configured")
				}
				path, err := store.Save(intent.Intent{
					Name:     name,
					Settings: settings,
				})
				if err != nil {
					return out, err
				}
				out.SavedPath = path
			}
			return out, nil
		},
	})
}

type ListIntentsOutput struct {
	Dir     string   `json:"dir"`
	Intents []string `json:"intents"`
}

func newAbletonListIntents(store IntentStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, ListIntentsOutput]{
		Name:        "ableton_list_intents",
		Description: "Ableton Live: list saved device intents (names) available for ableton_apply_device_intent.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (ListIntentsOutput, error) {
			if store == nil {
				return ListIntentsOutput{}, errors.New("intent store is not configured")
			}
			intents, err := store.List()
			if err != nil {
				return ListIntentsOutput{}, err
			}
			return ListIntentsOutput{Dir: store.Dir(), Intents: intents}, nil
		},
	})
}
