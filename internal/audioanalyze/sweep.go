package audioanalyze

import (
	"cmp"
	"context"
)

// consumer is one measurement that reads the downmix of a signal front to
// back. Several consumers of the same signal share one sweep over it.
type consumer struct {
	// Work item i reads samples from i*hop-before up to i*hop+after.
	items, hop    int
	before, after int
	// run does items [from, to), which may be done in any order.
	run func(ctx context.Context, view *signal, from, to int) error
	// follow, instead of run, takes the samples in order up to `to`.
	follow func(ctx context.Context, view *signal, to int)
}

// sweepSegment is how many samples of a converted signal are held at a time.
const sweepSegment = 1 << 19

// sweep feeds sig to every consumer. A converted signal is converted once,
// segment by segment; any other is read by each consumer on its own.
func sweep(ctx context.Context, sig *signal, consumers ...*consumer) error {
	errs := make([]error, len(consumers))
	each := func(view *signal, from, to int) error {
		tasks := make([]func(), 0, len(consumers))
		for i, c := range consumers {
			if c == nil {
				continue
			}
			if c.follow != nil {
				tasks = append(tasks, func() { c.follow(ctx, view, to) })
				continue
			}
			lo, hi := min(c.items, chunkCount(from, c.hop)), min(c.items, chunkCount(to, c.hop))
			if to >= sig.n {
				hi = c.items
			}
			if lo < hi {
				tasks = append(tasks, func() { errs[i] = c.run(ctx, view, lo, hi) })
			}
		}
		concurrently(tasks...)
		return cmp.Or(append(errs, ctx.Err())...)
	}
	if sig.conv == nil {
		return sig.done(each(sig, 0, sig.n))
	}
	before, after := 0, 0
	for _, c := range consumers {
		if c != nil {
			before, after = max(before, c.before), max(after, c.after)
		}
	}
	buf := make([]float64, min(sig.n, sweepSegment+before+after))
	held, heldTo := 0, 0
	readers := make([]*signalReader, workers())
	for i := range readers {
		readers[i] = sig.reader()
	}
	for from := 0; from < sig.n; from += sweepSegment {
		to := min(sig.n, from+sweepSegment)
		lo, hi := max(0, from-before), min(sig.n, to+after)
		kept := copy(buf, buf[lo-held:heldTo-held])
		fresh := buf[kept : hi-lo]
		start, share := lo+kept, max(readPiece, chunkCount(len(fresh), len(readers)))
		tasks := make([]func(), 0, len(readers))
		for i, r := range readers {
			a, b := i*share, min(len(fresh), (i+1)*share)
			if a >= b {
				break
			}
			tasks = append(tasks, func() {
				for ; a < b && ctx.Err() == nil; a += readPiece {
					e := min(b, a+readPiece)
					copy(fresh[a:e], r.downmix(start+a, start+e))
				}
			})
		}
		concurrently(tasks...)
		if err := sig.done(ctx.Err()); err != nil {
			return err
		}
		held, heldTo = lo, hi
		view := memorySignal(buf[:hi-lo])
		view.n, view.offset = sig.n, lo
		if err := each(view, from, to); err != nil {
			return err
		}
	}
	return sig.done(ctx.Err())
}

// inRange runs body over items [from, to) in parallel chunks.
func inRange[S any](ctx context.Context, from, to, size int, setup func() S, body func(s S, lo, hi int)) error {
	return parallelChunks(ctx, to-from, size, setup, func(s S, _, lo, hi int) { body(s, from+lo, from+hi) })
}
