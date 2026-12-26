package app

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/monitor"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

type monitorTickMsg struct{ gen int }

type monitorSampleMsg struct {
	At   time.Time
	Full bool
	Q    monitor.QuickSnapshot
	S    monitor.Snapshot
	C    []connectionProbe
	G    []monitor.GPUStat
	// Conns/GPU report that C/G were probed in this sample (they run less often).
	Conns, GPU bool
}

func (m *model) cycleUtility(next bool) {
	if len(m.utilityTabs) == 0 {
		return
	}
	if next {
		m.utilityIndex = (m.utilityIndex + 1) % len(m.utilityTabs)
	} else {
		m.utilityIndex--
		if m.utilityIndex < 0 {
			m.utilityIndex = len(m.utilityTabs) - 1
		}
	}
	m.utilityVisible = true
	m.status = uiText("st_utility", map[string]any{"Value": m.utilityTabs[m.utilityIndex]}, "Utility: "+m.utilityTabs[m.utilityIndex])
}

func (m model) utilitySummary() string {
	s := struct {
		Goroutines   int
		GOOS, GOARCH string
	}{runtime.NumGoroutine(), runtime.GOOS, runtime.GOARCH}
	activeUtility := "none"
	if len(m.utilityTabs) > 0 {
		activeUtility = m.utilityTabs[m.utilityIndex]
	}
	return uiText("m_utility_summary", map[string]any{
		"Utility":    activeUtility,
		"Goroutines": s.Goroutines,
		"GOOS":       s.GOOS,
		"GOARCH":     s.GOARCH,
		"Paused":     m.opsPaused,
		"AllPaused":  m.allOpsPaused,
		"Blocking":   m.blockingMode,
		"OpsHistory": len(m.opHistory),
	}, "Utility")
}

func (m model) monitorBarText() string {
	return renderUI("monitor_bar", map[string]any{
		"CPU":        fmt.Sprintf("%.1f%%", latestPoint(m.monitorCPU)),
		"Goroutines": m.monitorGoroutine,
		"AllocMB":    m.monitorAllocMB,
		"RAM":        fmt.Sprintf("%s/%s (%.0f%%)", humanSize(int64(latestPoint(m.monitorMem))*1024*1024), humanSize(int64(m.monitorMemTotalMB)*1024*1024), m.monitorMemPct),
		"Rx":         formatRateKBs(latestPoint(m.monitorNetRxKB)),
		"Tx":         formatRateKBs(latestPoint(m.monitorNetTxKB)),
		"RxPkt":      fmt.Sprintf("%.2f/s", latestPoint(m.monitorNetRxPkt)),
		"TxPkt":      fmt.Sprintf("%.2f/s", latestPoint(m.monitorNetTxPkt)),
		"Queue":      len(m.queue.Tasks) + len(m.shiftQueue.Tasks),
		"Paused":     m.opsPaused || m.allOpsPaused,
		"MemData":    m.monitorMem,
	})
}

func (m *model) applyMonitorSample(msg monitorSampleMsg) {
	s := msg.Q
	m.monitorNumCPU = s.NumCPU
	m.monitorGoroutine = s.Goroutines
	m.monitorAllocMB = s.AllocMB
	m.monitorMemTotalMB = s.MemTotalMB
	m.monitorMemPct = s.MemUsedPct
	m.monitorCPU = appendMonitorSample(m.monitorCPU, s.CPUPercent, 60)
	m.monitorMem = appendMonitorSample(m.monitorMem, float64(s.MemUsedMB), 60)
	if !msg.Full {
		return
	}
	fs := msg.S
	if m.monitorNetIface == nil {
		m.monitorNetIface = map[string][]float64{}
	}
	if m.monitorPrevIface == nil {
		m.monitorPrevIface = map[string]uint64{}
	}
	now := msg.At
	if now.IsZero() {
		now = time.Now()
	}
	dt := now.Sub(m.monitorPrevTick).Seconds()
	if dt <= 0 {
		dt = 1
	}
	rxRate := bytesRateKBps(m.monitorPrevRxB, fs.NetRxBytes, dt)
	txRate := bytesRateKBps(m.monitorPrevTxB, fs.NetTxBytes, dt)
	rxpRate := countersRate(m.monitorPrevRxPkt, fs.NetRxPkts, dt)
	txpRate := countersRate(m.monitorPrevTxPkt, fs.NetTxPkts, dt)
	drRate := bytesRateKBps(m.monitorPrevDRB, fs.DiskReadB, dt)
	dwRate := bytesRateKBps(m.monitorPrevDWB, fs.DiskWriteB, dt)
	m.monitorNetRxKB = appendMonitorSample(m.monitorNetRxKB, rxRate, 60)
	m.monitorNetTxKB = appendMonitorSample(m.monitorNetTxKB, txRate, 60)
	m.monitorNetRxPkt = appendMonitorSample(m.monitorNetRxPkt, rxpRate, 60)
	m.monitorNetTxPkt = appendMonitorSample(m.monitorNetTxPkt, txpRate, 60)
	m.monitorDiskRKB = appendMonitorSample(m.monitorDiskRKB, drRate, 60)
	m.monitorDiskWKB = appendMonitorSample(m.monitorDiskWKB, dwRate, 60)
	m.monitorPrevRxB = fs.NetRxBytes
	m.monitorPrevTxB = fs.NetTxBytes
	m.monitorPrevRxPkt = fs.NetRxPkts
	m.monitorPrevTxPkt = fs.NetTxPkts
	m.monitorPrevDRB = fs.DiskReadB
	m.monitorPrevDWB = fs.DiskWriteB
	m.monitorNetStats = fs.Net
	if msg.Conns {
		m.monitorConnStats = msg.C
	}
	if msg.GPU {
		m.monitorGPU = msg.G
	}
	m.monitorDisks = fs.Disks
	for _, n := range fs.Net {
		cur := n.RxBytes + n.TxBytes
		prev := m.monitorPrevIface[n.Name]
		rate := bytesRateKBps(prev, cur, dt)
		m.monitorNetIface[n.Name] = appendMonitorSample(m.monitorNetIface[n.Name], rate, 60)
		m.monitorPrevIface[n.Name] = cur
	}
	m.monitorPrevTick = now
	m.monitorDirty = true
}

