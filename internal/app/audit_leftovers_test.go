package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arash/bc/internal/fs"
	"github.com/arash/bc/internal/ops"
)

func TestProtected_AFolderAroundAProtectedOneIsProtectedToo(t *testing.T) {
	m, dir := protectedFixture(t)
	if r := m.protectedReason(filepath.Dir(dir)); !strings.Contains(r, dir) {
		t.Fatalf("deleting the parent deletes the protected folder; reason = %q", r)
	}
	if r := m.protectedReason(filepath.Join(filepath.Dir(dir), "other")); r != "" {
		t.Fatalf("a neighbour is not protected: %q", r)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if r := m.protectedReason(filepath.Dir(dir)); r != "" {
		t.Fatalf("a protected folder that does not exist protects nothing around it: %q", r)
	}
}

func TestUserCommand_RedrawnAndEndlessLinesStaySmall(t *testing.T) {
	r := &userCmdRun{}
	for range 5000 {
		_, _ = r.Write([]byte("downloading 10%\rdownloading 20%\r"))
	}
	if len(r.partial) > 100 {
		t.Fatalf("a progress line grew to %d bytes", len(r.partial))
	}
	_, _ = r.Write([]byte("done\r"))
	_, _ = r.Write([]byte("\nnext\r\n"))
	if got := strings.Join(r.snapshot(), "|"); got != "done|next" {
		t.Fatalf("output = %q", got)
	}
	chunk := []byte(strings.Repeat("x", 4096))
	for range 100 {
		_, _ = r.Write(chunk)
	}
	if len(r.partial) > cmdMaxLine {
		t.Fatalf("a line without an end grew to %d bytes", len(r.partial))
	}
}

func TestFolderSize_ForgottenWhenItsContentChanges(t *testing.T) {
	root := t.TempDir()
	in, near := filepath.Join(root, "in"), filepath.Join(root, "near")
	writeFile(t, filepath.Join(in, "sub", "a"), "a")
	writeFile(t, filepath.Join(near, "b"), "b")
	m := newTestModel(t, root, root)
	size := func() { m.dirSizes = map[string]dirSize{root: {Bytes: 9}, in: {Bytes: 9}, near: {Bytes: 9}} }

	size()
	m.startJob("copy", []ops.Task{{Type: ops.TaskCopy, Sources: []string{filepath.Join(near, "b")}, Target: in}})
	pumpJob(t, &m, nil)
	if _, ok := m.dirSizes[in]; ok {
		t.Fatal("the size of a folder that received a file is out of date")
	}
	if _, ok := m.dirSizes[near]; !ok {
		t.Fatal("a folder that was only read keeps its size")
	}
	size()
	m.handleDirChanged(filepath.Join(in, "sub"))
	if _, ok := m.dirSizes[in]; ok || len(m.dirSizes) != 1 {
		t.Fatalf("sizes after a change inside: %v", m.dirSizes)
	}
}

func TestInfoPane_HostileNamesAreInert(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	m.panes[1].Mode = paneModeInfo
	m.infoCache = infoView{
		Path: "x", Title: hostileOSC8, Note: "error: " + hostileOSC52,
		Meta: [][2]string{{"Target", hostileTitle + hostileClear + hostileBidi}},
	}
	m.panes[0].Entries = []fs.Entry{{Name: hostileOSC8, Path: "x"}}
	m.panes[0].Cursor = 0
	m.width, m.height = 160, 30
	assertInert(t, m.renderPanes())
}

func TestCopyPath_ArchiveItemsAreReadable(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	zip := filepath.Join(root, "a.zip")
	if got := m.clipboardForm(arcPath(zip, "docs/b.txt"), true); got != "b.txt" {
		t.Fatalf("name = %q", got)
	}
	if got := m.clipboardForm(arcPath(zip, "docs/b.txt"), false); strings.Contains(got, arcScheme) || !strings.Contains(got, "docs/b.txt") {
		t.Fatalf("path = %q", got)
	}
}

func TestAIChat_ErrorIsShownOnce(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.AI.Provider = ""
	for range 3 {
		m.openAIChat()
		m.prompts.Close()
	}
	if len(m.aiLog) != 1 {
		t.Fatalf("opening the chat again repeats the error: %d lines", len(m.aiLog))
	}
}
