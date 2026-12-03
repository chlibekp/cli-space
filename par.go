package main

import (
	"sync"
	"sync/atomic"
)

// parRows runs f over rows [0,n) on all workers. Rows are handed out in
// small chunks from a shared counter, so a worker that runs slower (an
// efficiency core on Apple Silicon or a hybrid Intel CPU, or rows that are
// costlier to shade) just takes fewer chunks and nobody waits on it.
func parRows(n int, f func(y0, y1 int)) {
	parRowsW(n, func(_, y0, y1 int) { f(y0, y1) })
}

// parRowsW is parRows that also passes the worker index (0..numWorkers()-1),
// for per-worker scratch buffers.
func parRowsW(n int, f func(w, y0, y1 int)) {
	if n <= 0 {
		return
	}
	workers := min(numWorkers(), n)
	// about 16 chunks per worker: fine enough to balance, coarse enough
	// that the counter costs nothing
	chunk := max(1, n/(workers*16))
	if workers == 1 {
		f(0, 0, n)
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				y0 := int(next.Add(int64(chunk))) - chunk
				if y0 >= n {
					return
				}
				f(w, y0, min(y0+chunk, n))
			}
		}()
	}
	wg.Wait()
}
