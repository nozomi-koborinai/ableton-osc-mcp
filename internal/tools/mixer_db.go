package tools

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

// levelChange says how a level should change: exactly one of a raw position,
// an absolute dB value, or a dB delta from the current level.
type levelChange struct {
	Raw     *float64
	DB      *float64
	DeltaDB *float64
}

var errMixerDBPatchMissing = &ActionableError{
	Code:     "mixer_db_patch_missing",
	Message:  "this AbletonOSC install has no dB mixer handlers",
	NextStep: "Copy remote-script/abletonosc/browser.py and master.py into AbletonOSC again, then restart Live (or send /live/api/reload). Raw values (0.0-1.0) keep working meanwhile.",
	Err:      live.ErrMixerDBPatchMissing,
}

func isMixerDBPatchMissing(err error) bool {
	return errors.Is(err, errMixerDBPatchMissing) || errors.Is(err, live.ErrMixerDBPatchMissing)
}

func mapMixerError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, live.ErrMixerDBPatchMissing) {
		return errMixerDBPatchMissing
	}
	var se *live.StatusError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case "invalid_track_index":
		return &ActionableError{
			Code:     se.Code,
			Message:  se.Message,
			NextStep: "Call ableton_get_track_names and pick a valid track_index.",
			Err:      se,
		}
	case "invalid_send_index":
		return &ActionableError{
			Code:     se.Code,
			Message:  se.Message,
			NextStep: "Call ableton_get_return_tracks; send_index matches return track order (0=A, 1=B, …).",
			Err:      se,
		}
	case "level_out_of_range":
		return &ActionableError{
			Code:     se.Code,
			Message:  se.Message,
			NextStep: "Ask for a level within the fader's range.",
			Err:      se,
		}
	default:
		return err
	}
}

func queryMixerLevel(ctx context.Context, c *live.Client, t live.MixerTarget) (live.MixerLevel, error) {
	level, err := c.MixerLevel(ctx, t)
	return level, mapMixerError(err)
}

func queryTrackVolumesDB(ctx context.Context, c *live.Client) ([]live.MixerLevel, error) {
	levels, err := c.TrackVolumesDB(ctx)
	return levels, mapMixerError(err)
}

// applyLevelChange validates the request, resolves dB to a raw position when
// needed, sets it with the stock setter, and reads the level back. rawField
// names the raw input ("volume" or "value") for error messages.
func applyLevelChange(ctx context.Context, c *live.Client, t live.MixerTarget, change levelChange, rawField string) (live.MixerLevel, error) {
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
			return live.MixerLevel{}, mapMixerError(err)
		}
		raw = resolved
	default:
		current, err := queryMixerLevel(ctx, c, t)
		if err != nil {
			return live.MixerLevel{}, err
		}
		if current.Silent {
			return live.MixerLevel{}, actionable("delta_from_silence",
				"the level is at -inf dB, so a dB change has nothing to start from",
				"Set an absolute level with db instead.")
		}
		resolved, err := c.ResolveRawForDB(ctx, t, current.DB+*change.DeltaDB)
		if err != nil {
			return live.MixerLevel{}, mapMixerError(err)
		}
		raw = resolved
	}

	if err := c.SetMixerTargetRaw(ctx, t, raw); err != nil {
		return live.MixerLevel{}, err
	}
	level, err := queryMixerLevel(ctx, c, t)
	if isMixerDBPatchMissing(err) {
		return live.MixerLevel{Raw: raw}, nil // set by raw value on an old patch: no display to report
	}
	return level, err
}

func invalidLevelChange(rawField, detail string) error {
	return actionable("invalid_level_change",
		fmt.Sprintf("give exactly one of %s, db, delta_db (%s)", rawField, detail),
		fmt.Sprintf("Use db for an absolute level (e.g. -6), delta_db for a change (e.g. -2), or %s for a raw position 0.0-1.0.", rawField))
}
