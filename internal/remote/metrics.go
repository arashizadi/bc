package remote

import (
	"bufio"
	"bytes"
	"context"
	"strconv"
	"strings"
)

// Metrics is a snapshot of a Linux host's load (RFC J6).
type Metrics struct {
	CPUs        int
	Load1       float64
	Load5       float64
	Load15      float64
	MemTotalKB  uint64
	MemAvailKB  uint64
	UptimeSecs  float64
	DiskTotal   uint64
	DiskFree    uint64
	Unsupported bool // the host has no /proc (e.g. macOS, BSD, Windows)
}

// metricsScript prints sections separated by markers; it only reads /proc and is harmless.
const metricsScript = `echo @cpus; nproc 2>/dev/null || getconf _NPROCESSORS_ONLN; echo @load; cat /proc/loadavg; echo @mem; grep -E '^(MemTotal|MemAvailable):' /proc/meminfo; echo @uptime; cat /proc/uptime`

// FetchMetrics collects load, memory, uptime, and home-filesystem usage.
func (c *Client) FetchMetrics(ctx context.Context) (Metrics, error) {
	out, err := c.Run(ctx, metricsScript)
	if err != nil && len(out) == 0 {
		return Metrics{Unsupported: true}, err
	}
	m := parseMetrics(out)
	if total, free, err := c.DiskUsage(c.home); err == nil {
		m.DiskTotal, m.DiskFree = total, free
	}
	return m, nil
}

func parseMetrics(out []byte) Metrics {
	var m Metrics
	section := ""
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "@") {
			section = line[1:]
			continue
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch section {
		case "cpus":
			m.CPUs, _ = strconv.Atoi(f[0])
		case "load":
			if len(f) >= 3 {
				m.Load1, _ = strconv.ParseFloat(f[0], 64)
				m.Load5, _ = strconv.ParseFloat(f[1], 64)
				m.Load15, _ = strconv.ParseFloat(f[2], 64)
			}
		case "mem":
			if len(f) >= 2 {
				v, _ := strconv.ParseUint(f[1], 10, 64)
				switch f[0] {
				case "MemTotal:":
					m.MemTotalKB = v
				case "MemAvailable:":
					m.MemAvailKB = v
				}
			}
		case "uptime":
			m.UptimeSecs, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	m.Unsupported = m.MemTotalKB == 0 && m.Load1 == 0 && m.UptimeSecs == 0
	return m
}
