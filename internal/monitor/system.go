package monitor

import (
	"net"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	mcpu "github.com/shirou/gopsutil/v4/cpu"
	mdisk "github.com/shirou/gopsutil/v4/disk"
	mmem "github.com/shirou/gopsutil/v4/mem"
	mnet "github.com/shirou/gopsutil/v4/net"
)

type Snapshot struct {
	Goroutines int
	GOOS       string
	GOARCH     string
	NumCPU     int
	AllocMB    uint64
	SysMB      uint64
	Net        []NetStat
	Disks      []DiskStat
	NetRxBytes uint64
	NetTxBytes uint64
	NetRxPkts  uint64
	NetTxPkts  uint64
	DiskReadB  uint64
	DiskWriteB uint64
	CPUPercent float64
}

type NetStat struct {
	Name      string
	Up        bool
	RxBytes   uint64
	TxBytes   uint64
	RxPackets uint64
	TxPackets uint64
	IPv4      string
	IPv6      string
	MTU       int
}

type DiskStat struct {
	Mount   string
	TotalMB uint64
	FreeMB  uint64
	UsedPct float64
}

type QuickSnapshot struct {
	Goroutines int
	NumCPU     int
	AllocMB    uint64 // bc's own Go heap
	CPUPercent float64
	MemUsedMB  uint64
	MemTotalMB uint64
	MemUsedPct float64
}

// Collect returns a lightweight runtime snapshot for the local process environment.
func Collect() Snapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	infoMap := interfaceInfo()
	netStats := collectNetStats(infoMap)
	disks := collectDiskStats()
	netRx, netTx, netRxPkts, netTxPkts := netTotals(netStats)
	diskRead, diskWrite := collectDiskIOTotals()
	return Snapshot{
		Goroutines: runtime.NumGoroutine(),
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		NumCPU:     runtime.NumCPU(),
		AllocMB:    ms.Alloc / 1024 / 1024,
		SysMB:      ms.Sys / 1024 / 1024,
		Net:        netStats,
		Disks:      disks,
		NetRxBytes: netRx,
		NetTxBytes: netTx,
		NetRxPkts:  netRxPkts,
		NetTxPkts:  netTxPkts,
		DiskReadB:  diskRead,
		DiskWriteB: diskWrite,
	}
}

// Interface names, flags, and addresses change rarely, but reading them is expensive on
// Windows (each Interface.Addrs call re-queries every adapter). They are cached briefly;
// the counters that change every sample are read fresh.
const slowInfoTTL = 30 * time.Second

var slowInfo struct {
	sync.Mutex
	ifaceAt time.Time
	ifaces  map[string]NetStat
	partsAt time.Time
	parts   []string
}

func interfaceInfo() map[string]NetStat {
	slowInfo.Lock()
	defer slowInfo.Unlock()
	if slowInfo.ifaces != nil && time.Since(slowInfo.ifaceAt) < slowInfoTTL {
		return slowInfo.ifaces
	}
	ifaces, _ := net.Interfaces()
	infoMap := make(map[string]NetStat, len(ifaces))
	for _, inf := range ifaces {
		ns := NetStat{Name: inf.Name, Up: inf.Flags&net.FlagUp != 0, MTU: inf.MTU}
		as, _ := inf.Addrs()
		v4 := make([]string, 0, 2)
		v6 := make([]string, 0, 2)
		for _, a := range as {
			ip, _, err := net.ParseCIDR(a.String())
			if err != nil || ip == nil {
				continue
			}
			if ip.To4() != nil {
				v4 = append(v4, ip.String())
			} else {
				v6 = append(v6, ip.String())
			}
		}
		ns.IPv4 = strings.Join(v4, ",")
		ns.IPv6 = strings.Join(v6, ",")
		infoMap[inf.Name] = ns
	}
	slowInfo.ifaces, slowInfo.ifaceAt = infoMap, time.Now()
	return infoMap
}

func partitionMounts() []string {
	slowInfo.Lock()
	defer slowInfo.Unlock()
	if slowInfo.parts != nil && time.Since(slowInfo.partsAt) < slowInfoTTL {
		return slowInfo.parts
	}
	parts, err := mdisk.Partitions(false)
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	mounts := make([]string, 0, len(parts))
	for _, p := range parts {
		if _, ok := seen[p.Mountpoint]; !ok {
			seen[p.Mountpoint] = struct{}{}
			mounts = append(mounts, p.Mountpoint)
		}
	}
	slowInfo.parts, slowInfo.partsAt = mounts, time.Now()
	return mounts
}

func collectNetStats(infoMap map[string]NetStat) []NetStat {
	counters, err := mnet.IOCounters(true)
	if err != nil {
		return nil
	}
	out := make([]NetStat, 0, len(counters))
	for _, c := range counters {
		base := infoMap[c.Name]
		out = append(out, NetStat{
			Name:      c.Name,
			Up:        base.Up,
			RxBytes:   c.BytesRecv,
			TxBytes:   c.BytesSent,
			RxPackets: c.PacketsRecv,
			TxPackets: c.PacketsSent,
			IPv4:      base.IPv4,
			IPv6:      base.IPv6,
			MTU:       base.MTU,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func collectDiskStats() []DiskStat {
	mounts := partitionMounts()
	out := make([]DiskStat, 0, len(mounts))
	for _, mp := range mounts {
		u, err := mdisk.Usage(mp)
		if err != nil {
			continue
		}
		out = append(out, DiskStat{
			Mount:   mp,
			TotalMB: u.Total / 1024 / 1024,
			FreeMB:  u.Free / 1024 / 1024,
			UsedPct: u.UsedPercent,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}

func netTotals(stats []NetStat) (uint64, uint64, uint64, uint64) {
	var rx uint64
	var tx uint64
	var rxp uint64
	var txp uint64
	for _, s := range stats {
		rx += s.RxBytes
		tx += s.TxBytes
		rxp += s.RxPackets
		txp += s.TxPackets
	}
	return rx, tx, rxp, txp
}

func collectDiskIOTotals() (uint64, uint64) {
	c, err := mdisk.IOCounters()
	if err != nil {
		return 0, 0
	}
	var r uint64
	var w uint64
	for _, io := range c {
		r += io.ReadBytes
		w += io.WriteBytes
	}
	return r, w
}

// CollectQuick returns system CPU/memory usage plus bc's own runtime metrics.
// CPU usage is measured since the previous call, so the first sample may be 0.
func CollectQuick() QuickSnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	q := QuickSnapshot{
		Goroutines: runtime.NumGoroutine(),
		NumCPU:     runtime.NumCPU(),
		AllocMB:    ms.Alloc / 1024 / 1024,
	}
	if pct, err := mcpu.Percent(0, false); err == nil && len(pct) > 0 {
		q.CPUPercent = clampPct(pct[0])
	}
	if vm, err := mmem.VirtualMemory(); err == nil {
		q.MemUsedMB = vm.Used / 1024 / 1024
		q.MemTotalMB = vm.Total / 1024 / 1024
		q.MemUsedPct = clampPct(vm.UsedPercent)
	}
	return q
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
