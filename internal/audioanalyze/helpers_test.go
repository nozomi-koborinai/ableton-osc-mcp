package audioanalyze

import (
	"bytes"
	"context"
	"io"
)

// Entry points that run one stage on its own, without a context, for tests.

// wavAudio is a wholly decoded source.
type wavAudio struct {
	mono, left, right    []float64
	sampleRate, channels int
}

func decodeRange(src *audioSource, from, to int) (wavAudio, error) {
	sig := src.signal(from, to)
	l, r, m := sig.reader().all(0, sig.n)
	return wavAudio{mono: m, left: l, right: r, sampleRate: src.sampleRate, channels: src.channels}, sig.err()
}

func monoSignal(x []float64) *signal { return memorySignal(x) }

func stereoSignal(left, right []float64, channels int) *signal {
	if channels < 2 || len(left) != len(right) {
		return memorySignal(left)
	}
	s := memorySignal(left, right)
	s.mono = make([]float64, len(left))
	for i := range left {
		s.mono[i] = (left[i] + right[i]) / 2
	}
	return s
}

func scanOf(sig *signal) *scanResult {
	sc, _ := scan(background, sig, true, true)
	return sc
}

func levels(x []float64) (peak, rms float64) {
	sc := scanOf(monoSignal(x))
	return sc.peak, sc.rms()
}

func stereoWidth(left, right []float64, channels int) float64 {
	return scanOf(stereoSignal(left, right, channels)).stereoWidth()
}

func rmsEnvelopePerBeat(x []float64, sampleRate int, bpm float64) []float64 {
	out, _, _ := rmsEnvelope(background, monoSignal(x), sampleRate, bpm)
	return out
}

func loadAIFF(r io.Reader) (wavAudio, error) {
	a, _, err := loadAudio(r)
	return a, err
}

func decodeTest(data []byte, channels int) wavAudio {
	src := &audioSource{r: bytes.NewReader(data), enc: encS16LE, channels: channels, sampleRate: 44100}
	if err := src.setData(0, int64(len(data))); err != nil {
		panic(err)
	}
	a, err := decodeRange(src, 0, src.frames)
	if err != nil {
		panic(err)
	}
	return a
}

func truePeakDBTP(channels [][]float64) float64 {
	v, _ := truePeakCtx(background, memorySignal(channels...))
	return v
}

