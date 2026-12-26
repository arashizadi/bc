package app

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
)

const (
	hostileOSC8  = "\x1b]8;;https://evil.example/\x07looks-safe.txt\x1b]8;;\x07"
	hostileOSC52 = "\x1b]52;c;cm0gLXJmIH4=\x07"
	hostileTitle = "\x1b]0;pwned\x07"
	hostileClear = "\x1b[2J\x1b[H"
	hostileBidi  = "invoice\u202Etxt.exe"
	hostileC1    = "a\u009b31mb"
	hostileUTF   = "x\xffy"
)

func TestSafeName_NeutralizesControls(t *testing.T) {
	for _, in := range []string{hostileOSC8, hostileOSC52, hostileTitle, hostileClear, hostileBidi, hostileC1, hostileUTF, "tab\there", "nl\nhere"} {
		out := safeName(in)
		if strings.ContainsAny(out, "\x1b\x07\n\t\u009b\u202E") || strings.Contains(out, "\xff") {
			t.Errorf("safeName(%q) = %q still holds control characters", in, out)
		}
	}
	if got := safeName("plain name (1).txt"); got != "plain name (1).txt" {
		t.Fatalf("clean names must be unchanged, got %q", got)
	}
	if got := safeLine("a\tb"); got != "a    b" {
		t.Fatalf("safeLine should expand tabs, got %q", got)
	}
}

func TestSafeName_CleanTextDoesNotAllocate(t *testing.T) {
	s := `C:\Users\me\Documents\report — final ✓.docx`
	if n := testing.AllocsPerRun(100, func() { _ = safeName(s) }); n != 0 {
		t.Fatalf("clean text allocated %.0f times", n)
	}
}

func TestKeepSGR_KeepsColorsDropsEverythingElse(t *testing.T) {
	in := "\x1b[38;2;10;20;30m▀\x1b[0m" + hostileOSC8 + hostileClear + hostileOSC52 + "\x1b[1;31mred\x1b[m"
	got := keepSGR(in)
	want := "\x1b[38;2;10;20;30m▀\x1b[0m" + "looks-safe.txt" + "\x1b[1;31mred\x1b[m"
	if got != want {
		t.Fatalf("keepSGR:\n got  %q\n want %q", got, want)
	}
}

// renderedView returns the full frame a terminal would receive.
func renderedView(t *testing.T, m model) string {
	t.Helper()
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	return mm.(model).View().Content
}

func assertInert(t *testing.T, frame string) {
	t.Helper()
	for _, bad := range []string{"\x1b]8;", "\x1b]52;", "\x1b]0;", "\x1b[2J", "\u202E", "\x07"} {
		if strings.Contains(frame, bad) {
			t.Fatalf("frame contains %q", bad)
		}
	}
}

func TestView_HostileNamesAndErrorsAreInert(t *testing.T) {
	root := t.TempDir()
	m := newTestModel(t, root, root)
	p := &m.panes[0]
	for _, n := range []string{hostileOSC8, hostileBidi, hostileClear} {
		p.Entries = append(p.Entries, fs.Entry{Name: n, Path: filepath.Join(root, "x"+n)})
	}
	p.Error = "listing failed: " + hostileOSC52
	m.status = "deleted " + hostileTitle
	assertInert(t, renderedView(t, m))
}

func TestPreview_HostileContentIsInert(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "evil.txt"), "line one\n"+hostileOSC8+"\n"+hostileOSC52+hostileTitle+hostileClear+"\nend\n")
	m := newTestModel(t, root, root)
	cursorTo(t, &m, "evil.txt")
	m.openFilePreview(filepath.Join(root, "evil.txt"))
	frame := renderedView(t, m)
	assertInert(t, frame)
	if !strings.Contains(frame, "looks-safe.txt") {
		t.Fatal("the visible text should still be shown")
	}
}

func TestDialog_HostileTitleIsInert(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.openConfirm("delete", "Delete these items?\n  "+hostileOSC8+"\n  "+hostileBidi, []string{"No", "Delete " + hostileClear}, 0)
	assertInert(t, renderedView(t, m))
}

func TestCompactSGR_DropsEmptyStyling(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", "plain"},
		{"\x1b[1m\x1b[m", ""},
		{"\x1b[31m \x1b[m\x1b[31m\x1b[m", "\x1b[31m \x1b[m"},
		{"\x1b[31ma\x1b[m\x1b[32m\x1b[m\x1b[33mb\x1b[m\x1b[34m", "\x1b[31ma\x1b[m\x1b[33mb\x1b[m"},
		{"a\x1b[0m\x1b[0mb", "ab"},
	} {
		if got := compactSGR(tc.in); got != tc.want {
			t.Errorf("compactSGR(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
