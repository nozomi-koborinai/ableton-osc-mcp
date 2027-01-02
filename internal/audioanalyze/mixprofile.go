package audioanalyze

import (
	"cmp"
	"context"
	"math"
)

const (
	mixFrameSize = 8192 // at 44.1 and 48 kHz; a power of two, required by the FFT
	mixLoHz      = 20.0
	mixHiHz      = 16000.0
	maxRatioDB   = 120.0
)

// MixProfile is the yardstick for comparing one mix with another: how loud, how
// squashed, where the energy sits across the spectrum, and how wide it is.
type MixProfile struct {
	LUFSIntegrated float64     `json:"lufs_integrated" jsonschema:"Integrated loudness per ITU-R BS.1770-4 (-120 when silent or shorter than 400 ms)"`
	TruePeakDBTP   float64     `json:"true_peak_dbtp" jsonschema:"Inter-sample peak from 4x oversampling"`
	SamplePeakDBFS float64     `json:"sample_peak_dbfs"`
	CrestDB        float64     `json:"crest_db" jsonschema:"Sample peak minus RMS; below about 8 dB a full mix is being squashed"`
	Bands          []BandLevel `json:"bands" jsonschema:"Nine bands from 20 Hz to 16 kHz, each in dB relative to their total"`
	Width          []BandWidth `json:"width" jsonschema:"Stereo width in three bands"`
	AnalyzedSec    float64     `json:"analyzed_sec"`
}

// BandLevel is one band's share of the 20 Hz–16 kHz energy, in dB.
type BandLevel struct {
	Label string  `json:"label"`
	LoHz  float64 `json:"lo_hz"`
	HiHz  float64 `json:"hi_hz"`
	DB    float64 `json:"db"`
}

// BandWidth describes stereo width inside one band.
type BandWidth struct {
	Label          string  `json:"label"`
	LoHz           float64 `json:"lo_hz"`
	HiHz           float64 `json:"hi_hz"`
	LRCorrelation  float64 `json:"lr_correlation" jsonschema:"1 is mono, 0 is uncorrelated (wide), -1 is out of phase"`
	SideMinusMidDB float64 `json:"side_minus_mid_db" jsonschema:"Side energy relative to mid; larger is wider"`
}

type bandEdge struct {
	label  string
	lo, hi float64
}

var mixBandEdges = []bandEdge{
	{"<60", 20, 60}, {"60-120", 60, 120}, {"120-250", 120, 250}, {"250-500", 250, 500}, {"500-1k", 500, 1000},
	{"1-2k", 1000, 2000}, {"2-4k", 2000, 4000}, {"4-8k", 4000, 8000}, {"8-16k", 8000, 16000},
}

var widthBandEdges = []bandEdge{{"250-1k", 250, 1000}, {"1-4k", 1000, 4000}, {"4-16k", 4000, 16000}}

// mixSpectra holds power summed over all analysis frames, per band.
type mixSpectra struct {
	total float64      // |(L+R)/2|^2 over mixLoHz..mixHiHz
	bands []float64    // |(L+R)/2|^2 per mix band
	width [][3]float64 // |L|^2, |R|^2, Re(L*conj(R)) per width band
}

func newMixSpectra() *mixSpectra {
	return &mixSpectra{bands: make([]float64, len(mixBandEdges)), width: make([][3]float64, len(widthBandEdges))}
}

// mixFrameFor scales the frame with the sample rate, so that bins stay about
// 5-6 Hz apart and the lowest bands keep their resolution.
func mixFrameFor(sampleRate int) int {
	n := mixFrameSize
	for n < 1<<16 && float64(sampleRate)*mixFrameSize/float64(n) > 64000 {
		n *= 2
	}
	for n > 1024 && float64(sampleRate)*mixFrameSize/float64(n) < 30000 {
		n /= 2
	}
	return n
}

