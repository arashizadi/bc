package app

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/remote"
	"github.com/arash/bc/internal/remote/sshtest"
)

// remoteFixture connects a test model to an in-memory SFTP server and returns the pooled
// client, so tests can seed and inspect the remote side directly.
func remoteFixture(t *testing.T) (*model, remote.Profile, *remote.Client) {
	t.Helper()
	host, port := sshtest.Start(t)
	remote.UseAgent = false
	t.Cleanup(func() { remote.UseAgent = true })
	kh := filepath.Join(t.TempDir(), "known_hosts")
	prev := remote.KnownHostsPath
	remote.KnownHostsPath = func() string { return kh }
	t.Cleanup(func() { remote.KnownHostsPath = prev })
	local := t.TempDir()
	m := newTestModel(t, local, local)
	prof := remote.Profile{Name: "test", Type: "ssh", Host: host, Port: port, User: "bc", Backend: "native"}
	m.cfg.Connections = []remote.Profile{prof}
	ask := func(_ context.Context, q remote.Question) (string, error) {
		if q.Kind == remote.AskHostKey {
			return "yes", nil
		}
		return sshtest.Password, nil
	}
	c, err := m.remotePool.Get(context.Background(), connectionKey(prof), prof, ask)
	if err != nil {
		t.Fatal(err)
	}
	return &m, prof, c
}

func putRemote(t *testing.T, c *remote.Client, rp, content string) {
	t.Helper()
	tmp := filepath.Join(t.TempDir(), "f")
	writeFile(t, tmp, content)
	if err := c.Create(context.Background(), path.Dir(rp), true); err != nil {
		t.Fatal(err)
	}
	if err := c.Upload(remote.Transfer{}, tmp, rp); err != nil {
		t.Fatal(err)
	}
}

// remoteTree lists files under rp as "rel=content", sorted.
func remoteTree(t *testing.T, c *remote.Client, rp string) []string {
	t.Helper()
	var out []string
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		_, entries, err := c.List(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			r := path.Join(rel, e.Name)
			if e.IsDir {
				walk(e.Path, r)
				continue
			}
			b, err := c.ReadHead(context.Background(), e.Path, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, r+"="+string(b))
		}
	}
	walk(rp, "")
	slices.Sort(out)
	return out
}

func localTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel)+"="+string(b))
		return nil
	})
	slices.Sort(out)
	return out
}

