package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFolderSize_MeasuresSelectedFolders(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "photos", "a.jpg"), strings.Repeat("x", 1500))
	writeFile(t, filepath.Join(root, "photos", "trip", "b.jpg"), strings.Repeat("y", 500))
	writeFile(t, filepath.Join(root, "notes.txt"), "n")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "photos")
	cmd := m.calcFolderSizes()
	msg := msgOf[dirSizeMsg](t, cmd)
	m.handleDirSize(msg)
	if s := m.dirSizes[filepath.Join(root, "photos")]; s.Bytes != 2000 || s.Files != 2 || s.Partial {
		t.Fatalf("size = %+v", s)
	}
	if !strings.Contains(m.status, "2 file(s)") {
		t.Fatalf("status = %q", m.status)
	}
	if !strings.Contains(m.selectedEntryMetaForPane(*m.active()), "size:2.0KB") {
		t.Fatalf("details line should show the folder size: %q", m.selectedEntryMetaForPane(*m.active()))
	}
}

func TestFolderSize_StopsAtDeadline(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a"), "x")
	s, _ := localDirSize(root, time.Now().Add(-time.Second))
	if !s.Partial {
		t.Fatal("a walk past its deadline reports a partial size")
	}
}