func resampleRational(x []float64, from, to int) ([]float64, error) {
	out, err := resampleChannels(background, [][]float64{x}, from, to)
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

func integratedLUFS(channels [][]float64, sampleRate int) float64 {
	v, _ := integratedLUFSCtx(background, memorySignal(channels...), sampleRate)
	return v
}

func measureMix(left, right []float64, sampleRate, channels int) MixProfile {
	m, _ := measureMixCtx(background, stereoSignal(left, right, channels), sampleRate, nil)
	return m
}

func onsetEnvelopes(samples []float64, sampleRate int) onsetLanes {
	lanes, _ := onsetEnvelopesCtx(background, monoSignal(samples), sampleRate)
	return lanes
}

func buildBeatGrid(samples []float64, sampleRate int, opts beatGridOptions) (BeatGrid, bool) {
	if sampleRate <= 0 || opts.BPM <= 0 {
		return BeatGrid{}, false
	}
	// When both tempo and downbeat are pinned, no onset envelope search runs.
	if opts.ExactTempo && opts.DownbeatSet {
		return buildBeatGridFrom(onsetLanes{}, samples, sampleRate, opts)
	}
	return buildBeatGridFrom(onsetEnvelopes(samples, sampleRate), samples, sampleRate, opts)
}

func buildBeatGridFrom(lanes onsetLanes, samples []float64, sampleRate int, opts beatGridOptions) (BeatGrid, bool) {
	grid, ok, _ := beatGridCtx(background, lanes, len(samples), sampleRate, opts, func() [][12]float64 {
		return frameChromasTuned(samples, sampleRate, opts.TuningCents)
	})
	return grid, ok
}

func estimateHarmony(samples []float64, sampleRate int, grid BeatGrid, tuningCents float64, key KeyResult, keyOK bool) (Harmony, bool) {
	spec, _ := computeSpectrum(background, monoSignal(samples), sampleRate, spectrumNeeds{})
	low, _ := decimateLowBand(background, monoSignal(samples), sampleRate)
	h, ok, _ := harmonyCtx(background, spec, low, len(samples), sampleRate, grid, tuningCents, key, keyOK)
	return h, ok
}

func estimateKey(samples []float64, sampleRate int, tuningCents float64) (KeyResult, bool) {
	if sampleRate <= 0 || len(samples) < keyFrameSize {
		return KeyResult{}, false
	}
	return keyOf(sumChroma(frameChromasTuned(samples, sampleRate, tuningCents)))
}

func chromagram(samples []float64, sampleRate int, tuningCents float64) [12]float64 {
	return sumChroma(frameChromasTuned(samples, sampleRate, tuningCents))
}

func frameChromasTuned(samples []float64, sampleRate int, tuningCents float64) [][12]float64 {
	s, _ := computeSpectrum(background, monoSignal(samples), sampleRate, spectrumNeeds{})
	return s.chroma(s.frames, tuningCents, keyMinFreq, keyMaxFreq)
}

func estimateChords(samples []float64, sampleRate int, tuningCents float64) ([]ChordSegment, string, bool) {
	return chordsOf(frameChromasTuned(samples, sampleRate, tuningCents), sampleRate)
}

func estimateSections(samples []float64, sampleRate int) ([]Section, bool) {
	if sampleRate <= 0 {
		return nil, false
	}
	return sectionsOf(frameChromasTuned(samples, sampleRate, 0), sampleRate)
}

func estimateTuning(samples []float64, sampleRate int) Tuning {
	s, _ := computeSpectrum(background, monoSignal(samples), sampleRate, spectrumNeeds{})
	return s.tuning(s.frames)
}

func spectralCentroid(samples []float64, sampleRate int) float64 {
	s, _ := computeSpectrum(background, monoSignal(samples), sampleRate, spectrumNeeds{centroid: true})
	return s.meanCentroid()
}

func crestFactorDB(samples []float64) float64 {
	return crestOf(levels(samples))
}

func estimateBandBalance(samples []float64, sampleRate int) (BandBalance, bool) {
	s, _ := computeSpectrum(background, monoSignal(samples), sampleRate, spectrumNeeds{bands: true})
	return s.bandBalance()
}

func estimateBPM(samples []float64, sampleRate int) (float64, float64) {
	bpm, conf, _ := estimateBPMFrom(background, scanOf(monoSignal(samples)).envelope, len(samples), sampleRate)
	return bpm, conf
}

func loadAudio(r io.Reader) (wavAudio, string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return wavAudio{}, "", err
	}
	src, err := openBytesSource(b)
	if err != nil {
		return wavAudio{}, "", err
	}
	audio, err := decodeRange(src, 0, src.frames)
	return audio, src.format, err
}

func analyzeStream(r io.Reader, opts Options) (Result, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return Result{}, err
	}
	src, err := openBytesSource(b)
	if err != nil {
		return Result{}, err
	}
	return analyzeSource(background, src, opts)
}

func estimateDrumGrid(samples []float64, sampleRate int, grid BeatGrid) (DrumGrid, bool) {
	if grid.Bars < drumMinBars || sampleRate <= 0 {
		return DrumGrid{}, false
	}
	return estimateDrumGridFrom(onsetEnvelopes(samples, sampleRate), sampleRate, grid)
}

func openBytesSource(b []byte) (*audioSource, error) {
	return openSource(bytes.NewReader(b), int64(len(b)))
}

func computeSpectrum(ctx context.Context, sig *signal, sampleRate int, needs spectrumNeeds) (*spectrum, error) {
	s, c := newSpectrum(sig.n, sampleRate, needs)
	return s, sweep(ctx, sig, c)
}

func onsetEnvelopesCtx(ctx context.Context, sig *signal, sampleRate int) (onsetLanes, error) {
	cs, finish := newOnsetEnvelopes(sig.n, sampleRate)
	if err := sweep(ctx, sig, cs...); err != nil {
		return onsetLanes{}, err
	}
	return finish(), nil
}

func decimateLowBand(ctx context.Context, sig *signal, sampleRate int) (lowBand, error) {
	c, finish := newLowBand(sig.n, sampleRate)
	if err := sweep(ctx, sig, c); err != nil {
		return lowBand{}, err
	}
	return finish(ctx)
}

func prepareDeep(ctx context.Context, sig *signal, sampleRate int) (deepInput, error) {
	cs, finish := newDeepInput(sig.n, sampleRate)
	if err := sweep(ctx, sig, cs...); err != nil {
		return deepInput{}, err
	}
	return finish(ctx)
}
