package testutil

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// LoadBound scales fixture deadlines for host load and CPU-starved runtimes.
func LoadBound(base time.Duration) time.Duration {
	load := 1.0
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v > load {
				load = v
			}
		}
	}
	cpus := runtime.GOMAXPROCS(0)
	if cpus < 1 {
		cpus = 1
	}
	scale := load
	if constrained := 16.0 / float64(cpus); constrained > scale {
		scale = constrained
	}
	if scale < 1 {
		scale = 1
	}
	if scale > 4 {
		scale = 4
	}
	return time.Duration(float64(base) * scale)
}
