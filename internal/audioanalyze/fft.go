package audioanalyze

import (
	"math"
	"math/bits"
	"sync"
)

// fftPlan is a radix-4 decimation-in-frequency FFT of one power-of-two size.
// Input goes in natural order and output comes out in bit-reversed order, so
// nothing is ever permuted: readers look bins up through rev. The tables are
// built once and shared.
type fftPlan struct {
	n      int
	rev    []int32 // rev[k] is where bin k lands
	stages []fftStage
	radix2 bool // a last radix-2 stage when log2(n) is odd
}

type fftStage struct {
	q                            int
	w1r, w1i, w2r, w2i, w3r, w3i []float64
}

// fftPad keeps the real and imaginary buffers off the same cache sets.
const fftPad = 20

func fftBuffers(n int) (re, im []float64) {
	buf := make([]float64, 2*n+fftPad)
	return buf[:n], buf[n+fftPad:]
}

var fftPlans sync.Map // n -> *fftPlan

func planFFT(n int) *fftPlan {
	if p, ok := fftPlans.Load(n); ok {
		return p.(*fftPlan)
	}
	p, _ := fftPlans.LoadOrStore(n, newFFTPlan(n))
	return p.(*fftPlan)
}

func twiddle(k, n int) (float64, float64) {
	s, c := math.Sincos(-2 * math.Pi * float64(k) / float64(n))
	return c, s
}

func newFFTPlan(n int) *fftPlan {
	logn := bits.TrailingZeros(uint(n))
	p := &fftPlan{n: n, rev: make([]int32, n)}
	for i := range p.rev {
		p.rev[i] = int32(bits.Reverse32(uint32(i)) >> (32 - logn))
	}
	size := n
	for ; size >= 4; size /= 4 {
		q := size / 4
		st := fftStage{q: q}
		mk := func(m int) ([]float64, []float64) {
			re, im := make([]float64, q), make([]float64, q)
			for j := range q {
				re[j], im[j] = twiddle(m*j, size)
			}
			return re, im
		}
		st.w1r, st.w1i = mk(1)
		st.w2r, st.w2i = mk(2)
		st.w3r, st.w3i = mk(3)
		p.stages = append(p.stages, st)
	}
	p.radix2 = size == 2
	return p
}

func (p *fftPlan) transform(re, im []float64) {
	n := p.n
	re, im = re[:n], im[:n]
	for s := range p.stages {
		st := &p.stages[s]
		q := st.q
		if q == 1 {
			for i := 0; i+3 < n; i += 4 {
				r, m := (*[4]float64)(re[i:]), (*[4]float64)(im[i:])
				t0r, t0i := r[0]+r[2], m[0]+m[2]
				t1r, t1i := r[0]-r[2], m[0]-m[2]
				t2r, t2i := r[1]+r[3], m[1]+m[3]
				t3r, t3i := r[1]-r[3], m[1]-m[3]
				r[0], m[0] = t0r+t2r, t0i+t2i
				r[1], m[1] = t0r-t2r, t0i-t2i
				r[2], m[2] = t1r+t3i, t1i-t3r
				r[3], m[3] = t1r-t3i, t1i+t3r
			}
			continue
		}
		w1r, w1i, w2r, w2i, w3r, w3i := st.w1r[:q], st.w1i[:q], st.w2r[:q], st.w2i[:q], st.w3r[:q], st.w3i[:q]
		for i := 0; i+4*q <= n; i += 4 * q {
			ar, ai := re[i:i+q], im[i:i+q]
			br, bi := re[i+q:i+2*q], im[i+q:i+2*q]
			cr, ci := re[i+2*q:i+3*q], im[i+2*q:i+3*q]
			dr, di := re[i+3*q:i+4*q], im[i+3*q:i+4*q]
			for j := range ar {
				// The quarters take outputs 0, 2, 1, 3: bit-reversed order.
				t0r, t0i := ar[j]+cr[j], ai[j]+ci[j]
				t1r, t1i := ar[j]-cr[j], ai[j]-ci[j]
				t2r, t2i := br[j]+dr[j], bi[j]+di[j]
				t3r, t3i := br[j]-dr[j], bi[j]-di[j]
				ar[j], ai[j] = t0r+t2r, t0i+t2i
				xr, xi := t0r-t2r, t0i-t2i
				br[j], bi[j] = xr*w2r[j]-xi*w2i[j], xr*w2i[j]+xi*w2r[j]
				yr, yi := t1r+t3i, t1i-t3r
				cr[j], ci[j] = yr*w1r[j]-yi*w1i[j], yr*w1i[j]+yi*w1r[j]
				zr, zi := t1r-t3i, t1i+t3r
				dr[j], di[j] = zr*w3r[j]-zi*w3i[j], zr*w3i[j]+zi*w3r[j]
			}
		}
	}
	if p.radix2 {
		for i := 0; i+1 < n; i += 2 {
			ar, ai, br, bi := re[i], im[i], re[i+1], im[i+1]
			re[i], im[i] = ar+br, ai+bi
			re[i+1], im[i+1] = ar-br, ai-bi
		}
	}
}

