package audition

import (
	"context"
	"fmt"
	"sort"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

// State holds the value of everything any variant touches. A clip value of -1
// means nothing is playing on that track.
type State struct {
	Clips   map[int]int
	Volumes map[int]float64
	Devices map[[2]int]bool
}

// VariantState is one variant with its mix deltas already resolved to raw fader
// positions. It names only what the variant itself changes.
type VariantState struct {
	Label       string
	Description string
	Clips       map[int]int
	Volumes     map[int]float64
	Devices     map[[2]int]bool
}

// CommandKind identifies one atomic Live transition step.
type CommandKind uint8

const (
	CmdStopTrack CommandKind = iota
	CmdFireClip
	CmdSetVolume
	CmdSetDeviceActive
)

// Command is one state transition step. Quantized commands (clip fires and
// stops) take effect on the next bar line and are sent ahead of it; the rest
// take effect immediately and are sent just before the line.
type Command struct {
	Kind        CommandKind
	TrackIndex  int
	SlotIndex   int
	DeviceIndex int
	Volume      float64
	Active      bool
	Quantized   bool
}

func (cmd Command) send(ctx context.Context, client *live.Client) error {
	switch cmd.Kind {
	case CmdStopTrack:
		if err := client.StopTrackClips(ctx, cmd.TrackIndex); err != nil {
			return fmt.Errorf("stop track %d clips: %w", cmd.TrackIndex, err)
		}
	case CmdFireClip:
		if err := client.FireClipSlot(ctx, cmd.TrackIndex, cmd.SlotIndex); err != nil {
			return fmt.Errorf("fire clip [%d,%d]: %w", cmd.TrackIndex, cmd.SlotIndex, err)
		}
	case CmdSetVolume:
		if err := client.SetTrackVolumeRaw(ctx, cmd.TrackIndex, cmd.Volume); err != nil {
			return fmt.Errorf("set track %d volume: %w", cmd.TrackIndex, err)
		}
	case CmdSetDeviceActive:
		val := 0.0
		if cmd.Active {
			val = 1.0
		}
		if err := client.SetDeviceParameter(ctx, cmd.TrackIndex, cmd.DeviceIndex, live.DeviceOnParameter, val); err != nil {
			return fmt.Errorf("set device [%d,%d] active: %w", cmd.TrackIndex, cmd.DeviceIndex, err)
		}
	}
	return nil
}

// StateFor overlays v's own changes onto baseline without mutating baseline.
func StateFor(baseline State, v VariantState) State {
	out := State{
		Clips:   make(map[int]int, len(baseline.Clips)),
		Volumes: make(map[int]float64, len(baseline.Volumes)),
		Devices: make(map[[2]int]bool, len(baseline.Devices)),
	}
	for k, val := range baseline.Clips {
		out.Clips[k] = val
	}
	for k, val := range baseline.Volumes {
		out.Volumes[k] = val
	}
	for k, val := range baseline.Devices {
		out.Devices[k] = val
	}
	for k, val := range v.Clips {
		out.Clips[k] = val
	}
	for k, val := range v.Volumes {
		out.Volumes[k] = val
	}
	for k, val := range v.Devices {
		out.Devices[k] = val
	}
	return out
}

// CommandsBetween lists the commands required to transition from one State to
// another in deterministic order, omitting anything already matching.
func CommandsBetween(from, to State) []Command {
	var cmds []Command

	tracks := make([]int, 0, len(to.Clips))
	for track := range to.Clips {
		tracks = append(tracks, track)
	}
	sort.Ints(tracks)
	for _, track := range tracks {
		slot := to.Clips[track]
		if from.Clips[track] == slot {
			continue
		}
		if slot < 0 {
			cmds = append(cmds, Command{Kind: CmdStopTrack, TrackIndex: track, Quantized: true})
		} else {
			cmds = append(cmds, Command{Kind: CmdFireClip, TrackIndex: track, SlotIndex: slot, Quantized: true})
		}
	}

	tracks = tracks[:0]
	for track := range to.Volumes {
		tracks = append(tracks, track)
	}
	sort.Ints(tracks)
	for _, track := range tracks {
		if from.Volumes[track] != to.Volumes[track] {
			cmds = append(cmds, Command{Kind: CmdSetVolume, TrackIndex: track, Volume: to.Volumes[track]})
		}
	}

	keys := make([][2]int, 0, len(to.Devices))
	for key := range to.Devices {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	for _, key := range keys {
		if from.Devices[key] != to.Devices[key] {
			cmds = append(cmds, Command{
				Kind:        CmdSetDeviceActive,
				TrackIndex:  key[0],
				DeviceIndex: key[1],
				Active:      to.Devices[key],
			})
		}
	}
	return cmds
}

// RestoreCommands deduplicates every command needed to put Live back to
// baseline from any of the given states.
func RestoreCommands(baseline State, states ...State) []Command {
	var out []Command
	for _, state := range states {
		for _, cmd := range CommandsBetween(state, baseline) {
			known := false
			for _, have := range out {
				if have == cmd {
					known = true
					break
				}
			}
			if !known {
				out = append(out, cmd)
			}
		}
	}
	return out
}
