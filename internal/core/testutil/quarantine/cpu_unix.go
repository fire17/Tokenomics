//go:build unix

package main

import (
	"runtime"
	"syscall"
	"time"
)

// sampleCPUSaturation measures this process's aggregate CPU utilization over the
// window via getrusage(RUSAGE_SELF): (Δutime+Δstime) / (wall * NumCPU) as a
// percentage. With N=GOMAXPROCS busy workers pinning every core this approaches
// 100%, so it is a real, dependency-free "aggregate CPU >= 90%" check on unix.
func sampleCPUSaturation(window time.Duration) (float64, bool) {
	var r0 syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r0); err != nil {
		return 0, false
	}
	t0 := time.Now()
	time.Sleep(window)
	var r1 syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r1); err != nil {
		return 0, false
	}
	wall := time.Since(t0).Seconds()
	cpuSecs := tvSeconds(r1.Utime) - tvSeconds(r0.Utime) + tvSeconds(r1.Stime) - tvSeconds(r0.Stime)
	cores := float64(runtime.NumCPU())
	if wall <= 0 || cores <= 0 {
		return 0, false
	}
	return 100.0 * cpuSecs / (wall * cores), true
}

func tvSeconds(tv syscall.Timeval) float64 {
	return float64(tv.Sec) + float64(tv.Usec)/1e6
}
