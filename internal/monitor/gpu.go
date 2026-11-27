package monitor

import (
	"bytes"
	"context"
	"encoding/csv"
	"os/exec"
	"strconv"
	"strings"
)

// GPUStat is one GPU's utilization (RFC K3).
type GPUStat struct {
	Name       string
	UtilPct    float64
	MemUsedMB  float64
	MemTotalMB float64
	TempC      float64
	PowerW     float64
}

// gpuQuery asks nvidia-smi for a fixed, script-friendly CSV (no units, no header).
var gpuQuery = []string{"--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits"}

// GPUTool returns the nvidia-smi binary to use: override when set, else PATH lookup.
func GPUTool(override string) (string, bool) {
	if override != "" {
		return override, true
	}
	p, err := exec.LookPath("nvidia-smi")
	return p, err == nil
}

// CollectGPU samples all NVIDIA GPUs. It returns nil when no tool is available.
func CollectGPU(ctx context.Context, tool string) ([]GPUStat, error) {
	if tool == "" {
		return nil, nil
	}
	out, err := exec.CommandContext(ctx, tool, gpuQuery...).Output()
	if err != nil {
		return nil, err
	}
	return parseGPU(out), nil
}

func parseGPU(out []byte) []GPUStat {
	r := csv.NewReader(bytes.NewReader(out))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil
	}
	num := func(s string) float64 {
		v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64) // "[N/A]" parses as 0
		return v
	}
	stats := make([]GPUStat, 0, len(rows))
	for _, f := range rows {
		if len(f) < 6 {
			continue
		}
		stats = append(stats, GPUStat{Name: strings.TrimSpace(f[0]), UtilPct: num(f[1]), MemUsedMB: num(f[2]), MemTotalMB: num(f[3]), TempC: num(f[4]), PowerW: num(f[5])})
	}
	return stats
}
