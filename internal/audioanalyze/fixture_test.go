package audioanalyze

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// songFixture describes a synthetic stereo song: drums, a moving bass line,
// chords and a stereo pad, with a quieter and a louder part. It is cheap to
// render, so benchmarks can afford minutes of it.
type songFixture struct {
	sampleRate int
	seconds    float64
	bpm        float64
	cents      float64
	transpose  int
	seed       uint64
}

func defaultSong(seconds float64) songFixture {
	return songFixture{sampleRate: 44100, seconds: seconds, bpm: 120, seed: 1}
}

type fixtureRand uint64

func (r *fixtureRand) next() float64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return float64(uint64(*r)>>11)/float64(1<<52) - 1
}

// addTone adds a decaying tone of three harmonics using a rotating phasor.
func addTone(out []float64, start, length int, freq float64, rate int, amp, decay float64) {
	w := 2 * math.Pi * freq / float64(rate)
	c, s := math.Cos(w), math.Sin(w)
	re, im := 1.0, 0.0
	fall := math.Exp(-1 / (decay * float64(rate)))
	attack := rate / 200
	for i := 0; i < length && start+i < len(out); i++ {
		env := amp
		if i < attack {
			env *= float64(i) / float64(attack)
		}
		if left := length - i; left < attack {
			env *= float64(left) / float64(attack)
		}
		h2 := 2 * re * im
		h3 := im * (3 - 4*im*im)
		out[start+i] += env * (im + 0.4*h2 + 0.2*h3)
		re, im = re*c-im*s, re*s+im*c
		amp *= fall
	}
}

func (f songFixture) render() (left, right []float64) {
	rate := f.sampleRate
	n := int(f.seconds * float64(rate))
	step := 60 / f.bpm / 4
	loop := int(math.Round(64 * step * float64(rate))) // four bars
	rnd := fixtureRand(f.seed)
	hz := func(note int) float64 { return 440 * math.Pow(2, (float64(note+f.transpose)-69)/12+f.cents/1200) }
	at := func(s int) int { return int(float64(s) * step * float64(rate)) }

	drums, bass, padL, padR := make([]float64, loop), make([]float64, loop), make([]float64, loop), make([]float64, loop)
	chords := [][4]int{{36, 60, 64, 67}, {33, 57, 60, 64}, {29, 53, 57, 60}, {31, 55, 59, 62}}
	for bar, ch := range chords {
		b := bar * 16
		for _, s := range []int{0, 6, 10} {
			start := at(b + s)
			phase, amp := 0.0, 0.5
			for i := 0; i < rate/4 && start+i < loop; i++ {
				t := float64(i) / float64(rate)
				phase += 2 * math.Pi * (50 + 120*math.Exp(-t*40)) / float64(rate)
				drums[start+i] += amp * math.Sin(phase)
				amp *= math.Exp(-1 / (0.06 * float64(rate)))
			}
		}
		noise := func(s int, amp, decay float64, bright bool) {
			start := at(b + s)
			prev, lp := 0.0, 0.0
			fall := math.Exp(-1 / (decay * float64(rate)))
			for i := 0; i < int(6*decay*float64(rate)) && start+i < loop; i++ {
				v := rnd.next()
				lp += 0.5 * (v - lp)
				o := lp - 0.8*prev
				if bright {
					o = v - prev
				}
				prev = v
				drums[start+i] += amp * o
				amp *= fall
			}
		}
		noise(4, 0.5, 0.04, false)
		noise(12, 0.5, 0.04, false)
		for s := 0; s < 16; s += 2 {
			noise(s, 0.15, 0.012, true)
		}
		addTone(bass, at(b), at(b+10)-at(b), hz(ch[0]), rate, 0.3, 1.5)
		addTone(bass, at(b+10), at(b+16)-at(b+10), hz(ch[0]+7), rate, 0.25, 1)
		for k, note := range ch[1:] {
			length := at(b+16) - at(b)
			addTone(padL, at(b), length, hz(note), rate, 0.06+0.01*float64(k), 3)
			addTone(padR, at(b), length, hz(note)*1.002, rate, 0.08-0.01*float64(k), 3)
		}
	}

	left, right = make([]float64, n), make([]float64, n)
	for i := range n {
		j := i % loop
		// Every third round of the loop is a quiet break.
		gain, pad := 1.0, 1.0
		if (i/loop)%3 == 1 {
			gain, pad = 0.05, 0.3
		}
		mid := gain * (drums[j] + bass[j])
		left[i] = 0.7 * (mid + pad*padL[j] + 0.003*rnd.next())
		right[i] = 0.7 * (mid + pad*padR[j] + 0.003*rnd.next())
	}
	return left, right
}

func wavBytes(tb testing.TB, rate, bits int, channels ...[]float64) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := writeWAV(&buf, channels, rate, bits, nil); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func tempWAV(tb testing.TB, data []byte) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "song.wav")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		tb.Fatal(err)
	}
	return path
}

var (
	benchOnce      sync.Once
	benchL, benchR []float64
	benchMono      []float64
	benchWAV       []byte
	benchDelivery  []byte
)

func benchSong(tb testing.TB) {
	benchOnce.Do(func() {
		benchL, benchR = defaultSong(30).render()
		benchMono = make([]float64, len(benchL))
		for i := range benchL {
			benchMono[i] = (benchL[i] + benchR[i]) / 2
		}
		benchWAV = wavBytes(tb, 44100, 16, benchL, benchR)
		benchDelivery = wavBytes(tb, 48000, 24, benchL, benchR)
	})
}
