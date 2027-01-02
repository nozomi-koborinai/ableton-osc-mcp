package audioanalyze

import (
	"context"
	"math"
)

const (
	fluxFrameSize = 1024 // 23 ms at analysisRate
	fluxHopSize   = 256  // 5.8 ms
	// An estimated tempo is refined within this share of itself: over three
	// minutes, a third of a percent is half a second of drift.
	beatTempoSearch       = 0.015
	beatTempoStep         = 0.02 // BPM
	beatGridMinBars       = 2
	lowOnsetSpanSec       = 0.05
	beatMinTempo          = 60.0
	beatMaxTempo          = 200.0
	beatFitMargin         = 0.03 // a related tempo has to fit this much better than the estimate to replace it
	sixteenthFitWindowSec = 0.015
	beatsPerBar           = 4 // 4/4 is assumed throughout
)

// Bands of the onset envelopes. Low is kick and 808 attacks, mid the crack of
// snares and claps, high is hats.
var (
	fluxBandLow  = [2]float64{30, 150}
	fluxBandMid  = [2]float64{1500, 5000}
	fluxBandHigh = [2]float64{7000, 20000}
)

// BeatGrid places beats and bar lines on the audio.
type BeatGrid struct {
	BPM                float64 `json:"bpm"`
	BeatOffsetSec      float64 `json:"beat_offset_sec" jsonschema:"Time of the first beat"`
	DownbeatSec        float64 `json:"downbeat_sec" jsonschema:"Time of the first bar line"`
	DownbeatConfidence float64 `json:"downbeat_confidence" jsonschema:"0-1. When low, chords and drum patterns may be rotated by one to three beats; pass downbeat_sec to pin it"`
	Bars               int     `json:"bars" jsonschema:"Whole bars on the grid"`
}

type beatGridOptions struct {
	BPM         float64
	ExactTempo  bool // the tempo is known (a project tempo), not estimated
	DownbeatSec float64
	DownbeatSet bool
	TuningCents float64
}

func (g BeatGrid) beatSec() float64 { return 60 / g.BPM }

// bandFluxes returns one onset envelope per band: the frame-to-frame growth of
// the spectrum inside the band, at fluxHopSize spacing.
func bandFluxes(n, sampleRate int, bands ...[2]float64) ([][]float64, *consumer) {
	frames := frameCount(n, fluxFrameSize, fluxHopSize)
	out := make([][]float64, len(bands))
	for i := range out {
		out[i] = make([]float64, frames)
	}
	if frames < 2 {
		return out, nil
	}
	binHz := float64(sampleRate) / fluxFrameSize
	bins := fluxFrameSize/2 + 1
	los, his := make([]int, len(bands)), make([]int, len(bands))
	lo, hi := bins, 0
	for b, band := range bands {
		los[b] = max(1, int(math.Floor(band[0]/binHz)))
		his[b] = min(bins-1, int(math.Ceil(band[1]/binHz)))
		lo, hi = min(lo, los[b]), max(hi, his[b])
	}
	if lo > hi {
		return out, nil
	}
	type scratch struct {
		fft      *realFFT
		previous []float64
		rd       *signalReader
	}
	return out, &consumer{items: frames, hop: fluxHopSize, before: fluxHopSize, after: fluxFrameSize,
		run: func(ctx context.Context, view *signal, first, last int) error {
			return inRange(ctx, first, last, 256, func() scratch {
				return scratch{newRealFFT(fluxFrameSize), make([]float64, bins), view.reader()}
			}, func(sc scratch, from, to int) {
				from = max(from, 1)
				base := (from - 1) * fluxHopSize
				samples := sc.rd.downmix(base, (to-1)*fluxHopSize+fluxFrameSize)
				copy(sc.previous[lo:hi+1], sc.fft.magnitudes(samples, lo, hi)[lo:])
				for f := from; f < to; f++ {
					current := sc.fft.magnitudes(samples[f*fluxHopSize-base:], lo, hi)
					for b := range bands {
						sum := 0.0
						for bin := los[b]; bin <= his[b]; bin++ {
							if rise := current[bin] - sc.previous[bin]; rise > 0 {
								sum += rise
							}
						}
						out[b][f] = sum
					}
					copy(sc.previous[lo:hi+1], current[lo:])
				}
			})
		}}
}

