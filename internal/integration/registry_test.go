package integration

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arashizadi/bc/internal/config"
)

func goBinary(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	return "go"
}

func TestResolveOpener_Table(t *testing.T) {
	gobin := goBinary(t)
	rules := map[string]config.OpenerRule{
		".go":      {Terminal: []string{gobin, "vet", "{path}"}},
		"Makefile": {Command: []string{gobin, "version"}},
		".mp4":     {Terminal: []string{"definitely-not-installed-bc"}, FallbackOS: true},
		".bin":     {Terminal: []string{"definitely-not-installed-bc"}},
		"*":        {},
	}
	tests := []struct {
		name     string
		path     string
		wantCmd  bool
		wantTerm bool
		wantRule string
		wantErr  error
	}{
		{"extension terminal", filepath.Join("x", "main.GO"), true, true, ".go", nil},
		{"exact name", filepath.Join("x", "makefile"), true, false, "Makefile", nil},
		{"missing tool falls back to OS", "a.mp4", false, false, ".mp4", nil},
		{"missing tool without fallback", "a.bin", false, false, ".bin", ErrToolMissing},
		{"wildcard means OS default", "a.txt", false, false, "*", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := ResolveOpener(rules, tt.path)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if (plan.Cmd != nil) != tt.wantCmd || plan.Terminal != tt.wantTerm || plan.Rule != tt.wantRule {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
	plan, _ := ResolveOpener(rules, "main.go")
	if got := plan.Cmd.Args[1:]; !slices.Equal(got, []string{"vet", "main.go"}) {
		t.Fatalf("placeholder not expanded: %v", got)
	}
}

func TestExpandArgs(t *testing.T) {
	vars := map[string][]string{"path": {"a b.txt"}, "paths": {"x", "y"}, "dir": {"/d"}}
	if got := ExpandArgs([]string{"-C", "{dir}", "add", "{paths}"}, vars, false); !slices.Equal(got, []string{"-C", "/d", "add", "x", "y"}) {
		t.Fatalf("got %v", got)
	}
	if got := ExpandArgs([]string{"--file={path}"}, vars, true); !slices.Equal(got, []string{"--file=a b.txt"}) {
		t.Fatalf("got %v", got)
	}
	if got := ExpandArgs([]string{"-R"}, vars, true); !slices.Equal(got, []string{"-R", "a b.txt"}) {
		t.Fatalf("path should be appended: %v", got)
	}
}
