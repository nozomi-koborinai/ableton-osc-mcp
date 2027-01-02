package audioanalyze

import (
	"bytes"
	"io"
)

// Entry points that run one stage on its own, without a context, for tests.

func loadAIFF(r io.Reader) (wavAudio, error) {
	a, _, err := loadAudio(r)
	return a, err
}

func decodeTest(data []byte, channels int) wavAudio {
	src := &audioSource{r: bytes.NewReader(data), enc: encS16LE, channels: channels, sampleRate: 44100}
	if err := src.setData(0, int64(len(data))); err != nil {
		panic(err)
	}
	a, err := src.decode(background, 0, src.frames, true)
	if err != nil {
		panic(err)
	}
	return a
}

func truePeakDBTP(channels [][]float64) float64 {
	v, _ := truePeakCtx(background, channels)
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
	v, _ := integratedLUFSCtx(background, channels, sampleRate)
	return v
}

func measureMix(left, right []float64, sampleRate, channels int) MixProfile {
	m, _ := measureMixCtx(background, left, right, sampleRate, channels)
	return m
}

func onsetEnvelopes(samples []float64, sampleRate int) onsetLanes {
	lanes, _ := onsetEnvelopesCtx(background, samples, sampleRate)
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
	spec, _ := computeSpectrum(background, samples, sampleRate, spectrumNeeds{})
	low, _ := decimateLowBand(background, samples, sampleRate)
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
	s, _ := computeSpectrum(background, samples, sampleRate, spectrumNeeds{})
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
	s, _ := computeSpectrum(background, samples, sampleRate, spectrumNeeds{})
	return s.tuning(s.frames)
}

func spectralCentroid(samples []float64, sampleRate int) float64 {
	s, _ := computeSpectrum(background, samples, sampleRate, spectrumNeeds{centroid: true})
	return s.meanCentroid()
}

func crestFactorDB(samples []float64) float64 {
	return crestOf(levels(samples))
}

func estimateBandBalance(samples []float64, sampleRate int) (BandBalance, bool) {
	s, _ := computeSpectrum(background, samples, sampleRate, spectrumNeeds{bands: true})
	return s.bandBalance(s.frames)
}

func estimateBPM(samples []float64, sampleRate int) (float64, float64) {
	return estimateBPMFrom(energyEnvelope(samples, envelopeHop), len(samples), sampleRate)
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
	audio, err := src.decode(background, 0, src.frames, true)
	return audio, src.format, err
}

func analyzeStream(r io.Reader, opts Options) (Result, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return Result{}, err
	}
	return analyzeBytes(background, b, opts)
}

func estimateDrumGrid(samples []float64, sampleRate int, grid BeatGrid) (DrumGrid, bool) {
	if grid.Bars < drumMinBars || sampleRate <= 0 {
		return DrumGrid{}, false
	}
	return estimateDrumGridFrom(onsetEnvelopes(samples, sampleRate), sampleRate, grid)
}
