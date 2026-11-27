package monitor

import "testing"

func TestCollect_Table(t *testing.T) {
	tests := []struct{ name string }{{"snapshot"}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := Collect()
			if s.GOOS == "" || s.GOARCH == "" || s.Goroutines <= 0 || s.NumCPU <= 0 {
				t.Fatalf("invalid snapshot: %#v", s)
			}
		})
	}
}

func TestCollectQuick_ReportsSystemUsage(t *testing.T) {
	_ = CollectQuick() // prime the CPU delta
	q := CollectQuick()
	if q.MemTotalMB == 0 || q.MemUsedMB == 0 || q.MemUsedMB > q.MemTotalMB {
		t.Fatalf("implausible memory: %+v", q)
	}
	if q.CPUPercent < 0 || q.CPUPercent > 100 || q.MemUsedPct <= 0 || q.MemUsedPct > 100 {
		t.Fatalf("percent out of range: %+v", q)
	}
}

func TestParseGPU(t *testing.T) {
	out := []byte("NVIDIA GeForce RTX 2070 with Max-Q Design, 37, 1024, 8192, 64, 6.28\nTesla T4, [N/A], 15, 15360, 40, [N/A]\n")
	got := parseGPU(out)
	if len(got) != 2 || got[0].UtilPct != 37 || got[0].MemTotalMB != 8192 || got[0].Name != "NVIDIA GeForce RTX 2070 with Max-Q Design" {
		t.Fatalf("got %+v", got)
	}
	if got[1].UtilPct != 0 || got[1].PowerW != 0 {
		t.Fatalf("N/A fields should parse as zero: %+v", got[1])
	}
}

func TestCollectGPU_RealToolWhenPresent(t *testing.T) {
	tool, ok := GPUTool("")
	if !ok {
		t.Skip("nvidia-smi not installed")
	}
	stats, err := CollectGPU(t.Context(), tool)
	if err != nil || len(stats) == 0 || stats[0].MemTotalMB <= 0 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
}
