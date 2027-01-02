package audition

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	// IndicatorTrackName is the audio track at the end of the set whose name
	// shows which variant is currently sounding.
	IndicatorTrackName   = "Audition"
	indicatorPrefix      = "Audition ▶"
	maxIndicatorDesc     = 40
	auditionSettleSec    = 0.15
	cleanupTimeoutBudget = 15 * time.Second
)

func invalidAudition(format string, args ...any) error {
	return actionerr.New("invalid_audition", fmt.Sprintf(format, args...),
		"Fix that and call again. Nothing in Live was touched.")
}

func targetMissing(format string, args ...any) error {
	return actionerr.New("audition_target_missing", fmt.Sprintf(format, args...),
		"Call ableton_snapshot (detail=full) to see the tracks, clips and devices that exist. Variant clips have to be written before they can be auditioned. Nothing in Live was touched.")
}

// ValidateShape checks everything about req that can be validated without Live.
func ValidateShape(req Request) (Order, error) {
	order := Order{Bars: req.BarsPerVariant, Commit: -1}
	if order.Bars == 0 {
		order.Bars = DefaultBars
	}
	if order.Bars < 1 || order.Bars > MaxBars {
		return order, invalidAudition("bars_per_variant must be 1 to %d, got %d", MaxBars, req.BarsPerVariant)
	}
	if n := len(req.Variants); n < MinVariants || n > MaxVariants {
		return order, invalidAudition("an audition takes %d to %d variants, got %d", MinVariants, MaxVariants, n)
	}

	byLabel := make(map[string]int, len(req.Variants))
	for i, v := range req.Variants {
		label := strings.TrimSpace(v.Label)
		if n := utf8.RuneCountInString(label); n < 1 || n > MaxLabelLen {
			return order, invalidAudition("variant %d: label must be 1 to %d characters", i, MaxLabelLen)
		}
		key := strings.ToLower(label)
		if _, dup := byLabel[key]; dup {
			return order, invalidAudition("label %q is used twice", label)
		}
		byLabel[key] = i
		if n := utf8.RuneCountInString(strings.TrimSpace(v.Description)); n < 1 || n > MaxDescLen {
			return order, invalidAudition("variant %s: description must be 1 to %d characters", label, MaxDescLen)
		}
		if err := validateVariantTargets(label, v); err != nil {
			return order, err
		}
	}

	find := func(field, label string) (int, error) {
		i, ok := byLabel[strings.ToLower(strings.TrimSpace(label))]
		if !ok {
			return 0, invalidAudition("%s names %q, which is not one of the variants", field, label)
		}
		return i, nil
	}
	if req.Commit != "" {
		if len(req.Play) > 0 {
			return order, invalidAudition("give play or commit, not both: commit plays nothing")
		}
		i, err := find("commit", req.Commit)
		if err != nil {
			return order, err
		}
		order.Commit = i
		return order, nil
	}
	if len(req.Play) > MaxPlays {
		return order, invalidAudition("play takes up to %d labels, got %d", MaxPlays, len(req.Play))
	}
	for _, label := range req.Play {
		i, err := find("play", label)
		if err != nil {
			return order, err
		}
		order.Play = append(order.Play, i)
	}
	if len(order.Play) == 0 {
		for i := range req.Variants {
			order.Play = append(order.Play, i)
		}
	}
	return order, nil
}

func validateVariantTargets(label string, v Variant) error {
	clipTracks := map[int]bool{}
	for _, c := range v.Clips {
		if c.TrackIndex < 0 || c.ClipIndex < 0 {
			return invalidAudition("variant %s: track_index and clip_index must be 0 or more", label)
		}
		if clipTracks[c.TrackIndex] {
			return invalidAudition("variant %s names two clips for track %d; a track plays one clip at a time", label, c.TrackIndex)
		}
		clipTracks[c.TrackIndex] = true
	}
	mixTracks := map[int]bool{}
	for _, m := range v.Mix {
		if m.TrackIndex < 0 {
			return invalidAudition("variant %s: track_index must be 0 or more", label)
		}
		if math.IsNaN(m.DeltaDB) || math.Abs(m.DeltaDB) > MaxDeltaDB {
			return invalidAudition("variant %s: delta_db must be within ±%.0f dB, got %v", label, MaxDeltaDB, m.DeltaDB)
		}
		if mixTracks[m.TrackIndex] {
			return invalidAudition("variant %s changes the volume of track %d twice", label, m.TrackIndex)
		}
		mixTracks[m.TrackIndex] = true
	}
	devices := map[[2]int]bool{}
	for _, d := range v.Devices {
		if d.TrackIndex < 0 || d.DeviceIndex < 0 {
			return invalidAudition("variant %s: track_index and device_index must be 0 or more", label)
		}
		key := [2]int{d.TrackIndex, d.DeviceIndex}
		if devices[key] {
			return invalidAudition("variant %s switches device %d of track %d twice", label, d.DeviceIndex, d.TrackIndex)
		}
		devices[key] = true
	}
	return nil
}

