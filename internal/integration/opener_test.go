package integration

import (
	"strings"
	"testing"
)

func TestEditorFrom_Table(t *testing.T) {
	tests := []struct {
		name     string
		fields   []string
		readOnly bool
		wantOK   bool
		wantArgs string
		wantTerm bool
	}{
		{"none", nil, false, false, "", false},
		{"vim ro", []string{"vim"}, true, true, "vim -R f.txt", true},
		{"nvim exe", []string{`C:\tools\nvim.exe`}, false, true, `C:\tools\nvim.exe f.txt`, true},
		{"nano ro", []string{"nano"}, true, true, "nano -v f.txt", true},
		{"code keeps args", []string{"code", "--wait"}, false, true, "code --wait f.txt", false},
		{"code ro unsupported", []string{"code"}, true, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ed, ok := editorFrom(tt.fields, "f.txt", tt.readOnly)
			if ok != tt.wantOK {
				t.Fatalf("ok=%v want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if got := strings.Join(ed.Cmd.Args, " "); got != tt.wantArgs {
				t.Fatalf("args=%q want %q", got, tt.wantArgs)
			}
			if ed.Terminal != tt.wantTerm {
				t.Fatalf("terminal=%v want %v", ed.Terminal, tt.wantTerm)
			}
		})
	}
}

func TestTerminalEditorCommand_DefaultsToVi(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code")
	if got := TerminalEditorCommand(); got != "vi" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("EDITOR", "nvim -u NONE")
	if got := TerminalEditorCommand(); got != "nvim -u NONE" {
		t.Fatalf("got %q", got)
	}
}
