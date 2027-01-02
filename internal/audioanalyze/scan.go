package audioanalyze

import (
	"context"
	"math"
)

// scanChunk is a multiple of truePeakBlock and envelopeHop.
const scanChunk = 1 << 16

// scanResult is what one pass over every sample tells.
type scanResult struct {
	sig *signal

	// Per measured channel.
	channelPeak   float64
	channelEnergy float64
	blocks        [][]float64 // largest |sample| of every truePeakBlock

	// Of the downmix, when asked for.
	peak, energy float64
	mid, side    float64
	envelope     []float64
}

// scan reads every sample once and gathers the levels that need no more than
// that. withMix adds what only a full analysis reads, and withEnvelope the
// energy envelope as well.
func scan(ctx context.Context, sig *signal, withMix, withEnvelope bool) (*scanResult, error) {
	chans := sig.measured()
	res := &scanResult{sig: sig, blocks: make([][]float64, chans)}
	for c := range res.blocks {
		res.blocks[c] = make([]float64, chunkCount(sig.n, truePeakBlock))
	}
	if withEnvelope {
		res.envelope = make([]float64, sig.n/envelopeHop)
	}
	type part struct{ channelPeak, channelEnergy, peak, energy, mid, side float64 }
	parts := make([]part, chunkCount(sig.n, scanChunk))
	err := parallelChunks(ctx, sig.n, scanChunk, sig.reader, func(r *signalReader, k, from, to int) {
		var left, right, mono []float64
		if withMix {
			left, right, mono = r.all(from, to)
		} else {
			left, right = r.stereo(from, to)
		}
		p := &parts[k]
		for c, x := range [2][]float64{left, right} {
			if c == chans {
				break
			}
			blocks := res.blocks[c][from/truePeakBlock:]
			for i := 0; i*truePeakBlock < len(x); i++ {
				m := absMax(x[i*truePeakBlock : min(len(x), (i+1)*truePeakBlock)])
				blocks[i] = m
				p.channelPeak = max(p.channelPeak, m)
			}
			p.channelEnergy += sumSquares(x)
		}
		if !withMix {
			return
		}
		if chans == 1 {
			p.peak, p.energy = p.channelPeak, p.channelEnergy
		} else {
			p.peak, p.energy = absMax(mono), sumSquares(mono)
			p.mid, p.side = midSideEnergy(left, right)
		}
		if withEnvelope {
			fillEnvelope(res.envelope[from/envelopeHop:], mono)
		}
	})
	if err := sig.done(err); err != nil {
		return nil, err
	}
	for _, p := range parts {
		res.channelPeak = max(res.channelPeak, p.channelPeak)
		res.channelEnergy += p.channelEnergy
		res.peak = max(res.peak, p.peak)
		res.energy += p.energy
		res.mid += p.mid
		res.side += p.side
	}
	return res, nil
}

func (s *scanResult) rms() float64 {
	if s.sig.n == 0 {
		return 0
	}
	return math.Sqrt(s.energy / float64(s.sig.n))
}

func sumSquares(x []float64) float64 {
	var s0, s1, s2, s3 float64
	for len(x) >= 4 {
		v := (*[4]float64)(x)
		s0 += v[0] * v[0]
		s1 += v[1] * v[1]
		s2 += v[2] * v[2]
		s3 += v[3] * v[3]
		x = x[4:]
	}
	for _, v := range x {
		s0 += v * v
	}
	return (s0 + s1) + (s2 + s3)
}

func fillEnvelope(env, x []float64) {
	for i := 0; (i+1)*envelopeHop <= len(x); i++ {
		env[i] = math.Sqrt(sumSquares(x[i*envelopeHop:(i+1)*envelopeHop]) / envelopeHop)
	}
}

// newEnvelope computes the energy envelope on its own.
func newEnvelope(n int) ([]float64, *consumer) {
	env := make([]float64, n/envelopeHop)
	return env, &consumer{items: len(env), hop: envelopeHop, after: envelopeHop,
		run: func(ctx context.Context, view *signal, first, last int) error {
			return inRange(ctx, first, last, scanChunk/envelopeHop, view.reader, func(r *signalReader, from, to int) {
				fillEnvelope(env[from:to], r.downmix(from*envelopeHop, to*envelopeHop))
			})
		}}
}