// binRange is the bins whose centre frequency falls in [lo, hi).
func binRange(size int, binHz, lo, hi float64) (int, int) {
	from, to := 0, 0
	for k := range size / 2 {
		f := float64(k) * binHz
		if f < lo {
			from, to = k+1, k+1
		} else if f < hi {
			to = k + 1
		}
	}
	return from, to
}

// accumulateMixSpectra transforms left and right together, left in the real
// and right in the imaginary part of one complex FFT.
func accumulateMixSpectra(ctx context.Context, sig *signal, sampleRate int) (*mixSpectra, error) {
	out := newMixSpectra()
	n := sig.n
	if n == 0 {
		return out, nil
	}
	size := mixFrameFor(sampleRate)
	hop := size / 2
	binHz := float64(sampleRate) / float64(size)
	type span struct{ from, to int }
	rng := func(lo, hi float64) span { a, b := binRange(size, binHz, lo, hi); return span{a, b} }
	all := rng(mixLoHz, mixHiHz)
	bands := make([]span, len(mixBandEdges))
	for i, e := range mixBandEdges {
		bands[i] = rng(e.lo, e.hi)
	}
	widths := make([]span, len(widthBandEdges))
	for i, e := range widthBandEdges {
		widths[i] = rng(e.lo, e.hi)
	}

	// Frames that fit entirely, or one zero-padded frame for a short clip.
	frames := 1
	if n > size {
		frames = 1 + (n-size)/hop
	} else if n < size {
		left, right := sig.reader().stereo(0, n)
		l, r := make([]float64, size), make([]float64, size)
		copy(l, left)
		copy(r, right)
		padded := memorySignal(l, r)
		padded.fail = sig.fail
		sig = padded
	}

	chunk := max(2, 16*mixFrameSize/size)
	parts := make([]*mixSpectra, chunkCount(frames, chunk))
	window := tablesFor(size).window
	plan := planFFT(size)
	rev := plan.rev
	type scratch struct {
		re, im, mono []float64
		rd           *signalReader
	}
	err := parallelChunks(ctx, frames, chunk, func() scratch {
		re, im := fftBuffers(size)
		return scratch{re, im, make([]float64, size/2), sig.reader()}
	}, func(sc scratch, c, from, to int) {
		re, im, mono := sc.re, sc.im, sc.mono
		clear(mono)
		acc := newMixSpectra()
		base := from * hop
		left, right := sc.rd.stereo(base, (to-1)*hop+size)
		for f := from; f < to; f++ {
			at := f*hop - base
			l := left[at : at+size]
			r := right[at : at+size]
			for i, w := range window {
				re[i] = l[i] * w
				im[i] = r[i] * w
			}
			plan.transform(re, im)
			// With Z = L + iR: L = (Z[k]+conj Z[-k])/2, R = (Z[k]-conj Z[-k])/2i.
			for k := all.from; k < all.to; k++ {
				i, j := rev[k], rev[(size-k)&(size-1)]
				ar, ai, br, bi := re[i], im[i], re[j], im[j]
				mr := (ar + br + ai + bi) * 0.25
				mi := (ai - bi + br - ar) * 0.25
				mono[k] += mr*mr + mi*mi
			}
			for w, sp := range widths {
				var ll, rr, cross float64
				for k := sp.from; k < sp.to; k++ {
					i, j := rev[k], rev[(size-k)&(size-1)]
					ar, ai, br, bi := re[i], im[i], re[j], im[j]
					lr, li := (ar+br)*0.5, (ai-bi)*0.5
					rre, rim := (ai+bi)*0.5, (br-ar)*0.5
					ll += lr*lr + li*li
					rr += rre*rre + rim*rim
					cross += lr*rre + li*rim
				}
				acc.width[w][0] += ll
				acc.width[w][1] += rr
				acc.width[w][2] += cross
			}
		}
		sum := func(sp span) float64 {
			t := 0.0
			for _, v := range mono[sp.from:sp.to] {
				t += v
			}
			return t
		}
		acc.total = sum(all)
		for i, sp := range bands {
			acc.bands[i] = sum(sp)
		}
		parts[c] = acc
	})
	if err := sig.done(err); err != nil {
		return nil, err
	}
	for _, p := range parts {
		out.total += p.total
		for i := range p.bands {
			out.bands[i] += p.bands[i]
		}
		for i := range p.width {
			for j := range 3 {
				out.width[i][j] += p.width[i][j]
			}
		}
	}
	return out, nil
}

