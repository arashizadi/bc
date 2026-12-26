package app

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/charmbracelet/x/ansi"
)

var updateGolden = flag.Bool("update", false, "rewrite golden view snapshots in testdata/")

var paddingRun = regexp.MustCompile(`[ ─━═]{2,}`)

// normalizeView strips styling and machine-specific details (temp root, padding widths)
// so snapshots compare structure and text rather than exact column counts.
func normalizeView(view, root string) string {
	s := ansi.Strip(view)
	// Panes show the root as a breadcrumb ("C: › Users › …"); normalize that form too.
	var labels []string
	for _, c := range (model{}).breadcrumbs(root) {
		labels = append(labels, c.label)
	}
	s = strings.ReplaceAll(s, strings.Join(labels, crumbSep), "<ROOT>")
	s = strings.ReplaceAll(s, root, "<ROOT>")
	s = strings.ReplaceAll(s, filepath.ToSlash(root), "<ROOT>")
	s = strings.ReplaceAll(s, `\`, "/")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(paddingRun.ReplaceAllString(l, " "), " ")
	}
	return strings.Join(lines, "\n") + "\n"
}

func goldenFixture(t *testing.T) (model, string) {
	t.Helper()
	prevLocal := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = prevLocal })
	// A fixed root keeps the rendered path identical between runs (it is normalized to <ROOT>).
	root := filepath.Join(os.TempDir(), "bc-golden")
	_ = os.RemoveAll(root)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, f := range []string{"docs/readme.md", "src/main.go", "notes.txt", "photo.png"} {
		p := filepath.Join(root, f)
		writeFile(t, p, "content")
		_ = os.Chtimes(p, stamp, stamp)
	}
	for _, d := range []string{"docs", "src"} {
		_ = os.Chtimes(filepath.Join(root, d), stamp, stamp)
	}
	m := newTestModel(t, root, filepath.Join(root, "src"))
	m.showMonitorBar = false
	m.status = "Ready"
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 200, Height: 24})
	return mm.(model), root
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run: go test ./internal/app -run Golden -update): %v", path, err)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != got {
		t.Errorf("view %s changed; run with -update if intended.\n--- got ---\n%s", name, got)
	}
}

func TestGolden_Views(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*testing.T, *model)
	}{
		{"main", func(*testing.T, *model) {}},
		{"delete_confirm", func(t *testing.T, m *model) {
			cursorTo(t, m, "notes.txt")
			m.requestDelete(false)
		}},
		{"rename_prompt", func(t *testing.T, m *model) {
			cursorTo(t, m, "notes.txt")
			m.beginRename()
		}},
		{"conflict_prompt", func(t *testing.T, m *model) {
			newer := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local)
			m.openConfirm("conflict", conflictTitle(ops.Conflict{Src: "/src/notes.txt", Dst: "/dst/notes.txt",
				SrcSize: 2048, DstSize: 1024, SrcTime: newer, DstTime: newer.Add(-48 * time.Hour)}), conflictOptions(), 0)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, root := goldenFixture(t)
			tc.setup(t, &m)
			checkGolden(t, tc.name, normalizeView(m.View().Content, root))
		})
	}
}
