package audioanalyze

import (
	"context"
	"math"
)

const (
	minBPM      = 70.0
	maxBPM      = 180.0
	envelopeHop = 512 // 11.6 ms at analysisRate
	maxOnsets   = 512 // onsets listed; onset_count and rhythm_density count all
)

// Onset marks a detected transient in the sample. Beat is relative to the start
// of the analyzed audio at the estimated tempo (or the project tempo when BPM
// detection fails). Strength is normalized 0..1 against the loudest onset.
type Onset struct {
	Beat     float64 `json:"beat"`
	Sec      float64 `json:"sec"`
	Strength float64 `json:"strength"`
}

// estimateBPMFrom reads the tempo off the energy envelope of n samples.
func estimateBPMFrom(ctx context.Context, env []float64, n, sampleRate int) (float64, float64, error) {
	if n < sampleRate || sampleRate <= 0 || len(env) < 8 {
		return 0, 0, nil
	}
	// First-order difference emphasizes onsets.
	diff := make([]float64, len(env))
	for i := 1; i < len(env); i++ {
		d := env[i] - env[i-1]
		if d > 0 {
			diff[i] = d
		}
	}

	hopSec := float64(envelopeHop) / float64(sampleRate)
	minLag := int(math.Floor((60.0 / maxBPM) / hopSec))
	maxLag := int(math.Ceil((60.0 / minBPM) / hopSec))
	if minLag < 1 {
		minLag = 1
	}
	if maxLag >= len(diff) {
		maxLag = len(diff) - 1
	}
	if minLag >= maxLag {
		return 0, 0, nil
	}

	corrs := make([]float64, maxLag-minLag+1)
	err := parallelChunks(ctx, len(corrs), 4, noScratch, func(_ struct{}, _, from, to int) {
		for k := from; k < to; k++ {
			lag := minLag + k
			var corr, energy float64
			a, b := diff[:len(diff)-lag], diff[lag:]
			for i, v := range a {
				corr += v * b[i]
				energy += v * v
			}
			corrs[k] = -1
			if energy > 1e-12 {
				corrs[k] = corr / energy
			}
		}
	})
	if err != nil {
		return 0, 0, err
	}
	bestLag := minLag
	bestCorr := -1.0
	secondCorr := -1.0
	for k, corr := range corrs {
		if corr < 0 {
			continue
		}
		if corr > bestCorr {
			secondCorr = bestCorr
			bestCorr = corr
			bestLag = minLag + k
		} else if corr > secondCorr {
			secondCorr = corr
		}
	}
	if bestCorr <= 0 {
		return 0, 0, nil
	}
	bpm := 60.0 / (float64(bestLag) * hopSec)
	// Prefer common dance tempos when a double/half is equally plausible.
	bpm = normalizeBPM(bpm)
	confidence := bestCorr
	if secondCorr > 0 {
		confidence = math.Max(0, math.Min(1, (bestCorr-secondCorr)/math.Max(bestCorr, 1e-9)))
		confidence = math.Max(confidence, math.Min(1, bestCorr))
	}
	return round1(bpm), round2(confidence), nil
}

func normalizeBPM(bpm float64) float64 {
	for bpm < minBPM && bpm*2 <= maxBPM {
		bpm *= 2
	}
	for bpm > maxBPM && bpm/2 >= minBPM {
		bpm /= 2
	}
	return bpm
}

// detectOnsetsFrom finds transients via peaks in the energy envelope. Each onset
// carries its time in seconds and a strength normalized 0..1 against the loudest
// peak. Beat is filled in by the caller once tempo is known.
func detectOnsetsFrom(env []float64, sampleRate int) []Onset {
	if len(env) < 3 {
		return nil
	}
	var mean float64
	for _, v := range env {
		mean += v
	}
	mean /= float64(len(env))
	threshold := mean * 1.5
	hopSec := float64(envelopeHop) / float64(sampleRate)
	minGap := int(math.Round(0.08 / hopSec)) // ~80ms
	if minGap < 1 {
		minGap = 1
	}
	var onsets []Onset
	var maxStrength float64
	armed := true
	last := -minGap
	// The first frame has no predecessor; treat a loud opening as an onset so a
	// transient at time 0 is not missed.
	if env[0] > threshold {
		onsets = append(onsets, Onset{Sec: 0, Strength: env[0]})
		maxStrength = env[0]
		last = 0
		armed = false
	}
	for i := 1; i < len(env)-1; i++ {
		if armed && env[i] > threshold && env[i] >= env[i-1] && env[i] >= env[i+1] && i-last >= minGap {
			onsets = append(onsets, Onset{
				Sec:      round2(float64(i) * hopSec),
				Strength: env[i],
			})
			if env[i] > maxStrength {
				maxStrength = env[i]
			}
			last = i
			armed = false
		}
		if env[i] < threshold*0.8 {
			armed = true
		}
	}
	if maxStrength > 0 {
		for i := range onsets {
			onsets[i].Strength = round2(onsets[i].Strength / maxStrength)
		}
	}
	return onsets
}