func ratioDB(num, den float64) float64 {
	if num <= 0 {
		return -maxRatioDB
	}
	if den <= 0 {
		return maxRatioDB
	}
	return math.Max(-maxRatioDB, math.Min(maxRatioDB, 10*math.Log10(num/den)))
}

func amplitudeDB(a float64) float64 {
	if a <= 0 {
		return silenceFloorDB
	}
	return math.Max(20*math.Log10(a), silenceFloorDB)
}

// measureMixCtx builds the MixProfile of a clip. A mono source is measured as
// one channel, as BS.1770 asks. scanned, when given, waits for a scan that
// another stage is making.
func measureMixCtx(ctx context.Context, sig *signal, sampleRate int, scanned func() (*scanResult, error)) (MixProfile, error) {
	if scanned == nil {
		scanned = func() (*scanResult, error) { return scan(ctx, sig, false, false) }
	}
	var (
		sp               *mixSpectra
		lufs, truePeak   float64
		sc               *scanResult
		err1, err2, err3 error
	)
	concurrently(
		func() { sp, err1 = accumulateMixSpectra(ctx, sig, sampleRate) },
		func() { lufs, err2 = integratedLUFSCtx(ctx, sig, sampleRate) },
		func() {
			if sc, err3 = scanned(); err3 == nil {
				truePeak, err3 = sc.truePeak(ctx)
			}
		},
	)
	if err := cmp.Or(err1, err2, err3); err != nil {
		return MixProfile{}, err
	}
	count := sig.measured() * sig.n
	crest := 0.0
	if count > 0 && sc.channelEnergy > 0 {
		crest = amplitudeDB(sc.channelPeak) - amplitudeDB(math.Sqrt(sc.channelEnergy/float64(count)))
	}

	bands := make([]BandLevel, 0, len(mixBandEdges))
	for i, e := range mixBandEdges {
		bands = append(bands, BandLevel{Label: e.label, LoHz: e.lo, HiHz: e.hi, DB: round2(ratioDB(sp.bands[i], sp.total))})
	}

	width := make([]BandWidth, 0, len(widthBandEdges))
	for i, e := range widthBandEdges {
		ll, rr, cross := sp.width[i][0], sp.width[i][1], sp.width[i][2]
		corr := 1.0 // nothing in the band: report "not wide" rather than NaN
		if ll > 0 && rr > 0 {
			corr = math.Max(-1, math.Min(1, cross/math.Sqrt(ll*rr)))
		}
		side, mid := (ll+rr-2*cross)/4, (ll+rr+2*cross)/4
		// Rounding noise can leave a vanishing residue where the true value is zero.
		if side < 1e-12*(ll+rr) {
			side = 0
		}
		if mid < 1e-12*(ll+rr) {
			mid = 0
		}
		width = append(width, BandWidth{
			Label: e.label, LoHz: e.lo, HiHz: e.hi,
			LRCorrelation:  round2(corr),
			SideMinusMidDB: round2(ratioDB(side, mid)),
		})
	}

	seconds := 0.0
	if sampleRate > 0 {
		seconds = float64(sig.n) / float64(sampleRate)
	}
	return MixProfile{
		LUFSIntegrated: round2(lufs),
		TruePeakDBTP:   round2(truePeak),
		SamplePeakDBFS: round2(amplitudeDB(sc.channelPeak)),
		CrestDB:        round2(crest),
		Bands:          bands,
		Width:          width,
		AnalyzedSec:    round2(seconds),
	}, nil
}
