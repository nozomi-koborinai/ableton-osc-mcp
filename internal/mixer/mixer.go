// Package mixer implements dB mixer level resolution, mix snapshot capture and
// transactional restore, and iterative meter-based autogain against Ableton Live.
package mixer

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

// LevelChange specifies how a mixer level should change: exactly one of Raw,
// DB, or DeltaDB must be set.
type LevelChange struct {
	Raw     *float64
	DB      *float64
	DeltaDB *float64
}

func dbPatchMissingError() error {
	return &actionerr.Error{
		Code:     "mixer_db_patch_missing",
		Message:  "this AbletonOSC install has no dB mixer handlers",
		NextStep: "Copy remote-script/abletonosc/browser.py and master.py into AbletonOSC again, then restart Live (or send /live/api/reload). Raw values (0.0-1.0) keep working meanwhile.",
		Err:      live.ErrMixerDBPatchMissing,
	}
}

// IsDBPatchMissing reports whether err indicates the dB mixer patch is missing.
func IsDBPatchMissing(err error) bool {
	return errors.Is(err, live.ErrMixerDBPatchMissing)
}

// MapError turns live mixer status errors into structured actionable errors.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, live.ErrMixerDBPatchMissing) {
		return dbPatchMissingError()
	}
	var se *live.StatusError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case "invalid_track_index":
		return &actionerr.Error{
			Code:     se.Code,
			Message:  se.Message,
			NextStep: "Call ableton_snapshot and pick a valid track_index.",
			Err:      se,
		}
	case "invalid_send_index":
		return &actionerr.Error{
			Code:     se.Code,
			Message:  se.Message,
			NextStep: "Call ableton_snapshot or ableton_mixer_level; send_index matches return track order (0=A, 1=B, …).",
			Err:      se,
		}
	case "level_out_of_range":
		return &actionerr.Error{
			Code:     se.Code,
			Message:  se.Message,
			NextStep: "Ask for a level within the fader's range.",
			Err:      se,
		}
	default:
		return err
	}
}

// QueryLevel reads a mixer target's raw position and dB display string.
func QueryLevel(ctx context.Context, c *live.Client, t live.MixerTarget) (live.MixerLevel, error) {
	level, err := c.MixerLevel(ctx, t)
	return level, MapError(err)
}

// QueryTrackVolumesDB reads every regular track's volume in dB.
func QueryTrackVolumesDB(ctx context.Context, c *live.Client) ([]live.MixerLevel, error) {
	levels, err := c.TrackVolumesDB(ctx)
	return levels, MapError(err)
}

// ApplyLevelChange validates change, resolves dB to a raw position when needed,
// writes it via Live's stock setter, and reads the resulting level back.
// rawField names the raw input ("volume" or "value") in error messages.
func ApplyLevelChange(ctx context.Context, c *live.Client, t live.MixerTarget, change LevelChange, rawField string) (live.MixerLevel, error) {
	given := 0
	for _, v := range []*float64{change.Raw, change.DB, change.DeltaDB} {
		if v != nil {
			given++
			if math.IsNaN(*v) || math.IsInf(*v, 0) {
				return live.MixerLevel{}, invalidLevelChange(rawField, "values must be finite numbers")
			}
		}
	}
	if given != 1 {
		return live.MixerLevel{}, invalidLevelChange(rawField, fmt.Sprintf("got %d of them", given))
	}

	var raw float64
	switch {
	case change.Raw != nil:
		if *change.Raw < 0 || *change.Raw > 1 {
			return live.MixerLevel{}, invalidLevelChange(rawField, rawField+" must be 0.0 to 1.0")
		}
		raw = *change.Raw
	case change.DB != nil:
		resolved, err := c.ResolveRawForDB(ctx, t, *change.DB)
		if err != nil {
			return live.MixerLevel{}, MapError(err)
		}
		raw = resolved
	default:
		current, err := QueryLevel(ctx, c, t)
		if err != nil {
			return live.MixerLevel{}, err
		}
		if current.Silent {
			return live.MixerLevel{}, actionerr.New("delta_from_silence",
				"the level is at -inf dB, so a dB change has nothing to start from",
				"Set an absolute level with db instead.")
		}
		resolved, err := c.ResolveRawForDB(ctx, t, current.DB+*change.DeltaDB)
		if err != nil {
			return live.MixerLevel{}, MapError(err)
		}
		raw = resolved
	}

	if err := c.SetMixerTargetRaw(ctx, t, raw); err != nil {
		return live.MixerLevel{}, err
	}
	level, err := QueryLevel(ctx, c, t)
	if IsDBPatchMissing(err) {
		return live.MixerLevel{Raw: raw}, nil // set by raw value on an old patch: no display to report
	}
	return level, err
}

func invalidLevelChange(rawField, detail string) error {
	return actionerr.New("invalid_level_change",
		fmt.Sprintf("give exactly one of %s, db, delta_db (%s)", rawField, detail),
		fmt.Sprintf("Use db for an absolute level (e.g. -6), delta_db for a change (e.g. -2), or %s for a raw position 0.0-1.0.", rawField))
}
