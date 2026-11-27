package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arash/bc/internal/prompt"
)

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

func TestBulkRename_TemplateWithPreview(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"IMG_0003.jpg", "IMG_0001.jpg", "notes.txt"} {
		writeFile(t, filepath.Join(root, n), n)
	}
	m := newTestModel(t, root, root)
	selectAll(&m, "IMG_0001.jpg", "IMG_0003.jpg")
	m.openBulkRename()
	if m.prompts.Kind != prompt.KindBulkRename {
		t.Fatalf("kind = %q", m.prompts.Kind)
	}
	m.prompts.Input = "Holiday-{n:2}{ext}"
	m.refreshBulkPreview()
	if !strings.Contains(m.prompts.Title, "IMG_0001.jpg  →  Holiday-01.jpg") {
		t.Fatalf("preview:\n%s", m.prompts.Title)
	}
	m.submitPrompt()
	if got := strings.Join(dirNames(t, root), ","); got != "Holiday-01.jpg,Holiday-02.jpg,notes.txt" {
		t.Fatalf("names = %s (%s)", got, m.status)
	}
	m.undoLast()
	if got := strings.Join(dirNames(t, root), ","); got != "IMG_0001.jpg,IMG_0003.jpg,notes.txt" {
		t.Fatalf("undo = %s", got)
	}
}

func TestBulkRename_SedSwapsAndRefusesConflicts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "A")
	writeFile(t, filepath.Join(root, "b.txt"), "B")
	writeFile(t, filepath.Join(root, "c.txt"), "C")
	items := []string{filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")}
	m := newTestModel(t, root, root)
	// a <-> b: a swap needs temporary names.
	pairs := checkPlan(items, func(i int) (string, error) { return []string{"b.txt", "a.txt"}[i], nil })
	if err := m.applyRename(pairs); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "B" {
		t.Fatal("swap failed")
	}
	pairs, err := planRename(items, "s/[ab]/c/")
	if err != nil || pairs[0].err == "" {
		t.Fatalf("c.txt is taken by an item outside the rename: %+v %v", pairs, err)
	}
	if err := m.applyRename(pairs); err == nil {
		t.Fatal("a plan with problems must not run")
	}
	pairs, _ = planRename(items, `s/(.)\.TXT/$1-x.txt/i`)
	if filepath.Base(pairs[0].to) != "a-x.txt" || pairs[0].err != "" {
		t.Fatalf("sed with groups and the i flag: %+v", pairs[0])
	}
	pairs, _ = planRename(items, "same.txt")
	if pairs[1].err == "" {
		t.Fatal("two items cannot get the same name")
	}
	pairs, _ = planRename(items, "bad:name")
	if localNamesAreWindows() && pairs[0].err == "" {
		t.Fatal("invalid names are flagged before anything runs")
	}
}
