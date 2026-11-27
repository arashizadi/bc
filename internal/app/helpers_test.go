package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestAppHelpers_Table(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "boolText",
			run: func(t *testing.T) {
				if boolText(true) != "true" || boolText(false) != "false" {
					t.Fatal("boolText mismatch")
				}
			},
		},
		{
			name: "humanSize",
			run: func(t *testing.T) {
				cases := []struct {
					in   int64
					want string
				}{{1, "1B"}, {1024, "1.0KB"}}
				for _, c := range cases {
					if got := humanSize(c.in); got != c.want {
						t.Fatalf("humanSize(%d) got %q want %q", c.in, got, c.want)
					}
				}
			},
		},
		{
			name: "iconForEntry",
			run: func(t *testing.T) {
				cases := []struct {
					name string
					dir  bool
					want string
				}{
					{"folder", true, "📁"},
					{"a.go", false, "🐹"},
					{"main.RS", false, "🦀"},
					{"movie.mkv", false, "🎬"},
					{"track.FLAC", false, "🎵"},
					{"archive.tgz", false, "📦"},
					{"Dockerfile", false, "🐳"},
					{"package.json", false, "📦"},
					{"x.unknown", false, "📄"},
				}
				for _, c := range cases {
					if got := iconForEntry(c.name, c.dir); got != c.want {
						t.Fatalf("iconForEntry(%q,%t) got %q want %q", c.name, c.dir, got, c.want)
					}
				}
			},
		},
		{
			name: "shiftLikeInput",
			run: func(t *testing.T) {
				if !isShiftLikeInput(textKey("A")) {
					t.Fatal("expected shift-like for uppercase")
				}
				if isShiftLikeInput(textKey("a")) {
					t.Fatal("did not expect shift-like for lowercase")
				}
			},
		},
		{
			name: "overlayCentered no panic",
			run: func(t *testing.T) {
				bg := "line1\nline2"
				fg := "modal"
				out := overlayCentered(bg, fg)
				if out == "" {
					t.Fatal("expected overlay output")
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}

func TestTemplates_AllReferencedKeysDefined(t *testing.T) {
	en := templateByLang["en"]
	if en == nil {
		t.Fatal("english templates not loaded")
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	keyRe := regexp.MustCompile(`(?:uiText|renderUI)\("([a-z0-9_]+)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range keyRe.FindAllStringSubmatch(string(src), -1) {
			if en.Lookup(m[1]) == nil {
				t.Errorf("%s references undefined template %q", f, m[1])
			}
		}
	}
}

func TestMapKey_TabAndUtilityShortcuts(t *testing.T) {
	ctrl := func(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl} }
	cases := []struct {
		key  tea.KeyPressMsg
		want KeyAction
	}{
		{ctrl(tea.KeyPgDown), ActionNextTab},
		{ctrl(tea.KeyPgUp), ActionPrevTab},
		{ctrl('u'), ActionToggleUtility},
		{ctrl(tea.KeyRight), ActionNextUtilityTab},
		{ctrl(tea.KeyLeft), ActionPrevUtilityTab},
		{ctrl('x'), ActionCancelOperation},
		{ctrl('p'), ActionTogglePause},
		{tea.KeyPressMsg{Code: tea.KeyF11}, ActionWindowManager},
		{tea.KeyPressMsg{Code: tea.KeyF11, Mod: tea.ModShift}, ActionTabManagerPrompt},
		{tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, ActionToggleLocalSelection},
		{tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModShift}, ActionToggleGlobalSelection},
		{tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModNumLock}, ActionEnter},
	}
	for _, tc := range cases {
		if got := mapKey(tc.key); got != tc.want {
			t.Errorf("%q -> %v, want %v", tc.key.String(), got, tc.want)
		}
	}
}

// msgOf runs cmd (unwrapping batches) and returns the first message of type T. Batched
// commands run concurrently, so a slow timer next to the wanted command does not delay it.
func msgOf[T tea.Msg](t *testing.T, cmd tea.Cmd) T {
	t.Helper()
	var zero T
	if cmd == nil {
		t.Fatalf("no command, want %T", zero)
	}
	found := make(chan T, 1)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, sub := range msg {
				go run(sub)
			}
		case T:
			select {
			case found <- msg:
			default:
			}
		}
	}
	go run(cmd)
	select {
	case msg := <-found:
		return msg
	case <-time.After(30 * time.Second):
		t.Fatalf("no %T produced", zero)
	}
	return zero
}
