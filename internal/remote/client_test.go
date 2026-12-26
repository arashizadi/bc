package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/remote/sshtest"
	"golang.org/x/crypto/ssh"
)

func testPrompter(asked *atomic.Int32) Prompter {
	return func(ctx context.Context, q Question) (string, error) {
		asked.Add(1)
		switch q.Kind {
		case AskHostKey:
			return "yes", nil
		case AskPassword, AskChallenge:
			return "secret", nil
		}
		return "", ErrCanceled
	}
}

func isolate(t *testing.T) string {
	t.Helper()
	kh := filepath.Join(t.TempDir(), "known_hosts")
	prev := KnownHostsPath
	KnownHostsPath = func() string { return kh }
	prevAgent := agentDialer
	agentDialer = nil // never use the developer's real agent in tests
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Cleanup(func() { KnownHostsPath = prev; agentDialer = prevAgent })
	return kh
}

func TestDial_TrustOnFirstUseThenVerify(t *testing.T) {
	kh := isolate(t)
	host, port := sshtest.Start(t)
	p := Profile{Host: host, Port: port, User: "bc"}
	var asked atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	c, err := Dial(ctx, p, testPrompter(&asked))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if b, _ := os.ReadFile(kh); !strings.Contains(string(b), "ssh-ed25519") {
		t.Fatalf("host key not recorded: %q", b)
	}
	firstAsks := asked.Load() // host key + password

	c, err = Dial(ctx, p, testPrompter(&asked))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if asked.Load()-firstAsks != 1 {
		t.Fatalf("known host should only ask for the password, asked %d", asked.Load()-firstAsks)
	}
}

func TestDial_ChangedHostKeyIsRefused(t *testing.T) {
	isolate(t)
	host, port := sshtest.Start(t)
	var asked atomic.Int32
	ctx := context.Background()
	if c, err := Dial(ctx, Profile{Host: host, Port: port}, testPrompter(&asked)); err != nil {
		t.Fatal(err)
	} else {
		c.Close()
	}
	// A different server on the same address presents a new key.
	_, other := startServerOnSameHost(t, host, port)
	_ = other
	_, err := Dial(ctx, Profile{Host: host, Port: port}, testPrompter(&asked))
	if !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("expected ErrHostKeyChanged, got %v", err)
	}
}

// startServerOnSameHost records a fake old key for host:port, then the real server's key
// differs; implemented by rewriting known_hosts with an unrelated key.
func startServerOnSameHost(t *testing.T, host string, port int) (string, int) {
	t.Helper()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := ssh.NewPublicKey(pub)
	line := "[" + host + "]:" + strconv.Itoa(port) + " " + string(ssh.MarshalAuthorizedKey(k))
	if err := os.WriteFile(KnownHostsPath(), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return host, port
}

func TestClient_FileOperationsAndTransfers(t *testing.T) {
	isolate(t)
	host, port := sshtest.Start(t)
	var asked atomic.Int32
	pool := NewPool()
	defer pool.Close()
	ctx := context.Background()
	c, err := pool.Get(ctx, "k", Profile{Host: host, Port: port}, testPrompter(&asked))
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := pool.Get(ctx, "k", Profile{Host: host, Port: port}, testPrompter(&asked)); again != c {
		t.Fatal("pool should reuse the live connection")
	}

	if err := c.Create(ctx, "/work/notes.txt", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Create(ctx, "/work/notes.txt", false); err == nil {
		t.Fatal("create must not truncate an existing file")
	}
	local := t.TempDir()
	src := filepath.Join(local, "up")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "a.bin"), make([]byte, 600<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	var moved int64
	tr := Transfer{Ctx: ctx, Progress: func(n int64) { moved += n }}
	if err := c.Upload(tr, src, "/work/up"); err != nil {
		t.Fatal(err)
	}
	if moved != 600<<10 || c.TreeSize(ctx, "/work/up") != 600<<10 {
		t.Fatalf("progress=%d size=%d", moved, c.TreeSize(ctx, "/work/up"))
	}
	dir, entries, err := c.List(ctx, "/work")
	if err != nil || dir != "/work" || len(entries) != 2 {
		t.Fatalf("list: dir=%q entries=%v err=%v", dir, entries, err)
	}
	if err := c.Rename(ctx, "/work/notes.txt", "/work/up"); err == nil {
		t.Fatal("rename must not replace an existing item")
	}
	if err := c.Rename(ctx, "/work/notes.txt", "/work/renamed.txt"); err != nil {
		t.Fatal(err)
	}
	back := filepath.Join(local, "back")
	if err := c.Download(Transfer{Ctx: ctx}, "/work/up", back); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(back, "sub", "a.bin")); err != nil || fi.Size() != 600<<10 {
		t.Fatalf("download: %v %v", fi, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.Upload(Transfer{Ctx: canceled}, filepath.Join(src, "sub", "a.bin"), "/work/c.bin"); err == nil {
		t.Fatal("canceled upload should fail")
	}
	if ok, _ := c.Exists(ctx, "/work/c.bin"); ok {
		t.Fatal("canceled upload left a partial file")
	}
	if err := c.RemoveAll(ctx, "/work/up"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.Exists(ctx, "/work/up"); ok {
		t.Fatal("RemoveAll did not delete the tree")
	}
	if err := c.RemoveAll(ctx, "/"); err == nil {
		t.Fatal("deleting / must be refused")
	}

	m, err := c.FetchMetrics(ctx)
	if err != nil || m.CPUs != 4 || m.Load1 != 0.5 || m.MemTotalKB != 8000000 || m.Unsupported {
		t.Fatalf("metrics = %+v err=%v", m, err)
	}
}

func TestParseSSHConfig(t *testing.T) {
	doc := "Host pi\n  HostName 192.168.1.5\n  User arash\n  Port 2222\n  IdentityFile ~/.ssh/pi\nHost *\n  User x\nHost bastioned\n  ProxyJump jump\nHost direct\n  ProxyCommand none\n"
	got := ParseSSHConfig(strings.NewReader(doc))
	if len(got) != 3 {
		t.Fatalf("entries: %+v", got)
	}
	if got[0].HostName != "192.168.1.5" || got[0].Port != 2222 || got[0].User != "arash" || got[0].NeedsCLI {
		t.Fatalf("pi: %+v", got[0])
	}
	if !got[1].NeedsCLI || got[2].NeedsCLI || got[2].HostName != "direct" {
		t.Fatalf("proxy detection: %+v", got[1:])
	}
}
