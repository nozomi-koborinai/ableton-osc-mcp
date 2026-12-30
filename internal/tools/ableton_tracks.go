package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type TrackCreateInput struct {
	Kind  string `json:"kind" jsonschema:"Track kind: midi, audio, or return" schema:"enum=midi,enum=audio,enum=return"`
	Index *int   `json:"index,omitempty" jsonschema:"Insert index for midi/audio tracks (-1 to append, default -1); ignored for return tracks" schema:"minimum=-1"`
	Name  string `json:"name,omitempty" jsonschema:"Optional name to assign to the newly created midi/audio track"`
}

type TrackCreateOutput struct {
	Kind         string `json:"kind"`
	TrackIndex   *int   `json:"track_index,omitempty"`
	Name         string `json:"name,omitempty"`
	NumTracks    *int   `json:"num_tracks,omitempty"`
	ReturnsAfter *int   `json:"returns_after,omitempty"`
}

type TrackStateInput struct {
	TrackIndex   int     `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Name         *string `json:"name,omitempty" jsonschema:"Set track name"`
	Mute         *bool   `json:"mute,omitempty" jsonschema:"Set track mute (true=muted)"`
	Solo         *bool   `json:"solo,omitempty" jsonschema:"Set track solo (true=soloed)"`
	Arm          *bool   `json:"arm,omitempty" jsonschema:"Arm or disarm track for recording"`
	Monitoring   *int    `json:"monitoring,omitempty" jsonschema:"Set monitoring state: 0=In, 1=Auto, 2=Off" schema:"minimum=0,maximum=2"`
	InputRouting string  `json:"input_routing,omitempty" jsonschema:"Set input routing type display name (e.g. Resampling)"`
}

type TrackStateOutput struct {
	TrackIndex        int      `json:"track_index"`
	Name              string   `json:"name,omitempty"`
	Mute              *bool    `json:"mute,omitempty"`
	Solo              *bool    `json:"solo,omitempty"`
	Arm               *bool    `json:"arm,omitempty"`
	Monitoring        *int     `json:"monitoring,omitempty"`
	InputRouting      string   `json:"input_routing,omitempty"`
	AvailableRoutings []string `json:"available_routings,omitempty"`
}

type TrackManageInput struct {
	Action     string `json:"action" jsonschema:"Action: duplicate, duplicate_for_processing (dry/wet pair), or delete" schema:"enum=duplicate,enum=duplicate_for_processing,enum=delete"`
	TrackIndex int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Name       string `json:"name,omitempty" jsonschema:"For duplicate: optional name for the copy; for duplicate_for_processing: name for the wet copy (default '<name> wet')"`
	DrySuffix  string `json:"dry_suffix,omitempty" jsonschema:"For duplicate_for_processing: optional suffix appended to the original dry track name, e.g. ' dry'"`
	Confirm    bool   `json:"confirm,omitempty" jsonschema:"For delete: must be true to execute; omit/false returns a preview listing track name and devices without deleting"`
}

type TrackManageOutput struct {
	Action       string `json:"action"`
	TrackIndex   int    `json:"track_index"`
	NewIndex     *int   `json:"new_index,omitempty"`
	Name         string `json:"name,omitempty"`
	DryIndex     *int   `json:"dry_index,omitempty"`
	DryName      string `json:"dry_name,omitempty"`
	WetIndex     *int   `json:"wet_index,omitempty"`
	WetName      string `json:"wet_name,omitempty"`
	TracksBefore *int   `json:"tracks_before,omitempty"`
	TracksAfter  *int   `json:"tracks_after,omitempty"`
}

func newAbletonTrackCreate(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackCreateInput, TrackCreateOutput]{
		Name:        "ableton_track_create",
		Description: "Ableton Live: create a MIDI, audio, or return track (with optional insert index and name for MIDI/audio tracks).",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, in TrackCreateInput) (TrackCreateOutput, error) {
			kind := strings.ToLower(strings.TrimSpace(in.Kind))
			switch kind {
			case "midi", "audio":
				index := -1
				if in.Index != nil {
					index = *in.Index
					if index < -1 {
						return TrackCreateOutput{}, errors.New("index must be -1 or >= 0")
					}
				}
				if kind == "midi" {
					if err := client.CreateMidiTrack(ctx, index); err != nil {
						return TrackCreateOutput{}, err
					}
				} else {
					if err := client.CreateAudioTrack(ctx, index); err != nil {
						return TrackCreateOutput{}, err
					}
				}
				n, err := client.NumTracks(ctx)
				if err != nil {
					return TrackCreateOutput{}, err
				}
				createdIdx := index
				if createdIdx < 0 || createdIdx >= n {
					createdIdx = n - 1
				}
				name := strings.TrimSpace(in.Name)
				if name != "" && createdIdx >= 0 {
					if err := client.SetTrackName(ctx, createdIdx, name); err != nil {
						return TrackCreateOutput{}, fmt.Errorf("set track name: %w", err)
					}
				}
				return TrackCreateOutput{
					Kind:       kind,
					TrackIndex: &createdIdx,
					Name:       name,
					NumTracks:  &n,
				}, nil

			case "return":
				before := 0
				if rts, err := client.ReturnTracks(ctx); err == nil {
					before = len(rts)
				}
				if err := client.CreateReturnTrack(ctx); err != nil {
					return TrackCreateOutput{}, fmt.Errorf("create return track: %w", err)
				}
				rts, err := client.ReturnTracks(ctx)
				if err != nil {
					after := before + 1
					idx := before
					return TrackCreateOutput{Kind: "return", TrackIndex: &idx, ReturnsAfter: &after}, nil
				}
				after := len(rts)
				if after != before+1 && before > 0 {
					return TrackCreateOutput{}, fmt.Errorf("create return track count mismatch (before=%d after=%d)", before, after)
				}
				idx := after - 1
				if idx < 0 {
					return TrackCreateOutput{}, errors.New("no return tracks after create")
				}
				return TrackCreateOutput{
					Kind:         "return",
					TrackIndex:   &idx,
					Name:         rts[idx].Name,
					ReturnsAfter: &after,
				}, nil

			default:
				return TrackCreateOutput{}, fmt.Errorf("kind must be midi, audio, or return, got %q", in.Kind)
			}
		},
	})
}

func newAbletonTrackState(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackStateInput, TrackStateOutput]{
		Name:        "ableton_track_state",
		Description: "Ableton Live: read track name and input routing (when called with only track_index) or batch-set name, mute, solo, arm, monitoring (0=In, 1=Auto, 2=Off), and/or input_routing.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in TrackStateInput) (TrackStateOutput, error) {
			if in.TrackIndex < 0 {
				return TrackStateOutput{}, errors.New("track_index must be >= 0")
			}
			if in.Monitoring != nil && (*in.Monitoring < 0 || *in.Monitoring > 2) {
				return TrackStateOutput{}, errors.New("monitoring must be 0 (In), 1 (Auto), or 2 (Off)")
			}

			routing := strings.TrimSpace(in.InputRouting)
			hasWrite := in.Name != nil || in.Mute != nil || in.Solo != nil || in.Arm != nil || in.Monitoring != nil || routing != ""

			out := TrackStateOutput{TrackIndex: in.TrackIndex}
			if !hasWrite {
				r, err := client.TrackInputRouting(ctx, in.TrackIndex)
				if err != nil {
					return TrackStateOutput{}, err
				}
				if name, err := client.TrackName(ctx, in.TrackIndex); err == nil {
					out.Name = name
				}
				out.InputRouting = r.Current
				out.AvailableRoutings = r.Available
				return out, nil
			}

			if in.Name != nil {
				if err := client.SetTrackName(ctx, in.TrackIndex, *in.Name); err != nil {
					return TrackStateOutput{}, err
				}
				out.Name = *in.Name
			}
			if in.Mute != nil {
				if err := client.SetTrackMute(ctx, in.TrackIndex, *in.Mute); err != nil {
					return TrackStateOutput{}, err
				}
				v := *in.Mute
				out.Mute = &v
			}
			if in.Solo != nil {
				if err := client.SetTrackSolo(ctx, in.TrackIndex, *in.Solo); err != nil {
					return TrackStateOutput{}, err
				}
				v := *in.Solo
				out.Solo = &v
			}
			if in.Arm != nil {
				if err := client.SetTrackArm(ctx, in.TrackIndex, *in.Arm); err != nil {
					return TrackStateOutput{}, err
				}
				v := *in.Arm
				out.Arm = &v
			}
			if in.Monitoring != nil {
				if err := client.SetTrackMonitoring(ctx, in.TrackIndex, *in.Monitoring); err != nil {
					return TrackStateOutput{}, err
				}
				v := *in.Monitoring
				out.Monitoring = &v
			}
			if routing != "" {
				if err := client.SetTrackInputRouting(ctx, in.TrackIndex, routing); err != nil {
					return TrackStateOutput{}, err
				}
				out.InputRouting = routing
			}
			return out, nil
		},
	})
}

func newAbletonTrackManage(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackManageInput, TrackManageOutput]{
		Name:        "ableton_track_manage",
		Description: "Ableton Live: duplicate a track (action=duplicate), duplicate into a dry/wet pair (action=duplicate_for_processing), or delete a track (action=delete, destructive — requires confirm=true; omit/false returns a rich preview with track name and devices without deleting).",
		Annotations: mcpserver.Destructive(),
		Handler: func(ctx context.Context, in TrackManageInput) (TrackManageOutput, error) {
			if in.TrackIndex < 0 {
				return TrackManageOutput{}, errors.New("track_index must be >= 0")
			}
			action := strings.ToLower(strings.TrimSpace(in.Action))
			switch action {
			case "duplicate":
				return duplicateTrack(ctx, client, in)
			case "duplicate_for_processing":
				return duplicateTrackForProcessing(ctx, client, in)
			case "delete":
				return deleteTrack(ctx, client, in)
			default:
				return TrackManageOutput{}, fmt.Errorf("action must be duplicate, duplicate_for_processing, or delete, got %q", in.Action)
			}
		},
	})
}

func duplicateTrack(ctx context.Context, client *live.Client, in TrackManageInput) (TrackManageOutput, error) {
	before, err := client.NumTracks(ctx)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("get num tracks: %w", err)
	}
	if in.TrackIndex >= before {
		return TrackManageOutput{}, fmt.Errorf("track_index %d out of range (%d tracks)", in.TrackIndex, before)
	}
	if err := client.DuplicateTrack(ctx, in.TrackIndex); err != nil {
		return TrackManageOutput{}, fmt.Errorf("duplicate track: %w", err)
	}
	after, err := client.NumTracks(ctx)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("verify duplicate: %w", err)
	}
	if after != before+1 {
		return TrackManageOutput{}, fmt.Errorf("duplicate did not add a track (before=%d after=%d)", before, after)
	}
	newIndex := in.TrackIndex + 1
	name := strings.TrimSpace(in.Name)
	if name != "" {
		if err := client.SetTrackName(ctx, newIndex, name); err != nil {
			return TrackManageOutput{}, fmt.Errorf("set track name: %w", err)
		}
	} else {
		name, _ = client.TrackName(ctx, newIndex)
	}
	return TrackManageOutput{
		Action:       "duplicate",
		TrackIndex:   in.TrackIndex,
		NewIndex:     &newIndex,
		Name:         name,
		TracksBefore: &before,
		TracksAfter:  &after,
	}, nil
}

func duplicateTrackForProcessing(ctx context.Context, client *live.Client, in TrackManageInput) (TrackManageOutput, error) {
	origName, err := client.TrackName(ctx, in.TrackIndex)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("get track name: %w", err)
	}
	before, err := client.NumTracks(ctx)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("get num tracks: %w", err)
	}
	if in.TrackIndex >= before {
		return TrackManageOutput{}, fmt.Errorf("track_index %d out of range (%d tracks)", in.TrackIndex, before)
	}
	if err := client.DuplicateTrack(ctx, in.TrackIndex); err != nil {
		return TrackManageOutput{}, fmt.Errorf("duplicate track: %w", err)
	}
	after, err := client.NumTracks(ctx)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("verify duplicate: %w", err)
	}
	if after != before+1 {
		return TrackManageOutput{}, fmt.Errorf("duplicate did not add a track (before=%d after=%d)", before, after)
	}

	dryIndex := in.TrackIndex
	wetIndex := in.TrackIndex + 1
	wetName := strings.TrimSpace(in.Name)
	if wetName == "" {
		wetName = strings.TrimSpace(origName + " wet")
	}
	if err := client.SetTrackName(ctx, wetIndex, wetName); err != nil {
		return TrackManageOutput{}, fmt.Errorf("name wet track: %w", err)
	}

	dryName := origName
	if in.DrySuffix != "" {
		dryName = origName + in.DrySuffix
		if err := client.SetTrackName(ctx, dryIndex, dryName); err != nil {
			return TrackManageOutput{}, fmt.Errorf("name dry track: %w", err)
		}
	}

	return TrackManageOutput{
		Action:       "duplicate_for_processing",
		TrackIndex:   in.TrackIndex,
		DryIndex:     &dryIndex,
		DryName:      dryName,
		WetIndex:     &wetIndex,
		WetName:      wetName,
		TracksBefore: &before,
		TracksAfter:  &after,
	}, nil
}

func deleteTrack(ctx context.Context, client *live.Client, in TrackManageInput) (TrackManageOutput, error) {
	before, err := client.NumTracks(ctx)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("get num tracks: %w", err)
	}
	if in.TrackIndex >= before {
		return TrackManageOutput{}, fmt.Errorf("track_index %d out of range (%d tracks)", in.TrackIndex, before)
	}
	name, _ := client.TrackName(ctx, in.TrackIndex)
	if !in.Confirm {
		devs, _ := client.DeviceNames(ctx, in.TrackIndex)
		devDesc := "no devices"
		if len(devs) > 0 {
			devDesc = fmt.Sprintf("%d devices: %s", len(devs), strings.Join(devs, ", "))
		}
		return TrackManageOutput{}, requireConfirm(false, "delete_track",
			fmt.Sprintf("track %d %q (%s; %d total tracks → %d)", in.TrackIndex, name, devDesc, before, before-1))
	}
	if err := client.DeleteTrack(ctx, in.TrackIndex); err != nil {
		return TrackManageOutput{}, fmt.Errorf("delete track: %w", err)
	}
	after, err := client.NumTracks(ctx)
	if err != nil {
		return TrackManageOutput{}, fmt.Errorf("verify delete: %w", err)
	}
	if after != before-1 {
		return TrackManageOutput{}, fmt.Errorf("delete did not remove a track (before=%d after=%d)", before, after)
	}
	return TrackManageOutput{
		Action:       "delete",
		TrackIndex:   in.TrackIndex,
		Name:         name,
		TracksBefore: &before,
		TracksAfter:  &after,
	}, nil
}