// lowOnset builds the onset envelope of the low end, on the same frames as
// bandFluxes. A spectrum cannot do this: a frame short enough to time a kick is
// shorter than a cycle of an 808, and its low bins swell and shrink with every
// swing of the wave. So the band is cut out in the time domain and rectified,
// and each moment is asked how much louder the 50 ms after it are than the
// 50 ms before it. lowOnset returns the consumer that fills in the envelope and the function
// that finishes it.
func lowOnset(n, sampleRate int) (*consumer, func() []float64) {
	frames := frameCount(n, fluxFrameSize, fluxHopSize)
	out := make([]float64, frames)
	if frames == 0 {
		return nil, func() []float64 { return out }
	}
	// The three filters and the running sum of the rectified band share one
	// pass. The sum is kept only at the three instants each frame reads.
	span := int(lowOnsetSpanSec * float64(sampleRate))
	hp := highPassBiquad(fluxBandLow[0], sampleRate)
	lp := lowPassBiquad(fluxBandLow[1], sampleRate)
	var s1, s2, s3 biquadState
	at, sum := 0, 0.0
	sums := [3][]float64{make([]float64, frames), make([]float64, frames), make([]float64, frames)}
	var next [3]int
	instant := func(k int) int {
		return min(n, max(0, next[k]*fluxHopSize+fluxFrameSize/2+(k-1)*span))
	}
	follow := func(ctx context.Context, view *signal, to int) {
		rd := view.reader()
		var buf []float64
		base := 0
		sumTo := func(i int) {
			for at < i {
				if at >= base+len(buf) {
					base = at
					buf = rd.downmix(at, min(to, at+readPiece))
				}
				end := min(i, base+len(buf))
				for _, v := range buf[at-base : end-base] {
					sum += math.Abs(s3.step(&lp, s2.step(&lp, s1.step(&hp, v))))
				}
				at = end
			}
		}
		for done := 0; next[2] < frames; done++ {
			if done%4096 == 0 && ctx.Err() != nil {
				return
			}
			k := 2
			for j := 1; j >= 0; j-- {
				if next[j] < frames && instant(j) <= instant(k) {
					k = j
				}
			}
			i := instant(k)
			if i > to {
				sumTo(to)
				return
			}
			sumTo(i)
			sums[k][next[k]] = sum
			next[k]++
		}
	}
	finish := func() []float64 {
		for f := range out {
			c := f*fluxHopSize + fluxFrameSize/2
			if c-span < 0 || c+span > n {
				continue
			}
			if rise := (sums[2][f] - 2*sums[1][f] + sums[0][f]) / float64(span); rise > 0 {
				out[f] = rise
			}
		}
		return out
	}
	return &consumer{follow: follow}, finish
}

type biquadState struct{ x1, x2, y1, y2 float64 }

func (s *biquadState) step(q *biquad, v float64) float64 {
	o := (q.b0*v + (q.b1*s.x1 + q.b2*s.x2 - q.a2*s.y2)) - q.a1*s.y1
	s.x2, s.x1 = s.x1, v
	s.y2, s.y1 = s.y1, o
	return o
}

// Second-order Butterworth sections (RBJ cookbook, Q = 1/sqrt 2).
func lowPassBiquad(cutoffHz float64, sampleRate int) biquad {
	w := 2 * math.Pi * cutoffHz / float64(sampleRate)
	alpha, cos := math.Sin(w)/math.Sqrt2, math.Cos(w)
	a0 := 1 + alpha
	return biquad{b0: (1 - cos) / 2 / a0, b1: (1 - cos) / a0, b2: (1 - cos) / 2 / a0, a1: -2 * cos / a0, a2: (1 - alpha) / a0}
}