// realFFT transforms n Hann-windowed real samples through a complex FFT of
// n/2 points. One realFFT belongs to one goroutine.
type realFFT struct {
	n      int
	plan   *fftPlan
	window []float64
	wr, wi []float64
	re, im []float64
	mag    []float64
}

type realTables struct{ window, wr, wi []float64 }

var realTableCache sync.Map

func tablesFor(n int) *realTables {
	if t, ok := realTableCache.Load(n); ok {
		return t.(*realTables)
	}
	tb := &realTables{window: hannWindow(n), wr: make([]float64, n/2), wi: make([]float64, n/2)}
	for k := range tb.wr {
		tb.wr[k], tb.wi[k] = twiddle(k, n)
	}
	t, _ := realTableCache.LoadOrStore(n, tb)
	return t.(*realTables)
}

func newRealFFT(n int) *realFFT {
	tb := tablesFor(n)
	re, im := fftBuffers(n / 2)
	return &realFFT{n: n, plan: planFFT(n / 2), window: tb.window, wr: tb.wr, wi: tb.wi,
		re: re, im: im, mag: make([]float64, n/2+1)}
}

// magnitudes returns |X[k]| of the Hann-windowed frame x for k in [lo, hi].
// Other bins of the returned slice are stale.
func (f *realFFT) magnitudes(x []float64, lo, hi int) []float64 {
	h := f.n / 2
	x, w := x[:f.n], f.window[:f.n]
	re, im := f.re[:h], f.im[:h]
	for i := range re {
		re[i] = x[2*i] * w[2*i]
		im[i] = x[2*i+1] * w[2*i+1]
	}
	f.plan.transform(re, im)

	wr, wi, mag, rev := f.wr[:h], f.wi[:h], f.mag[:h+1], f.plan.rev[:h]
	if lo == 0 {
		mag[0] = math.Abs(re[0] + im[0])
		lo = 1
	}
	if hi >= h {
		mag[h] = math.Abs(re[0] - im[0])
		hi = h - 1
	}
	// Bins k and h-k come from the same pair.
	for k := lo; k <= hi; k++ {
		m := h - k
		if m < k && m >= lo {
			k = h - lo // the bins up to here came with their mirrors
			continue
		}
		a, b := rev[k], rev[m]
		ar, ai, br, bi := re[a], im[a], re[b], im[b]
		er, ei := (ar+br)*0.5, (ai-bi)*0.5
		or, oi := (ai+bi)*0.5, (br-ar)*0.5 // (a - conj(b)) / 2i
		tr, ti := or*wr[k]-oi*wi[k], or*wi[k]+oi*wr[k]
		xr, xi := er+tr, ei+ti
		mag[k] = math.Sqrt(xr*xr + xi*xi)
		if m <= hi && m > k {
			yr, yi := er-tr, ti-ei
			mag[m] = math.Sqrt(yr*yr + yi*yi)
		}
	}
	return f.mag
}