func checkTargets(ctx context.Context, c *live.Client, variants []Variant) error {
	numTracks, err := c.NumTracks(ctx)
	if err != nil {
		return fmt.Errorf("get track count: %w", err)
	}
	numScenes := -1
	deviceCounts := map[int]int{}
	for _, v := range variants {
		label := strings.TrimSpace(v.Label)
		for _, clip := range v.Clips {
			if clip.TrackIndex >= numTracks {
				return targetMissing("variant %s: there is no track %d (the set has %d)", label, clip.TrackIndex, numTracks)
			}
			if numScenes < 0 {
				if numScenes, err = c.NumScenes(ctx); err != nil {
					return err
				}
			}
			if clip.ClipIndex >= numScenes {
				return targetMissing("variant %s: there is no clip slot %d (the set has %d scenes)", label, clip.ClipIndex, numScenes)
			}
			has, err := c.SlotHasClip(ctx, clip.TrackIndex, clip.ClipIndex)
			if err != nil {
				return fmt.Errorf("look for the clip of variant %s: %w", label, err)
			}
			if !has {
				return targetMissing("variant %s: track %d has no clip in slot %d", label, clip.TrackIndex, clip.ClipIndex)
			}
		}
		for _, m := range v.Mix {
			if m.TrackIndex >= numTracks {
				return targetMissing("variant %s: there is no track %d (the set has %d)", label, m.TrackIndex, numTracks)
			}
		}
		for _, d := range v.Devices {
			if d.TrackIndex >= numTracks {
				return targetMissing("variant %s: there is no track %d (the set has %d)", label, d.TrackIndex, numTracks)
			}
			count, known := deviceCounts[d.TrackIndex]
			if !known {
				count, err = c.NumDevices(ctx, d.TrackIndex)
				if err != nil {
					return fmt.Errorf("count the devices of track %d: %w", d.TrackIndex, err)
				}
				deviceCounts[d.TrackIndex] = count
			}
			if d.DeviceIndex >= count {
				return targetMissing("variant %s: track %d has no device %d (it has %d)", label, d.TrackIndex, d.DeviceIndex, count)
			}
		}
	}
	return nil
}

func captureBaseline(ctx context.Context, c *live.Client, variants []Variant) (State, map[int]live.MixerLevel, error) {
	baseline := State{Clips: map[int]int{}, Volumes: map[int]float64{}, Devices: map[[2]int]bool{}}
	levels := map[int]live.MixerLevel{}
	for _, v := range variants {
		for _, clip := range v.Clips {
			if _, done := baseline.Clips[clip.TrackIndex]; done {
				continue
			}
			slot, err := c.PlayingSlotIndex(ctx, clip.TrackIndex)
			if err != nil {
				return baseline, nil, fmt.Errorf("get the playing clip of track %d: %w", clip.TrackIndex, err)
			}
			if slot < 0 {
				slot = -1
			}
			baseline.Clips[clip.TrackIndex] = slot
		}
		for _, m := range v.Mix {
			if _, done := levels[m.TrackIndex]; done {
				continue
			}
			level, err := mixer.QueryLevel(ctx, c, live.TrackVolumeTarget(m.TrackIndex))
			if err != nil {
				return baseline, nil, err
			}
			levels[m.TrackIndex] = level
			baseline.Volumes[m.TrackIndex] = level.Raw
		}
		for _, d := range v.Devices {
			key := [2]int{d.TrackIndex, d.DeviceIndex}
			if _, done := baseline.Devices[key]; done {
				continue
			}
			active, err := c.DeviceOn(ctx, d.TrackIndex, d.DeviceIndex)
			if err != nil {
				return baseline, nil, fmt.Errorf("read the on/off switch of device %d on track %d: %w", d.DeviceIndex, d.TrackIndex, err)
			}
			baseline.Devices[key] = active
		}
	}
	return baseline, levels, nil
}

