package app

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/ops"
)

func makeZip(t *testing.T, p string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	zw.Close()
	writeFile(t, p, buf.String())
}

func TestArchive_BrowsePreviewAndCopyOut(t *testing.T) {
	root, dst := t.TempDir(), t.TempDir()
	zp := filepath.Join(root, "bundle.zip")
	makeZip(t, zp, map[string]string{"readme.md": "# bundle", "src/main.go": "package main"})
	writeFile(t, filepath.Join(dst, "src", "keep.txt"), "mine")
	m := newTestModel(t, root, dst)
	cursorTo(t, &m, "bundle.zip")
	m.enter(false)
	if !isArcPath(m.active().Path) {
		t.Fatalf("Enter should open the archive, at %q", m.active().Path)
	}
	cursorTo(t, &m, "src")
	m.enter(false)
	cursorTo(t, &m, "main.go")
	m.enter(false)
	if !strings.Contains(strings.Join(m.previewLines, "\n"), "package main") {
		t.Fatalf("preview inside the archive: %v", m.previewLines)
	}
	m.prompts.Close()
	cursorTo(t, &m, "..")
	m.enter(false) // back to the archive's top
	cursorTo(t, &m, "src")
	m.stageTask(ops.TaskCopy) // F8 from inside the archive
	m.executeQueue()
	pumpJob(t, &m, nil)
	if b, err := os.ReadFile(filepath.Join(dst, "src", "main.go")); err != nil || string(b) != "package main" {
		t.Fatalf("copy out: %q %v (%s)", b, err, m.status)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "src", "keep.txt")); string(b) != "mine" {
		t.Fatal("copying out merges with the destination like any copy")
	}
	m.stageTask(ops.TaskMove)
	if !strings.Contains(m.status, "read-only") {
		t.Fatalf("moving out of an archive is refused: %q", m.status)
	}
	m.requestDelete(false)
	if !strings.Contains(m.status, "read-only") {
		t.Fatalf("archives are read-only: %q", m.status)
	}
}

func TestArchive_ExtractHereAndZip(t *testing.T) {
	root := t.TempDir()
	zp := filepath.Join(root, "photos.zip")
	makeZip(t, zp, map[string]string{"a.jpg": "A", "trip/b.jpg": "B"})
	writeFile(t, filepath.Join(root, "photos", "existing.txt"), "x") // the folder name is taken
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "photos.zip")
	m.extractHere()
	pumpJob(t, &m, nil)
	if b, err := os.ReadFile(filepath.Join(root, "photos (1)", "trip", "b.jpg")); err != nil || string(b) != "B" {
		t.Fatalf("extract: %q %v (%s)", b, err, m.status)
	}
	cursorTo(t, &m, "photos")
	m.compressSelection()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(root, "photos.zip")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "photos (1).zip")); err != nil {
		t.Fatalf("zip should not replace the existing photos.zip: %v (%s)", err, m.status)
	}
}

func TestArchive_TwoQueuedExtractsKeepBothResults(t *testing.T) {
	root := t.TempDir()
	makeZip(t, filepath.Join(root, "photos.zip"), map[string]string{"a.jpg": "A"})
	m := newTestModel(t, root, root)
	m.cfg.ParallelJobs = 1
	cursorTo(t, &m, "photos.zip")
	m.extractHere()
	m.extractHere() // before the first one has made its folder
	for len(m.jobs) > 0 || len(m.jobBacklog) > 0 {
		pumpJob(t, &m, nil)
	}
	for _, d := range []string{"photos", "photos (1)"} {
		if b, err := os.ReadFile(filepath.Join(root, d, "a.jpg")); err != nil || string(b) != "A" {
			t.Fatalf("%s: %q %v (%s)", d, b, err, m.status)
		}
	}
}

func TestArchive_ZipKeepsAFolderNameWithDots(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "my.project", "a.txt"), "a")
	writeFile(t, filepath.Join(root, ".env"), "x")
	m := newTestModel(t, root, root)
	m.cfg.ShowHidden = true
	m.refreshAll()
	for item, want := range map[string]string{"my.project": "my.project.zip", ".env": ".env.zip"} {
		cursorTo(t, &m, item)
		m.compressSelection()
		pumpJob(t, &m, nil)
		if _, err := os.Stat(filepath.Join(root, want)); err != nil {
			t.Errorf("%s: %v (%s)", item, err, m.status)
		}
	}
}
