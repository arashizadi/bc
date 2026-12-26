package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
)

// Benchmarks for the hot paths (RFC M4). Run: go test ./internal/app -bench . -benchmem

func benchTree(b *testing.B, n int) string {
	b.Helper()
	root := b.TempDir()
	for i := range n {
		p := filepath.Join(root, fmt.Sprintf("file-%05d.txt", i))
		if err := os.WriteFile(p, []byte("some searchable content line\nneedle here\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func BenchmarkReadDir5k(b *testing.B) {
	root := benchTree(b, 5000)
	for b.Loop() {
		if _, err := fs.ReadDir(root, false, fs.SortName, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkContentSearch1k(b *testing.B) {
	root := benchTree(b, 1000)
	for b.Loop() {
		if _, _, err := runSearch(root, "needle", searchOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderFrame(b *testing.B) {
	root := benchTree(b, 500)
	d := b.TempDir()
	m, err := newModel(cfgFor(d))
	if err != nil {
		b.Fatal(err)
	}
	m.panes[0].Path, m.panes[1].Path = root, root
	m.refreshAll()
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	for b.Loop() {
		_ = mm.View()
	}
}

// benchModel is a sized model on a folder of n files, like a typical session.
func benchModel(b *testing.B, n, w, h int) model {
	b.Helper()
	root := benchTree(b, n)
	m, err := newModel(cfgFor(b.TempDir()))
	if err != nil {
		b.Fatal(err)
	}
	m.panes[0].Path, m.panes[1].Path = root, root
	m.refreshAll()
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model)
}

func BenchmarkRenderPaneManager(b *testing.B) {
	m := benchModel(b, 200, 160, 50)
	m.openWindowManager()
	m.wmSection = wmSecTemplates
	for b.Loop() {
		_ = m.View()
	}
}

func BenchmarkRenderPaneManagerShort(b *testing.B) {
	m := benchModel(b, 200, 120, 28)
	m.openWindowManager()
	for b.Loop() {
		_ = m.View()
	}
}

func BenchmarkPaneManagerKey(b *testing.B) {
	m := benchModel(b, 200, 160, 50)
	m.openWindowManager()
	var mm tea.Model = m
	right := tea.KeyPressMsg{Code: tea.KeyRight}
	for b.Loop() {
		mm, _ = mm.Update(right)
		_ = mm.View()
	}
}

func BenchmarkRenderMonitor(b *testing.B) {
	m := benchModel(b, 200, 160, 50)
	m.openMonitorModal()
	for i := range 40 {
		m.monitorCPU = append(m.monitorCPU, float64(i%17)*5)
		m.monitorMem = append(m.monitorMem, float64(i%9)*10)
		m.monitorNetRxKB = append(m.monitorNetRxKB, float64(i*3%50))
		m.monitorNetTxKB = append(m.monitorNetTxKB, float64(i*7%40))
	}
	m.invalidateMonitorCache()
	m.rebuildMonitorCacheIfNeeded()
	for b.Loop() {
		_ = m.View()
	}
}

// BenchmarkMonitorRebuild is the work done on every monitor sample.
func BenchmarkMonitorRebuild(b *testing.B) {
	m := benchModel(b, 200, 160, 50)
	m.openMonitorModal()
	for i := range 40 {
		m.monitorCPU = append(m.monitorCPU, float64(i%17)*5)
		m.monitorMem = append(m.monitorMem, float64(i%9)*10)
	}
	for b.Loop() {
		m.invalidateMonitorCache()
		m.rebuildMonitorCacheIfNeeded()
	}
}

func BenchmarkRenderDialog(b *testing.B) {
	m := benchModel(b, 200, 160, 50)
	m.openConfirm("exit", "Are you sure you want to exit?", []string{"No", "Yes"}, 0)
	for b.Loop() {
		_ = m.View()
	}
}

// BenchmarkKeyPressRelease is one key stroke: press and release both reach Update/View.
func BenchmarkKeyPressRelease(b *testing.B) {
	m := benchModel(b, 500, 160, 50)
	var mm tea.Model = m
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	up := tea.KeyReleaseMsg{Code: tea.KeyDown}
	for b.Loop() {
		mm, _ = mm.Update(down)
		_ = mm.View()
		mm, _ = mm.Update(up)
		_ = mm.View()
	}
}

// BenchmarkRenderPaneManagerCold measures the Pane Manager without its render cache.
func BenchmarkRenderPaneManagerCold(b *testing.B) {
	m := benchModel(b, 200, 160, 50)
	m.openWindowManager()
	for b.Loop() {
		*m.rc = renderCache{}
		_ = m.View()
	}
}

// BenchmarkStartup is building the initial model (config, session, both panes).
func BenchmarkStartup(b *testing.B) {
	root := benchTree(b, 2000)
	cfg := cfgFor(b.TempDir())
	cfg.StartPaths = []string{root, root}
	for b.Loop() {
		if _, err := newModel(cfg); err != nil {
			b.Fatal(err)
		}
	}
}