func appendMonitorSample(in []float64, v float64, maxN int) []float64 {
	out := append(in, v)
	if len(out) > maxN {
		out = out[len(out)-maxN:]
	}
	return out
}

func bytesRateKBps(prev, cur uint64, dt float64) float64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return float64(cur-prev) / dt / 1024
}

func countersRate(prev, cur uint64, dt float64) float64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return float64(cur-prev) / dt
}

func monitorTickAfter(gen int, d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return monitorTickMsg{gen: gen} })
}

// Connection probes run less often than the 0.7 s CPU/memory sampling.
const connProbeEvery = 5 * time.Second

// startMonitorLoop (re)starts the single sampling loop. Opening the monitor or showing the
// bar again replaces the running loop instead of adding a second one.
func (m *model) startMonitorLoop() tea.Cmd {
	m.monitorGen++
	if m.prompts.Kind == prompt.KindMonitors {
		m.startGPUStream()
	}
	return tea.Batch(m.requestMonitorSample(), monitorTickAfter(m.monitorGen, monitorTickInterval(m.prompts.Kind == prompt.KindMonitors, m.showMonitorBar)))
}

func (m *model) handleMonitorTick(msg monitorTickMsg) tea.Cmd {
	modal := m.prompts.Kind == prompt.KindMonitors
	if !modal {
		m.stopGPUStream() // GPU details are only shown in the monitor window
	}
	if msg.gen != m.monitorGen || (!modal && !m.showMonitorBar) {
		return nil // a replaced loop, or nothing shows monitors any more
	}
	return tea.Batch(m.requestMonitorSample(), monitorTickAfter(m.monitorGen, monitorTickInterval(modal, m.showMonitorBar)))
}

// requestMonitorSample starts a sample unless one is still running, so slow probes never
// pile up behind the tick.
func (m *model) requestMonitorSample() tea.Cmd {
	if m.monitorSampling {
		return nil
	}
	m.monitorSampling = true
	full := m.prompts.Kind == prompt.KindMonitors
	now := time.Now()
	opts := sampleOptions{full: full}
	if full && now.Sub(m.lastConnProbe) >= connProbeEvery {
		opts.conns = true
		m.lastConnProbe = now
	}
	opts.gpu = full // reads the GPU stream's latest values: cheap
	return m.monitorSampleCmd(opts)
}

type sampleOptions struct {
	full, conns, gpu bool
}

// monitorSampleCmd samples metrics off the UI goroutine. Connections are snapshotted so the
// probe never reads live model state (or re-reads config from disk).
func (m model) monitorSampleCmd(opts sampleOptions) tea.Cmd {
	full := opts.full
	conns := networkHosts(m.cfg.Connections)
	pool := m.remotePool
	gpu := m.gpuStream
	return func() tea.Msg {
		msg := monitorSampleMsg{
			At:   time.Now(),
			Full: full,
			Q:    monitor.CollectQuick(),
		}
		if full {
			msg.S = monitor.Collect()
		}
		if opts.conns {
			msg.Conns = true
			msg.C = probeConnectionsForMonitor(conns)
			attachRemoteMetrics(msg.C, conns, pool)
		}
		if opts.gpu && gpu != nil {
			// The stream's latest reading: no process is started per sample.
			msg.GPU = true
			msg.G = gpu.Latest()
		}
		return msg
	}
}

// networkHosts leaves out containers, pods and rclone remotes: their names are not
// addresses, so there is nothing to look up or dial.
func networkHosts(conns []remote.Profile) []remote.Profile {
	out := make([]remote.Profile, 0, len(conns))
	for _, c := range conns {
		if !isToolConn(c) {
			out = append(out, c)
		}
	}
	return out
}

