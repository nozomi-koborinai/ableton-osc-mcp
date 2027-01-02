package audioanalyze

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

// background serves the short passes that run to the end between two checks of ctx.
var background = context.Background()

func workers() int { return runtime.GOMAXPROCS(0) }

// chunkCount splits n items into chunks of a fixed size. The split never
// depends on the number of cores, so sums folded chunk by chunk come out the
// same on every machine.
func chunkCount(n, size int) int { return (n + size - 1) / size }

// parallelChunks runs body over [0, n) in chunks of size items on all cores.
// setup makes the scratch space of one worker. It stops early once ctx is done.
func parallelChunks[S any](ctx context.Context, n, size int, setup func() S, body func(s S, chunk, from, to int)) error {
	chunks := chunkCount(n, size)
	if chunks == 0 {
		return ctx.Err()
	}
	workers := min(workers(), chunks)
	if workers == 1 {
		s := setup()
		for c := 0; c < chunks; c++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			body(s, c, c*size, min(n, (c+1)*size))
		}
		return ctx.Err()
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Go(func() {
			s := setup()
			for {
				c := int(next.Add(1) - 1)
				if c >= chunks || ctx.Err() != nil {
					return
				}
				body(s, c, c*size, min(n, (c+1)*size))
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

func noScratch() struct{} { return struct{}{} }

// concurrently runs independent tasks side by side and waits for all of them.
func concurrently(tasks ...func()) {
	if len(tasks) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, task := range tasks[1:] {
		wg.Go(task)
	}
	tasks[0]()
	wg.Wait()
}
