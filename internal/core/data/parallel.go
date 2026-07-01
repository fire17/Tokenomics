package data

import (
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
func mapFilesParallel[T any](files []string, workers int, fn func(path string) T) []T {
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
				out[i] = fn(files[i])
			}
		}()
	}
	for i := range files {
		idx <- i
	}
	close(idx)
	wg.Wait()
	return out
}
