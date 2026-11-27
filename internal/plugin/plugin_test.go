package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "b-json", ManifestName), `
name: json
description: JSON tools
commands:
  - name: Pretty print
    key: alt+p
    run: [jq, ., "{path}"]
previewers:
  - match: ["*.json", "*.JSONL"]
    run: [jq, -C, ., "{path}"]
hooks:
  - on: [copy, move]
    run: ["{plugin}/after.sh", "{paths}"]
`)
	write(t, filepath.Join(dir, "a-broken", ManifestName), "name: broken\ncomands: []\n")
	write(t, filepath.Join(dir, "c-bad-hook", ManifestName), "hooks:\n  - on: [explode]\n    run: [x]\n")
	write(t, filepath.Join(dir, "d-off", ManifestName), "name: off\n")
	write(t, filepath.Join(dir, "e-dup", ManifestName), "name: json\n")
	write(t, filepath.Join(dir, "not-a-plugin", "readme.txt"), "x")
	write(t, filepath.Join(dir, "f-unnamed", ManifestName), "description: uses its folder name\n")

	got, errs := LoadAll(dir, []string{"off"})
	if len(got) != 2 || got[0].Name != "json" || got[1].Name != "f-unnamed" {
		t.Fatalf("loaded %+v", got)
	}
	if got[0].Dir != filepath.Join(dir, "b-json") {
		t.Fatalf("dir %q", got[0].Dir)
	}
	joined := ""
	for _, e := range errs {
		joined += e.Error() + "\n"
	}
	for _, want := range []string{"a-broken", "comands", "c-bad-hook", "explode", "e-dup"} {
		if !strings.Contains(joined, want) {
			t.Errorf("errors should mention %q:\n%s", want, joined)
		}
	}
	p := got[0].Previewers[0]
	if !p.Matches("/x/Data.JSON") || !p.Matches("a.jsonl") || p.Matches("a.json.bak") {
		t.Fatal("previewer patterns match base names without case")
	}
	h := got[0].Hooks[0]
	if !h.Fires("move") || h.Fires("delete") || !(Hook{On: []string{"*"}}).Fires("zip") {
		t.Fatal("hooks fire for their events")
	}
	if missing, errs := LoadAll(filepath.Join(dir, "nope"), nil); missing != nil || errs != nil {
		t.Fatal("no plugins folder is not an error")
	}
}

func TestParseRejectsIncompleteEntries(t *testing.T) {
	for _, src := range []string{
		"commands:\n  - name: x\n",
		"previewers:\n  - run: [cat]\n",
		"previewers:\n  - match: ['[']\n    run: [cat]\n",
		"hooks:\n  - run: [x]\n",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestTimeoutOr(t *testing.T) {
	if TimeoutOr("", time.Second) != time.Second || TimeoutOr("5s", time.Second) != 5*time.Second || TimeoutOr("-1s", time.Second) != time.Second {
		t.Fatal("TimeoutOr")
	}
}