func resolveVariants(ctx context.Context, c *live.Client, variants []Variant, levels map[int]live.MixerLevel) ([]VariantState, error) {
	out := make([]VariantState, 0, len(variants))
	for _, v := range variants {
		state := VariantState{
			Label:       strings.TrimSpace(v.Label),
			Description: strings.TrimSpace(v.Description),
			Clips:       map[int]int{},
			Volumes:     map[int]float64{},
			Devices:     map[[2]int]bool{},
		}
		for _, clip := range v.Clips {
			state.Clips[clip.TrackIndex] = clip.ClipIndex
		}
		for _, m := range v.Mix {
			level := levels[m.TrackIndex]
			if m.DeltaDB == 0 {
				continue
			}
			if level.Silent {
				return nil, actionerr.New("delta_from_silence",
					fmt.Sprintf("variant %s: track %d is at -inf dB, so a dB change has nothing to start from", state.Label, m.TrackIndex),
					"Set an absolute level first with ableton_mixer_level (db), then audition changes from there.")
			}
			raw, err := c.ResolveRawForDB(ctx, live.TrackVolumeTarget(m.TrackIndex), level.DB+m.DeltaDB)
			if err != nil {
				return nil, mixer.MapError(err)
			}
			state.Volumes[m.TrackIndex] = raw
		}
		for _, d := range v.Devices {
			state.Devices[[2]int{d.TrackIndex, d.DeviceIndex}] = d.Active
		}
		out = append(out, state)
	}
	return out, nil
}

type run struct {
	ctx         context.Context
	client      *live.Client
	sleep       timing.Sleeper
	tempo       float64
	beatsPerBar float64
	baseline    State
	current     State
	pending     *State
}

func (r *run) switchTo(next State, line float64) error {
	cmds := CommandsBetween(r.current, next)
	steps := []struct {
		at        float64
		quantized bool
	}{
		{line - timing.BarLeadBeats(r.tempo, r.beatsPerBar), true},
		{line - auditionSettleSec*r.tempo/60, false},
	}
	// In a very short bar the launch lead is briefer than the settle time.
	// Faders and devices still go out on time, ahead of the launches.
	if steps[1].at < steps[0].at {
		steps[0], steps[1] = steps[1], steps[0]
	}
	for _, step := range steps {
		if err := timing.WaitUntilSongTime(r.ctx, r.client, r.sleep, step.at, r.tempo); err != nil {
			return err
		}
		launching := false
		for _, cmd := range cmds {
			launching = launching || (cmd.Quantized && step.quantized)
		}
		if launching {
			if err := timing.EnsureStillPlaying(r.ctx, r.client); err != nil {
				return err
			}
		}
		for _, cmd := range cmds {
			if cmd.Quantized != step.quantized {
				continue
			}
			r.pending = &next
			if err := cmd.send(r.ctx, r.client); err != nil {
				return err
			}
		}
	}
	if err := timing.WaitUntilSongTime(r.ctx, r.client, r.sleep, line, r.tempo); err != nil {
		return err
	}
	r.current, r.pending = next, nil
	return nil
}

func (r *run) putBack() {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), cleanupTimeoutBudget)
	defer cancel()

	states := []State{r.current}
	if r.pending != nil {
		states = append(states, *r.pending)
	}
	playing, err := timing.IsPlaying(cleanupCtx, r.client)
	stopped := err == nil && !playing

	landed := math.NaN()
	if err == nil && playing {
		if now, err := timing.CurrentSongTime(cleanupCtx, r.client); err == nil {
			landed = timing.CeilBarBeat(now, r.beatsPerBar)
			if landed-now < timing.BarLeadBeats(r.tempo, r.beatsPerBar) {
				landed += r.beatsPerBar
			}
		}
	}

	launched, quantized := false, false
	for _, cmd := range RestoreCommands(r.baseline, states...) {
		_ = cmd.send(cleanupCtx, r.client)
		launched = launched || cmd.Kind == CmdFireClip
		quantized = quantized || cmd.Quantized
	}
	switch {
	case stopped && launched:
		_ = r.client.StopPlaying(cleanupCtx)
	case quantized && !math.IsNaN(landed):
		_ = timing.WaitUntilSongTime(cleanupCtx, r.client, r.sleep, landed, r.tempo)
	}
	r.current, r.pending = r.baseline, nil
}

