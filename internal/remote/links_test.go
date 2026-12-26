package remote

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/remote/sshtest"
)

// skips collects what a transfer leaves out.
type skips struct {
	mu   sync.Mutex
	list []string
}

func (s *skips) add(item, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, path.Base(filepath.ToSlash(item))+": "+reason)
	slices.Sort(s.list)
}

func testClient(t *testing.T) (*Client, context.Context) {
	t.Helper()
	isolate(t)
	host, port := sshtest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	var asked atomic.Int32
	c, err := Dial(ctx, Profile{Host: host, Port: port, User: "bc"}, testPrompter(&asked))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, ctx
}

func (c *Client) put(t *testing.T, p, content string) {
	t.Helper()
	if err := c.sftp.MkdirAll(path.Dir(p)); err != nil {
		t.Fatal(err)
	}
	f, err := c.sftp.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDownload_LeavesOutWhatCannotBeStoredHere(t *testing.T) {
	c, ctx := testClient(t)
	c.put(t, "/src/ok.txt", "ok")
	c.put(t, "/src/sub/deep.txt", "deep")
	if err := c.sftp.Symlink("/src", "/src/sub/back"); err != nil {
		t.Fatal(err)
	}
	if err := c.sftp.Symlink("/nowhere", "/src/broken"); err != nil {
		t.Fatal(err)
	}
	want := []string{"back: " + SkipLoop, "broken: " + SkipDangling}
	if !LocalName("ok.txt:stream") { // Windows (this test server turns "\" into "/" there)
		c.put(t, "/src/ok.txt:stream", "hidden")
		want = append(want, "ok.txt:stream: "+SkipBadName)
	}
	slices.Sort(want)
	dst := filepath.Join(t.TempDir(), "a", "dst")
	var s skips
	if err := c.Download(Transfer{Ctx: ctx, Skipped: s.add, Sync: true}, "/src", dst); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.list, want) {
		t.Fatalf("skipped:\n got  %q\n want %q", s.list, want)
	}
	for f, content := range map[string]string{"ok.txt": "ok", "sub/deep.txt": "deep"} {
		if b, err := os.ReadFile(filepath.Join(dst, f)); err != nil || string(b) != content {
			t.Errorf("%s: %q %v", f, b, err)
		}
	}
}

func TestLocalName(t *testing.T) {
	for name, want := range map[string][2]bool{ // on Windows, elsewhere
		"a.txt": {true, true}, ".bashrc": {true, true}, "": {false, false}, "..": {false, false}, "a/b": {false, false},
		`a\b`: {false, true}, `..\..\evil.exe`: {false, true}, "a:b": {false, true}, "dot.": {false, true}, "space ": {false, true}, "tab\t": {false, true}, "q?": {false, true},
	} {
		if got := localName(name, true); got != want[0] {
			t.Errorf("%q on Windows: %v", name, got)
		}
		if got := localName(name, false); got != want[1] {
			t.Errorf("%q elsewhere: %v", name, got)
		}
	}
}

func TestRemoveDir_OnlyWhenEmpty(t *testing.T) {
	c, ctx := testClient(t)
	c.put(t, "/d/f", "x")
	if err := c.RemoveDir(ctx, "/d"); err == nil {
		t.Skip("this test server removes folders that are not empty")
	}
	if ok, _ := c.Exists(ctx, "/d/f"); !ok {
		t.Fatal("content lost")
	}
}

func TestLoops(t *testing.T) {
	chain := []string{"/a/b", "/c/d"}
	for target, want := range map[string]bool{"/a": true, "/a/b": true, "/a/b/x": false, "/c": true, "/": true, "/ab": false} {
		if got := loops(target, chain, remoteWithin); got != want {
			t.Errorf("loops(%q) = %v", target, got)
		}
	}
	if !strings.Contains(SkipLoop, "link") {
		t.Fatal("reason")
	}
}