func highPassBiquad(cutoffHz float64, sampleRate int) biquad {
	w := 2 * math.Pi * cutoffHz / float64(sampleRate)
	alpha, cos := math.Sin(w)/math.Sqrt2, math.Cos(w)
	a0 := 1 + alpha
	return biquad{b0: (1 + cos) / 2 / a0, b1: -(1 + cos) / a0, b2: (1 + cos) / 2 / a0, a1: -2 * cos / a0, a2: (1 - alpha) / a0}
}

// onsetLanes are the three envelopes everything rhythmic is read from, each
// scaled to its own strongest onset. They are worked out once per analysis.
type onsetLanes struct {
	low, mid, high []float64
}

func newOnsetEnvelopes(n, sampleRate int) ([]*consumer, func() onsetLanes) {
	fluxes, c1 := bandFluxes(n, sampleRate, fluxBandMid, fluxBandHigh)
	c2, low := lowOnset(n, sampleRate)
	return []*consumer{c1, c2}, func() onsetLanes {
		lanes := onsetLanes{low: low(), mid: fluxes[0], high: fluxes[1]}
		for _, envelope := range [][]float64{lanes.low, lanes.mid, lanes.high} {
			strongest := 0.0
			for _, v := range envelope {
				strongest = math.Max(strongest, v)
			}
			for i := range envelope {
				if strongest > 0 {
					envelope[i] /= strongest
				}
			}
		}
		return lanes
	}
}

// envelopeAt reads an envelope at a time in seconds, taking the largest of the
// frames next to it: an onset rarely falls on a frame. A frame speaks for its
// centre: that is where an onset makes the spectrum grow fastest.
func envelopeAt(envelope []float64, sec float64, sampleRate int) float64 {
	centre := int(math.Round((sec*float64(sampleRate) - fluxFrameSize/2) / fluxHopSize))
	best := 0.0
	for i := centre - 1; i <= centre+1; i++ {
		if i >= 0 && i < len(envelope) {
			best = math.Max(best, envelope[i])
		}
	}
	return best
}

// beatGridCtx finds where the beats fall in n samples and which of them starts
// a bar. chroma supplies the tuned chroma frames when the downbeat has to be
// found.
func beatGridCtx(ctx context.Context, lanes onsetLanes, n, sampleRate int, opts beatGridOptions, chroma func() [][12]float64) (BeatGrid, bool, error) {
	if sampleRate <= 0 || opts.BPM <= 0 {
		return BeatGrid{}, false, nil
	}
	durationSec := float64(n) / float64(sampleRate)
	if durationSec < float64(beatGridMinBars*beatsPerBar)*60/opts.BPM {
		return BeatGrid{}, false, nil
	}
	low := lanes.low
	// Kicks and snares sit on the beats; hats fill the gaps evenly and would pull
	// the grid on to the off-beats as easily as on to the beats.
	pulse := make([]float64, len(low))
	for i := range pulse {
		pulse[i] = low[i] + lanes.mid[i]
	}

	grid := BeatGrid{BPM: opts.BPM}
	var anchor *float64 // a bar line that is known holds the beats in place
	if opts.DownbeatSet {
		anchor = &opts.DownbeatSec
	}
	if !opts.ExactTempo || anchor == nil {
		// An estimated tempo is often a simple ratio away from the real one (two
		// thirds, on a swung drill beat). Each related tempo gets its best grid, and
		// the one whose sixteenths the onsets actually sit on wins; the estimate
		// itself stays unless another is clearly better. Knowing where a bar starts
		// says nothing about the tempo, so this runs with a pinned downbeat too.
		everything := make([]float64, len(pulse))
		for i := range everything {
			everything[i] = pulse[i] + lanes.high[i]
		}
		comb := newComb(pulse, sampleRate, durationSec)
		var centres []float64
		for _, ratio := range []float64{1, 1.5, 2.0 / 3, 0.75, 4.0 / 3, 2, 0.5} {
			centre := opts.BPM * ratio
			// A tempo that is known is taken as it is, whatever it is. The range only
			// keeps the search for a related tempo among tempos music is counted in,
			// and the estimate itself is always a candidate.
			if opts.ExactTempo && ratio != 1 {
				continue
			}
			if ratio != 1 && (centre < beatMinTempo || centre > beatMaxTempo) {
				continue
			}
			centres = append(centres, centre)
		}
		found, err := comb.search(ctx, centres, opts.ExactTempo, anchor)
		if err != nil {
			return BeatGrid{}, false, err
		}
		bestFit := -1.0
		for _, c := range found {
			if fit := sixteenthFit(everything, sampleRate, c.bpm, c.phase); fit > bestFit+beatFitMargin || bestFit < 0 {
				bestFit, grid.BPM, grid.BeatOffsetSec = fit, c.bpm, c.phase
			}
		}
		grid.BPM = round2(grid.BPM)
	}
	if anchor != nil {
		grid.DownbeatSec, grid.DownbeatConfidence = *anchor, 1
		grid.BeatOffsetSec = math.Mod(*anchor, grid.beatSec())
	} else {
		grid.DownbeatSec, grid.DownbeatConfidence = findDownbeat(durationSec, chroma, sampleRate, grid, low)
	}
	grid.Bars = int(math.Floor((durationSec - grid.DownbeatSec) / (beatsPerBar * grid.beatSec())))
	if grid.Bars < beatGridMinBars {
		return BeatGrid{}, false, nil
	}
	grid.BeatOffsetSec, grid.DownbeatSec = round3(grid.BeatOffsetSec), round3(grid.DownbeatSec)
	return grid, true, nil
}

