package app

import (
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
)

// Profiling flags (RFC M4).
var cpuProfile, memProfile, traceFile string

// startProfiling enables the requested profiles and returns a function that finalizes them.
func startProfiling(cpu, mem, tr string) (func(), error) {
	var stops []func()
	stopAll := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	if cpu != "" {
		f, err := os.Create(cpu)
		if err != nil {
			return nil, err
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			f.Close()
			return nil, err
		}
		stops = append(stops, func() { pprof.StopCPUProfile(); f.Close() })
	}
	if tr != "" {
		f, err := os.Create(tr)
		if err != nil {
			stopAll()
			return nil, err
		}
		if err := trace.Start(f); err != nil {
			f.Close()
			stopAll()
			return nil, err
		}
		stops = append(stops, func() { trace.Stop(); f.Close() })
	}
	if mem != "" {
		stops = append(stops, func() {
			f, err := os.Create(mem)
			if err != nil {
				return
			}
			defer f.Close()
			runtime.GC() // report live objects only
			_ = pprof.WriteHeapProfile(f)
		})
	}
	return stopAll, nil
}
