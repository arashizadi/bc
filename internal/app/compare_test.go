package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/prompt"
)

func touch(t *testing.T, p, content string, mod time.Time) {
	t.Helper()
	writeFile(t, p, content)
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestCompareAndSync(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Second)
	touch(t, filepath.Join(a, "only-a.txt"), "a", now)
	touch(t, filepath.Join(a, "newer.txt"), "new", now)
	touch(t, filepath.Join(b, "newer.txt"), "old", now.Add(-time.Hour))
	touch(t, filepath.Join(a, "same.txt"), "s", now)
	touch(t, filepath.Join(b, "same.txt"), "s", now)
	touch(t, filepath.Join(b, "only-b.txt"), "b", now)
	touch(t, filepath.Join(b, "keep-newer.txt"), "b-new", now)
	touch(t, filepath.Join(a, "keep-newer.txt"), "a-old", now.Add(-time.Hour))
	touch(t, filepath.Join(a, "dir", "inner.txt"), "i", now)
	touch(t, filepath.Join(b, "dir", "other.txt"), "o", now)
	m := newTestModel(t, a, b)
	m.activePane = 0
	m.compareFolders()
	sel := func(p pane) []string {
		var out []string
		for k := range p.LocalSelection {
			out = append(out, filepath.Base(k))
		}
		return out
	}
	selA, selB := strings.Join(sel(m.panes[0]), ","), strings.Join(sel(m.panes[1]), ",")
	for _, want := range []string{"only-a.txt", "newer.txt"} {
		if !strings.Contains(selA, want) {
			t.Fatalf("left selection %q misses %s", selA, want)
		}
	}
	if strings.Contains(selA, "same.txt") || !strings.Contains(selB, "only-b.txt") || !strings.Contains(selB, "keep-newer.txt") {
		t.Fatalf("selections: left %q right %q", selA, selB)
	}
	if !strings.Contains(m.status, "1 only here, 1 newer") {
		t.Fatalf("status = %q", m.status)
	}

	m.requestSync()
	if m.prompts.Kind != prompt.KindSync {
		t.Fatal("sync asks first")
	}
	m.submitSync(1)
	pumpJob(t, &m, nil)
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	if read(filepath.Join(b, "only-a.txt")) != "a" || read(filepath.Join(b, "newer.txt")) != "new" {
		t.Fatalf("missing and newer files should be copied (%s)", m.status)
	}
	if read(filepath.Join(b, "keep-newer.txt")) != "b-new" || read(filepath.Join(b, "only-b.txt")) != "b" {
		t.Fatal("newer files and extra files on the target are kept")
	}
	if read(filepath.Join(b, "dir", "inner.txt")) != "i" || read(filepath.Join(b, "dir", "other.txt")) != "o" {
		t.Fatal("subfolders merge")
	}
}
