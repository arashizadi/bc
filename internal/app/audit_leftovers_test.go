package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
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

func TestPreview_ASlowFileDoesNotHoldUpTheUI(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "content")
	m := newTestModel(t, root, root)
	prev := previewBudget
	previewBudget = 0 // no time at all: the content always arrives later
	t.Cleanup(func() { previewBudget = prev })

	cmd := m.openFilePreview(filepath.Join(root, "a.txt"))
	if m.prompts.Active() {
		t.Skip("the file was read before the timer fired")
	}
	msg := msgOf[localPreviewMsg](t, cmd)
	m.applyLocalPreview(msg)
	if m.prompts.Kind != prompt.KindFilePreview || len(m.previewLines) != 1 || m.previewLines[0] != "content" {
		t.Fatalf("preview = %v %q", m.prompts.Kind, m.previewLines)
	}
	// The user has moved on: a late answer opens nothing.
	m.prompts.Close()
	m.applyLocalPreview(msg)
	if m.prompts.Active() {
		t.Fatal("an outdated preview opened")
	}
}

func TestAsText_ByteOrderMarks(t *testing.T) {
	for name, in := range map[string]string{
		"utf-8":    "\xef\xbb\xbfhé",
		"utf-16le": "\xff\xfeh\x00\xe9\x00",
		"utf-16be": "\xfe\xff\x00h\x00\xe9",
		"cut pair": "\xff\xfeh\x00\xe9\x00\x3d\xd8",
	} {
		if got, ok := asText([]byte(in)); !ok || string(got) != "hé" {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
	if _, ok := asText([]byte("\x00\x01\x02")); ok {
		t.Error("binary data is not text")
	}
}

func TestContain_APanicInADecoderIsAnError(t *testing.T) {
	f := func() (err error) {
		defer contain("test", func() { err = os.ErrInvalid })
		var s []int
		_ = s[len(s)]
		return nil
	}
	if f() == nil {
		t.Fatal("the panic should become an error")
	}
}

func TestAIAttachments_CutFilesSaySoAndTheLimitHolds(t *testing.T) {
	root := t.TempDir()
	var wide strings.Builder // UTF-16 text whose converted form is far below the limit
	wide.WriteString("\xff\xfe")
	for range aiAttachMaxFile {
		wide.WriteString("a\x00")
	}
	writeFile(t, filepath.Join(root, "wide.txt"), wide.String())
	// The read ends inside a character.
	writeFile(t, filepath.Join(root, "accents.txt"), strings.Repeat("a", aiAttachMaxFile)+"é and more")
	m := newTestModel(t, root, root)
	for _, n := range []string{"wide.txt", "accents.txt"} {
		m.aiAttach = []aiAttachment{{path: filepath.Join(root, n)}}
		atts, notes := m.buildAttachments()
		if len(atts) != 1 || !strings.HasSuffix(atts[0].Content, "(cut after 256 KB)") {
			t.Errorf("%s: a cut file must say so (%d attachments, notes %v)", n, len(atts), notes)
		}
	}
	m.aiAttach = nil
	for range 5 {
		m.aiAttach = append(m.aiAttach, aiAttachment{path: filepath.Join(root, "accents.txt")})
	}
	m.aiAttach = append(m.aiAttach, aiAttachment{path: root, isDir: true})
	atts, _ := m.buildAttachments()
	total := 0
	for _, a := range atts {
		total += len(a.Content)
	}
	if total > aiAttachMaxTotal {
		t.Fatalf("%d bytes sent, the limit is %d", total, aiAttachMaxTotal)
	}
}