func (r *run) failure(sounding, target string, err error) error {
	if errors.Is(err, timing.ErrTransportStopped) {
		where := "before the first variant had started"
		if sounding != "" {
			where = "while variant " + sounding + " was playing"
		}
		return &actionerr.Error{
			Code:     "audition_interrupted",
			Message:  "playback was stopped " + where + "; faders, devices and clips are back where they were",
			NextStep: "Ask the listener whether they heard enough to choose. To play it again, call ableton_audition again; it starts playback itself.",
			Err:      err,
		}
	}
	return &actionerr.Error{
		Code:     "audition_failed",
		Message:  fmt.Sprintf("could not switch to %s: %v; faders, devices and clips are back where they were", target, err),
		NextStep: "Call ableton_diagnose to see whether Live still answers, then run the audition again.",
		Err:      err,
	}
}

// Run validates req, runs an N-way bar-synchronized audition or commits one
// variant, and guarantees Live's baseline state is restored on completion,
// failure, transport stop, or context cancellation.
func Run(ctx context.Context, client *live.Client, sleep timing.Sleeper, req Request) (Result, error) {
	order, err := ValidateShape(req)
	if err != nil {
		return Result{}, err
	}
	sleep = timing.ResolveSleeper(sleep)
	if err := checkTargets(ctx, client, req.Variants); err != nil {
		return Result{}, err
	}
	baseline, levels, err := captureBaseline(ctx, client, req.Variants)
	if err != nil {
		return Result{}, err
	}
	variants, err := resolveVariants(ctx, client, req.Variants, levels)
	if err != nil {
		return Result{}, err
	}
	tempo, err := timing.Tempo(ctx, client)
	if err != nil {
		return Result{}, err
	}
	beatsPerBar, err := timing.BeatsPerBar(ctx, client)
	if err != nil {
		return Result{}, err
	}
	r := &run{
		ctx:         ctx,
		client:      client,
		sleep:       sleep,
		tempo:       tempo,
		beatsPerBar: beatsPerBar,
		baseline:    baseline,
		current:     baseline,
	}
	out := Result{Played: []Played{}, BarsPerVariant: order.Bars, TempoBPM: tempo}

	if order.Commit >= 0 {
		return r.commit(out, req, variants[order.Commit])
	}
	return r.play(out, req, order, variants)
}

func (r *run) onBarGrid() (started bool, undo func(), err error) {
	previous, err := timing.ClipTriggerQuantization(r.ctx, r.client)
	if err != nil {
		return false, nil, err
	}
	if err := r.client.SetClipTriggerQuantization(r.ctx, timing.BarQuantization); err != nil {
		return false, nil, fmt.Errorf("set clip trigger quantization: %w", err)
	}
	undo = func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), cleanupTimeoutBudget)
		defer cancel()
		_ = r.client.SetClipTriggerQuantization(cleanupCtx, previous)
	}
	if started, err = timing.EnsurePlayback(r.ctx, r.client, false); err != nil {
		undo()
		return false, nil, err
	}
	return started, undo, nil
}