// comb scores candidate beat grids against an onset envelope. The envelope is
// widened beforehand to the largest of three neighbouring frames, which is
// what envelopeAt reads.
type comb struct {
	wide        []float64 // wide[i+combPad] is envelopeAt's value for frame i
	sampleRate  float64
	durationSec float64
}

const combPad = 4

type combFit struct{ bpm, phase, score float64 }

func newComb(pulse []float64, sampleRate int, durationSec float64) *comb {
	frames := max(len(pulse), int(durationSec*float64(sampleRate)/fluxHopSize)+2)
	wide := make([]float64, frames+2*combPad)
	for i := -1; i <= len(pulse); i++ {
		best := 0.0
		for j := max(0, i-1); j <= min(len(pulse)-1, i+1); j++ {
			best = math.Max(best, pulse[j])
		}
		wide[i+combPad] = best
	}
	return &comb{wide: wide, sampleRate: float64(sampleRate), durationSec: durationSec}
}

// search finds tempo and phase together around every centre: every beat of a
// candidate grid, summed. An estimated tempo is searched a little either side
// of itself; a known bar line leaves only the tempo to find.
func (c *comb) search(ctx context.Context, centres []float64, exact bool, anchor *float64) ([]combFit, error) {
	type candidate struct {
		owner int
		bpm   float64
	}
	var cands []candidate
	for o, centre := range centres {
		lowest, highest := centre, centre
		if !exact {
			lowest, highest = centre*(1-beatTempoSearch), centre*(1+beatTempoSearch)
		}
		for bpm := lowest; bpm <= highest+1e-9; bpm += beatTempoStep {
			cands = append(cands, candidate{o, bpm})
		}
	}
	fits := make([]combFit, len(cands))
	err := parallelChunks(ctx, len(cands), 16, noScratch, func(_ struct{}, _, from, to int) {
		for i := from; i < to; i++ {
			fits[i] = c.best(cands[i].bpm, anchor)
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]combFit, len(centres))
	for o, centre := range centres {
		out[o] = combFit{bpm: centre, score: -1}
	}
	for i, f := range fits {
		if o := cands[i].owner; f.score > out[o].score {
			out[o] = f
		}
	}
	return out, nil
}

func (c *comb) best(bpm float64, anchor *float64) combFit {
	hopSec := float64(fluxHopSize) / c.sampleRate
	beatSec := 60 / bpm
	first, last := 0.0, beatSec
	if anchor != nil { // one phase only: the one that puts a beat on the known bar line
		first = math.Mod(*anchor, beatSec)
		last = first + hopSec/2
	}
	fit := combFit{bpm: bpm, score: -1}
	beats := c.durationSec / beatSec
	wide := c.wide
	for phase := first; phase < last; phase += hopSec {
		score := 0.0
		for at := phase; at < c.durationSec; at += beatSec {
			score += wide[int(math.Round((at*c.sampleRate-fluxFrameSize/2)/fluxHopSize))+combPad]
		}
		if score /= beats; score > fit.score {
			fit.score, fit.phase = score, phase
		}
	}
	return fit
}

// sixteenthFit says how much of the onset energy falls on the grid's sixteenths,
// beyond what would fall there by chance. The window around a grid point is a
// fixed 15 ms, the width of an onset in the envelope: a window that grew with
// the step would flatter slow tempos, whose wider windows swallow whole onsets.
func sixteenthFit(onsets []float64, sampleRate int, bpm, phaseSec float64) float64 {
	stepSec := 60 / bpm / 4
	var near, total float64
	for i, v := range onsets {
		if v <= 0 {
			continue
		}
		at := (float64(i*fluxHopSize)+fluxFrameSize/2)/float64(sampleRate) - phaseSec
		total += v
		if math.Abs(at-math.Round(at/stepSec)*stepSec) <= sixteenthFitWindowSec {
			near += v
		}
	}
	chance := 2 * sixteenthFitWindowSec / stepSec
	if total <= 0 || chance >= 1 {
		return 0
	}
	return (near/total - chance) / (1 - chance)
}

// findDownbeat picks which beat starts the bar. Two things tend to happen on a
// downbeat, whatever the style: the low end hits hardest, and the harmony
// changes. Each of the four rotations is scored on both.
func findDownbeat(durationSec float64, chromaFrames func() [][12]float64, sampleRate int, grid BeatGrid, low []float64) (float64, float64) {
	beatSec := grid.beatSec()
	beats := int((durationSec - grid.BeatOffsetSec) / beatSec)
	if beats < beatsPerBar*beatGridMinBars {
		return grid.BeatOffsetSec, 0
	}

	// Chroma per beat, from the frames that fall inside it.
	frames := chromaFrames()
	chroma := make([][12]float64, beats)
	for f, frame := range frames {
		centre := (float64(f)*float64(keyHopSize) + keyFrameSize/2) / float64(sampleRate)
		if b := int(math.Floor((centre - grid.BeatOffsetSec) / beatSec)); b >= 0 && b < beats {
			for pc, v := range frame {
				chroma[b][pc] += v
			}
		}
	}

	var hits, changes [beatsPerBar]float64
	for b := 0; b < beats; b++ {
		hits[b%beatsPerBar] += envelopeAt(low, grid.BeatOffsetSec+float64(b)*beatSec, sampleRate)
		if b > 0 {
			changes[b%beatsPerBar] += 1 - cosine12(chroma[b], chroma[b-1])
		}
	}
	share := func(values [beatsPerBar]float64) [beatsPerBar]float64 {
		total := 0.0
		for _, v := range values {
			total += v
		}
		if total <= 0 {
			return [beatsPerBar]float64{}
		}
		for i := range values {
			values[i] /= total
		}
		return values
	}
	hits, changes = share(hits), share(changes)

	best, second, rotation := -1.0, -1.0, 0
	for r := 0; r < beatsPerBar; r++ {
		score := hits[r] + changes[r]
		if score > best {
			best, second, rotation = score, best, r
		} else if score > second {
			second = score
		}
	}
	confidence := 0.0
	if best > 0 {
		confidence = round2(math.Min(1, (best-second)/best))
	}
	return grid.BeatOffsetSec + float64(rotation)*beatSec, confidence
}

func cosine12(a, b [12]float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na <= 0 || nb <= 0 {
		return 1 // nothing to compare: no change
	}
	return dot / math.Sqrt(na*nb)
}
