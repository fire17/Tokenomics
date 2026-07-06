package data

import (
	"context"
	"runtime"
	"sync"
)

// mapFilesParallel parses files concurrently across a bounded worker pool and
// returns the per-file results in the SAME order as the input. Each worker
// writes only its own result slot (out[i]), so no locking is needed on the
// output and the result is fully deterministic regardless of scheduling — the
// per-file parse fn must itself be a pure function of the file's contents.
//
// This is the only source of parallelism in ingestion: file DISCOVERY (the walk
// order) and RE-ASSEMBLY (dedup / append) stay strictly sequential in the
// callers, so parallel output is byte-identical to a serial parse.
//
// Cancellation: ctx is checked at every file boundary — the dispatcher stops
// scheduling new files and each worker stops taking new ones the moment ctx is
// done, so a large parse aborts promptly (within one in-flight file per worker).
// Slots for un-parsed files keep their zero value; callers detect the abort via
// ctx.Err() and discard the (now partial) result rather than emit wrong totals.
func mapFilesParallel[T any](ctx context.Context, files []string, workers int, fn func(path string) T) []T {
	out := make([]T, len(files))
	if len(files) == 0 {
		return out
	}
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers > len(files) {
		workers = len(files)
	}
	if workers <= 1 {
		for i, f := range files {
			if ctx.Err() != nil {
				break // cancelled → stop; remaining slots stay zero
			}
			out[i] = fn(f)
		}
		return out
	}

	idx := make(chan int)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range idx {
				if ctx.Err() != nil {
					continue // cancelled → drain the channel without parsing
				}
				out[i] = fn(files[i])
			}
		}()
	}
	for i := range files {
		select {
		case <-ctx.Done():
			// Stop feeding work; close idx so workers drain and exit.
			close(idx)
			wg.Wait()
			return out
		case idx <- i:
		}
	}
	close(idx)
	wg.Wait()
	return out
}
