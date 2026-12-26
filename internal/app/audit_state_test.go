package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/config"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/userdata"
)

func TestPreferences_ReducedMotionSurvivesARestart(t *testing.T) {
	cfg := cfgFor(t.TempDir())
	m, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m.reducedMotion = true
	m.saveUserData()
	again, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !again.reducedMotion {
		t.Fatal("reduced motion chosen in Preferences was lost on restart")
	}
}

func TestUserData_TwoWindowsKeepEachOthersBookmarks(t *testing.T) {
	cfg := cfgFor(t.TempDir())
	open := func() *model {
		m, err := newModel(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return &m
	}
	dir := t.TempDir()
	one, two := open(), open()
	pin := func(m *model, name string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		m.navigateTo(m.active(), p, true)
		m.toggleBookmark()
		return p
	}
	a := pin(one, "a")
	one.renderIcons = false
	one.saveUserData()
	b := pin(two, "b")
	two.saveSession() // the second window closes last

	st, _, err := userdata.Load(cfg.UserDataPath)
	if err != nil || !slices.Contains(st.Bookmarks, a) || !slices.Contains(st.Bookmarks, b) || st.RenderIcons {
		t.Fatalf("bookmarks %v, icons %v, err %v", st.Bookmarks, st.RenderIcons, err)
	}
	two.toggleBookmark() // unpin b
	one.saveSession()
	if st, _, _ = userdata.Load(cfg.UserDataPath); !slices.Equal(st.Bookmarks, []string{a}) {
		t.Fatalf("an unpinned folder came back: %v", st.Bookmarks)
	}
}

func TestUserData_DamagedFileIsReportedAndKept(t *testing.T) {
	cfg := cfgFor(t.TempDir())
	writeFile(t, cfg.UserDataPath, `{"bookmarks": ["/precious"`)
	m, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.status, "could not be read") {
		t.Fatalf("status = %q", m.status)
	}
	m.saveSession()
	if b, err := os.ReadFile(cfg.UserDataPath + ".damaged"); err != nil || !strings.Contains(string(b), "/precious") {
		t.Fatalf("what the damaged file held should be kept: %q %v", b, err)
	}
}

func TestConnections_AddedByHandAreKept(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.yaml")
	writeFile(t, file, "connections:\n  - name: old\n    type: ssh\n    host: old.example\n    user: me\n    port: 22\n")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	m, err := newModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	writeFile(t, file, string(b)+"  - name: hand\n    type: ssh\n    host: hand.example\n    user: me\n    port: 22\n")
	m.importDiscoveredConnection(remote.Profile{Name: "new", Type: "ssh", Host: "new.example", User: "me", Port: 22})

	now, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range now.Connections {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"old", "hand", "new"}) || len(m.cfg.Connections) != 3 {
		t.Fatalf("connections = %v", names)
	}
}

func TestConnections_AFailedSaveIsNotReportedAsDone(t *testing.T) {
	prev := saveConfigKeysFunc
	saveConfigKeysFunc = func(config.Config, ...string) error { return errors.New("disk full") }
	t.Cleanup(func() { saveConfigKeysFunc = prev })
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.importDiscoveredConnection(remote.Profile{Name: "new", Type: "ssh", Host: "new.example"})
	if !strings.Contains(m.status, "disk full") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestRipgrep_NamesThatAreNotUTF8(t *testing.T) {
	var msg rgMessage
	line := `{"type":"match","data":{"path":{"bytes":"L2NhZuk="},"lines":{"text":"hit\n"},"line_number":3,"submatches":[]}}`
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Data.Path.String() != "/caf\xe9" || msg.Data.Lines.String() != "hit\n" {
		t.Fatalf("path %q, line %q", msg.Data.Path, msg.Data.Lines)
	}
}

func TestMonitor_ProbesOnlyRealHosts(t *testing.T) {
	got := networkHosts([]remote.Profile{
		{Type: connDocker, Host: "web-1"}, {Type: "ssh", Host: "pi"}, {Type: connPod, Host: "api"}, {Type: connRclone, Host: "s3"},
	})
	if len(got) != 1 || got[0].Host != "pi" {
		t.Fatalf("hosts = %+v", got)
	}
}
