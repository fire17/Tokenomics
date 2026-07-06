//go:build !unix

package main

import "time"

// sampleCPUSaturation has no portable implementation off unix; the load gate
// reports the sampler as unavailable and runs the stressor without the >=90%
// assertion (VAL-TEST-014's fd/CPU accounting is a unix seam).
func sampleCPUSaturation(window time.Duration) (float64, bool) {
	time.Sleep(window)
	return 0, false
}
