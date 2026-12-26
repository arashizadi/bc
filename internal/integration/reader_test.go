package integration

import (
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/config"
)

func TestReaders_DefaultsAndRules(t *testing.T) {
	rules := map[string]config.ReaderRule{
		"*":         {Terminal: []string{"less"}},
		".md":       {Preview: []string{"glow", "-"}},
		".txt":      {Command: []string{"notepad"}, Preview: []string{BuiltinReader}},
		"README.md": {Terminal: []string{EditorReader}},
	}
	tests := []struct {
		name                      string
		rules                     map[string]config.ReaderRule
		file                      string
		preview, terminal, window string
	}{
		{"markdown", nil, "a.md", "md-reader print --style {style} --width {width} -", "md-reader view {path}", ""},
		{"code is shown as source", nil, "a.go", "", "md-reader view --source {path}", ""},
		{"extension and star combine", rules, "a.MD", "glow -", "less", ""},
		{"exact name wins, the rest falls through", rules, "readme.md", "glow -", "", ""},
		{"own window", rules, "a.txt", "", "", "notepad"},
		{"star", rules, "Makefile", "", "less", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := PreviewReader(tt.rules, tt.file)
			term, win := ViewReaders(tt.rules, "/some/dir/"+tt.file)
			if got := strings.Join(p.Argv, " "); got != tt.preview {
				t.Errorf("preview %q, want %q", got, tt.preview)
			}
			if got := strings.Join(term.Argv, " "); got != tt.terminal {
				t.Errorf("terminal %q, want %q", got, tt.terminal)
			}
			if got := strings.Join(win.Argv, " "); got != tt.window {
				t.Errorf("window %q, want %q", got, tt.window)
			}
		})
	}
}