func probeConnectionsForMonitor(conns []remote.Profile) []connectionProbe {
	if len(conns) == 0 {
		return nil
	}
	// Hosts are probed concurrently: the slowest host bounds the sample, not their sum.
	out := make([]connectionProbe, min(len(conns), 12))
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() { out[i] = probeConnection(conns[i]) })
	}
	wg.Wait()
	return out
}

func probeConnection(c remote.Profile) connectionProbe {
	name := c.Name
	if name == "" {
		name = c.User + "@" + c.Host
	}
	port := c.Port
	if port <= 0 {
		port = 22
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	p := connectionProbe{Name: name, Addr: addr}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", c.Host)
	v4 := make([]string, 0, 2)
	v6 := make([]string, 0, 2)
	for _, ip := range ips {
		if ip.To4() != nil {
			v4 = append(v4, ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	p.IPv4 = strings.Join(v4, ",")
	p.IPv6 = strings.Join(v6, ",")
	var wg sync.WaitGroup
	wg.Go(func() {
		start := time.Now()
		if conn, err := net.DialTimeout("tcp", addr, 280*time.Millisecond); err == nil {
			p.Up = true
			p.LatencyMS = float64(time.Since(start).Milliseconds())
			_ = conn.Close()
		}
	})
	wg.Go(func() {
		if k8c, err := net.DialTimeout("tcp", net.JoinHostPort(c.Host, "6443"), 180*time.Millisecond); err == nil {
			p.K8sAPIUp = true
			_ = k8c.Close()
		}
	})
	wg.Wait()
	return p
}

func monitorTickInterval(modalOpen, barOpen bool) time.Duration {
	if modalOpen {
		return 700 * time.Millisecond
	}
	if barOpen {
		return 1600 * time.Millisecond
	}
	return 2 * time.Second
}

func (m *model) monitorViewportRows() int {
	hint := splitLines(hintBar(renderUI("hint_monitor_modal", nil), m.monitorWidth()-6))
	return m.dialogRoom(3+len(hint), 60)
}

func (m *model) monitorScrollBy(delta int) {
	m.monitorScroll += delta
	m.clampMonitorScroll()
}

func (m *model) monitorScrollToStart() {
	m.monitorScroll = 0
}

func (m *model) monitorScrollToEnd() {
	m.rebuildMonitorCacheIfNeeded()
	total := len(m.monitorBodyCache)
	vh := m.monitorViewportRows()
	if total > vh {
		m.monitorScroll = total - vh
	} else {
		m.monitorScroll = 0
	}
}

func (m *model) clampMonitorScroll() {
	m.rebuildMonitorCacheIfNeeded()
	total := len(m.monitorBodyCache)
	vh := m.monitorViewportRows()
	maxScroll := max(total-vh, 0)
	if m.monitorScroll < 0 {
		m.monitorScroll = 0
	}
	if m.monitorScroll > maxScroll {
		m.monitorScroll = maxScroll
	}
}

func (m *model) invalidateMonitorCache() { m.monitorDirty = true }

func (m *model) rebuildMonitorCacheIfNeeded() {
	if !m.monitorDirty && m.monitorCacheW == m.width && m.monitorCacheH == m.height && len(m.monitorBodyCache) > 0 {
		return
	}
	m.monitorBodyCache = m.monitorBodyLines()
	m.monitorVersion++
	m.monitorCacheW = m.width
	m.monitorCacheH = m.height
	m.monitorDirty = false
}

// attachRemoteMetrics samples load/memory/disk for hosts that already have a live SSH
// connection; it never dials just to collect metrics.
func attachRemoteMetrics(probes []connectionProbe, conns []remote.Profile, pool *remote.Pool) {
	if pool == nil {
		return
	}
	var wg sync.WaitGroup
	for i := range min(len(probes), len(conns)) {
		c, ok := pool.Existing(connectionKey(conns[i]))
		if !ok {
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if mt, err := c.FetchMetrics(ctx); err == nil && !mt.Unsupported {
				probes[i].Metrics = &mt
			}
		})
	}
	wg.Wait()
}

// startGPUStreamFunc starts the stream; tests replace it so they never leave a real
// nvidia-smi running.
var startGPUStreamFunc = monitor.StartGPUStream

// gpuStreamInterval is how often the running nvidia-smi reports.
const gpuStreamInterval = time.Second

// startGPUStream starts one long-lived nvidia-smi for the monitor window (when a GPU tool
// exists and GPU monitoring is not disabled).
func (m *model) startGPUStream() {
	if m.gpuStream != nil {
		return
	}
	tool, ok := monitor.GPUTool(m.cfg.Tools["nvidia-smi"])
	if !ok || !(m.cfg.Monitors.GPU || m.cfg.Tools["nvidia-smi"] == "") {
		return
	}
	if s, err := startGPUStreamFunc(tool, gpuStreamInterval); err == nil {
		m.gpuStream = s
	}
}

// stopGPUStream ends nvidia-smi without blocking the UI.
func (m *model) stopGPUStream() {
	if s := m.gpuStream; s != nil {
		m.gpuStream = nil
		go s.Stop()
	}
}