func (r *run) play(out Result, req Request, order Order, variants []VariantState) (Result, error) {
	indicator, shown, err := EnsureIndicator(r.ctx, r.client, r.sleep)
	if err != nil {
		return Result{}, err
	}
	show := func(name string) {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), cleanupTimeoutBudget)
		defer cancel()
		if name != shown && r.client.SetTrackName(cleanupCtx, indicator, name) == nil {
			shown = name
		}
	}
	started, undoGrid, err := r.onBarGrid()
	if err != nil {
		show(IndicatorTrackName)
		return Result{}, err
	}
	out.PlaybackStarted = started
	fail := func(sounding, target string, cause error) (Result, error) {
		r.putBack()
		show(IndicatorTrackName)
		undoGrid()
		return Result{}, r.failure(sounding, target, cause)
	}

	sounding := ""
	_, line, err := timing.NextSafeBarLine(r.ctx, r.client, r.sleep, r.tempo, r.beatsPerBar)
	if err != nil {
		return fail(sounding, "the first variant", err)
	}
	first := line
	for _, index := range order.Play {
		v := variants[index]
		if err := r.switchTo(StateFor(r.baseline, v), line); err != nil {
			return fail(sounding, "variant "+v.Label, err)
		}
		sounding = v.Label
		show(indicatorNameFor(v))
		out.Played = append(out.Played, Played{
			Label:       v.Label,
			Description: v.Description,
			StartBar:    int(math.Round(line/r.beatsPerBar)) + 1,
			StartSec:    (line - first) * 60 / r.tempo,
		})
		line += float64(order.Bars) * r.beatsPerBar
	}
	if err := r.switchTo(r.baseline, line); err != nil {
		return fail(sounding, "the original state", err)
	}
	show(IndicatorTrackName)
	undoGrid()
	if req.StopAfter {
		if err := r.client.StopPlaying(r.ctx); err != nil {
			return Result{}, fmt.Errorf("stop playback: %w", err)
		}
	}

	out.DurationSec = (line - first) * 60 / r.tempo
	out.Restored = true
	labels := make([]string, 0, len(variants))
	for _, v := range variants {
		labels = append(labels, v.Label)
	}
	out.Prompt = "Ask the listener which variant came closest (" + strings.Join(labels, ", ") + "). " +
		"Until they answer, commit nothing and record no choice. " +
		"If they cannot tell the variants apart, change how they are presented (solo the part, a bigger difference, fewer variants) before making new ones."
	return out, nil
}

func (r *run) commit(out Result, req Request, v VariantState) (Result, error) {
	target := StateFor(r.baseline, v)
	if len(CommandsBetween(r.baseline, target)) > 0 {
		started, undoGrid, err := r.onBarGrid()
		if err != nil {
			return Result{}, err
		}
		out.PlaybackStarted = started
		_, line, err := timing.NextSafeBarLine(r.ctx, r.client, r.sleep, r.tempo, r.beatsPerBar)
		if err == nil {
			err = r.switchTo(target, line)
		}
		if err != nil {
			r.putBack()
			undoGrid()
			return Result{}, r.failure("", "variant "+v.Label, err)
		}
		undoGrid()
	}
	if req.StopAfter {
		if err := r.client.StopPlaying(r.ctx); err != nil {
			return Result{}, fmt.Errorf("stop playback: %w", err)
		}
	}

	committed := &Commit{Label: v.Label}
	for _, variant := range req.Variants {
		if strings.TrimSpace(variant.Label) != v.Label {
			continue
		}
		committed.Clips, committed.Devices = variant.Clips, variant.Devices
		for _, m := range variant.Mix {
			level, err := mixer.QueryLevel(r.ctx, r.client, live.TrackVolumeTarget(m.TrackIndex))
			if err != nil {
				return Result{}, err
			}
			committed.Mix = append(committed.Mix, CommittedMix{TrackIndex: m.TrackIndex, VolumeDB: level.Display})
		}
	}
	out.Committed = committed
	out.Prompt = "Variant " + v.Label + " is the current state now: the next audition's X starts from here. " +
		"If the listener chose it, keep the choice with ableton_taste (action=record_audition_choice)."
	return out, nil
}

func indicatorNameFor(v VariantState) string {
	description := []rune(v.Description)
	if len(description) > maxIndicatorDesc {
		description = append(description[:maxIndicatorDesc-1], '…')
	}
	return indicatorPrefix + " " + v.Label + ": " + string(description)
}

// EnsureIndicator finds the Audition indicator track or appends one at the end
// of the set, where it shifts no existing track indices.
func EnsureIndicator(ctx context.Context, c *live.Client, sleep timing.Sleeper) (int, string, error) {
	index, name, _, err := c.EnsureNamedTrack(
		ctx,
		live.TrackKindAudio,
		IndicatorTrackName,
		func(candidate string) bool {
			return candidate == IndicatorTrackName || strings.HasPrefix(candidate, indicatorPrefix)
		},
		timing.LiveSleep(sleep),
	)
	if err != nil {
		return 0, "", fmt.Errorf("ensure the indicator track: %w", err)
	}
	return index, name, nil
}