func TestRemoteMerge_UploadOverwriteKeepsRemoteOnlyFiles(t *testing.T) {
	m, prof, c := remoteFixture(t)
	src := filepath.Join(t.TempDir(), "photos")
	writeFile(t, filepath.Join(src, "shared.txt"), "new")
	writeFile(t, filepath.Join(src, "new.txt"), "n")
	writeFile(t, filepath.Join(src, "sub", "deep.txt"), "d")
	putRemote(t, c, "/dst/photos/shared.txt", "old")
	putRemote(t, c, "/dst/photos/keep.txt", "k")
	putRemote(t, c, "/dst/photos/sub/mine.txt", "m")

	task := ops.Task{Type: ops.TaskCopy, Sources: []string{src}, Target: buildSSHPanePath(connectionKey(prof), "/dst"), ConflictPolicy: ops.ConflictOverwrite}
	if err := m.executeSCPTask(task, ops.Control{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"photos/keep.txt=k", "photos/new.txt=n", "photos/shared.txt=new", "photos/sub/deep.txt=d", "photos/sub/mine.txt=m"}
	if got := remoteTree(t, c, "/dst"); !slices.Equal(got, want) {
		t.Fatalf("remote after merge:\n got  %q\n want %q", got, want)
	}
	for _, e := range remoteTree(t, c, "/dst") {
		if strings.Contains(e, ".bc-") {
			t.Fatalf("staging leftovers: %q", e)
		}
	}
}

func TestRemoteMerge_DownloadMoveWithSkipLeavesSkippedInSource(t *testing.T) {
	m, prof, c := remoteFixture(t)
	putRemote(t, c, "/src/photos/shared.txt", "new")
	putRemote(t, c, "/src/photos/new.txt", "n")
	putRemote(t, c, "/src/photos/sub/deep.txt", "d")
	dst := t.TempDir()
	writeFile(t, filepath.Join(dst, "photos", "shared.txt"), "old")
	writeFile(t, filepath.Join(dst, "photos", "keep.txt"), "k")

	task := ops.Task{Type: ops.TaskMove, Sources: []string{buildSSHPanePath(connectionKey(prof), "/src/photos")}, Target: dst, ConflictPolicy: ops.ConflictSkip}
	if err := m.executeSCPTask(task, ops.Control{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"photos/keep.txt=k", "photos/new.txt=n", "photos/shared.txt=old", "photos/sub/deep.txt=d"}
	if got := localTree(t, dst); !slices.Equal(got, want) {
		t.Fatalf("local after merge:\n got  %q\n want %q", got, want)
	}
	if got := remoteTree(t, c, "/src"); !slices.Equal(got, []string{"photos/shared.txt=new"}) {
		t.Fatalf("only the skipped file should stay in the source: %q", got)
	}
}

func TestRemoteMerge_AskPerFileAndOverwriteFile(t *testing.T) {
	m, prof, c := remoteFixture(t)
	src := filepath.Join(t.TempDir(), "photos")
	writeFile(t, filepath.Join(src, "a.txt"), "new-a")
	writeFile(t, filepath.Join(src, "b.txt"), "new-b")
	putRemote(t, c, "/dst/photos/a.txt", "old-a")
	putRemote(t, c, "/dst/photos/b.txt", "old-b")
	var asked []string
	ctl := ops.Control{Ask: func(cf ops.Conflict) (ops.ConflictPolicy, error) {
		dst := cf.Dst
		asked = append(asked, path.Base(dst))
		if path.Base(dst) == "a.txt" {
			return ops.ConflictOverwrite, nil
		}
		return ops.ConflictSkip, nil
	}}
	task := ops.Task{Type: ops.TaskCopy, Sources: []string{src}, Target: buildSSHPanePath(connectionKey(prof), "/dst"), ConflictPolicy: ops.ConflictAsk}
	if err := m.executeSCPTask(task, ctl); err != nil {
		t.Fatal(err)
	}
	slices.Sort(asked)
	if !slices.Equal(asked, []string{"a.txt", "b.txt"}) {
		t.Fatalf("asked %v", asked)
	}
	if got := remoteTree(t, c, "/dst"); !slices.Equal(got, []string{"photos/a.txt=new-a", "photos/b.txt=old-b"}) {
		t.Fatalf("remote: %q", got)
	}
}

func TestRemote_CreateRunsInBackground(t *testing.T) {
	m, prof, c := remoteFixture(t)
	putRemote(t, c, "/w/keep.txt", "k")
	m.panes[m.activePane].Path = buildSSHPanePath(connectionKey(prof), "/w")
	cmd, err := m.createInPane("new.txt", false)
	if err != nil || cmd == nil {
		t.Fatalf("remote create should return a background command: %v", err)
	}
	msg, ok := cmd().(remoteDoneMsg)
	if !ok || msg.Err != nil || msg.Op != "create" {
		t.Fatalf("msg = %#v", msg)
	}
	if ok, _ := c.Exists(context.Background(), "/w/new.txt"); !ok {
		t.Fatal("file was not created")
	}
	m.handleRemoteDone(msg)
	if !strings.Contains(m.status, "Created new.txt") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestRemote_SameServerMoveIsARename(t *testing.T) {
	m, prof, c := remoteFixture(t)
	putRemote(t, c, "/a/big.bin", strings.Repeat("x", 300<<10))
	putRemote(t, c, "/a/dir/inner.txt", "i")
	if err := c.Create(context.Background(), "/b", true); err != nil {
		t.Fatal(err)
	}
	key := connectionKey(prof)
	before := relayed.Load()
	task := ops.Task{Type: ops.TaskMove, Sources: []string{buildSSHPanePath(key, "/a/big.bin"), buildSSHPanePath(key, "/a/dir")}, Target: buildSSHPanePath(key, "/b"), ConflictPolicy: ops.ConflictSkip}
	if err := m.executeSCPTask(task, ops.Control{}); err != nil {
		t.Fatal(err)
	}
	if relayed.Load() != before {
		t.Fatal("a move within one server must not relay data through this machine")
	}
	if got := remoteTree(t, c, "/b"); len(got) != 2 || !strings.HasPrefix(got[0], "big.bin=") || got[1] != "dir/inner.txt=i" {
		t.Fatalf("destination = %q", got)
	}
	if got := remoteTree(t, c, "/a"); len(got) != 0 {
		t.Fatalf("source should be empty: %q", got)
	}
}

func TestRemote_SameServerCopyFallsBackToRelay(t *testing.T) {
	// The test server's exec does not run cp, so the verified server-side copy fails and the
	// relayed copy must still produce the right result.
	m, prof, c := remoteFixture(t)
	putRemote(t, c, "/a/f.txt", "data")
	if err := c.Create(context.Background(), "/b", true); err != nil {
		t.Fatal(err)
	}
	key := connectionKey(prof)
	task := ops.Task{Type: ops.TaskCopy, Sources: []string{buildSSHPanePath(key, "/a/f.txt")}, Target: buildSSHPanePath(key, "/b")}
	if err := m.executeSCPTask(task, ops.Control{}); err != nil {
		t.Fatal(err)
	}
	if got := remoteTree(t, c, "/b"); len(got) != 1 || got[0] != "f.txt=data" {
		t.Fatalf("destination = %q", got)
	}
	if got := remoteTree(t, c, "/a"); len(got) != 1 {
		t.Fatalf("copy must keep the source: %q", got)
	}
}
