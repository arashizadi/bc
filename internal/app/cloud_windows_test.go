//go:build windows

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func markOffline(t *testing.T, path string) {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(path)
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, a|windows.FILE_ATTRIBUTE_OFFLINE); err != nil {
		t.Skipf("cannot set the offline attribute: %v", err)
	}
}

func TestCloudOnly_InfoPaneAndSearchDoNotReadIt(t *testing.T) {
	root := t.TempDir()
	cloud := filepath.Join(root, "report.txt")
	writeFile(t, cloud, "needle inside a cloud file")
	writeFile(t, filepath.Join(root, "local.txt"), "needle here")
	markOffline(t, cloud)

	m := newTestModel(t, root, root)
	cursorTo(t, &m, "report.txt")
	e := m.active().Entries[m.active().Cursor]
	if !e.CloudOnly {
		t.Fatal("entry should be marked online-only")
	}
	v := localInfoView(e, true, false)
	if len(v.Body) != 0 || !strings.Contains(v.Note, "Online-only") {
		t.Fatalf("info pane must not read an online-only file: %+v", v)
	}
	msg := searchAsyncCmd(1, root, "needle", searchOptions{})().(searchResultsMsg)
	if len(msg.Results) != 1 || !strings.HasSuffix(msg.Results[0].Path, "local.txt") || msg.CloudSkipped != 1 {
		t.Fatalf("search should skip the online-only file: %+v", msg)
	}
	if _, err := os.Stat(cloud); err != nil {
		t.Fatal(err)
	}
}
