package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/remote/sshtest"
)

func dialTest(t *testing.T, opt sshtest.Options) *Client {
	t.Helper()
	isolate(t)
	host, port := sshtest.StartWith(t, opt)
	var asked atomic.Int32
	c, err := Dial(context.Background(), Profile{Host: host, Port: port, User: "bc"}, testPrompter(&asked))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func shortGrace(t *testing.T) {
	prev := stuckGrace
	stuckGrace = 50 * time.Millisecond
	t.Cleanup(func() { stuckGrace = prev })
}

func TestDo_StuckCallClosesConnectionAndReturns(t *testing.T) {
	shortGrace(t)
	c := dialTest(t, sshtest.Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.do(ctx, func() error {
		<-c.done // blocks like a call on a dead link, until the connection closes
		return errors.New("connection lost")
	})
	if !errors.Is(err, ErrConnectionClosed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	if c.alive() {
		t.Fatal("a stuck call must close the connection")
	}
}

func TestDo_CallFinishingInGraceKeepsConnection(t *testing.T) {
	shortGrace(t)
	c := dialTest(t, sshtest.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	err := c.do(ctx, func() error {
		cancel()
		time.Sleep(10 * time.Millisecond)
		return nil
	})
	if err != nil || !c.alive() {
		t.Fatalf("err=%v alive=%v", err, c.alive())
	}
	if ok, err := c.Exists(context.Background(), "/"); err != nil || !ok {
		t.Fatalf("connection should still work: %v %v", ok, err)
	}
}

func TestKeepAlive_DeadLinkClosesConnection(t *testing.T) {
	prevEvery, prevWait := keepAliveEvery, keepAliveWait
	keepAliveEvery, keepAliveWait = 50*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { keepAliveEvery, keepAliveWait = prevEvery, prevWait })
	c := dialTest(t, sshtest.Options{SilentGlobalRequests: true})
	deadline := time.Now().Add(3 * time.Second)
	for c.alive() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.alive() {
		t.Fatal("an unanswered keepalive must close the connection")
	}
}

func TestKeepAlive_HealthyLinkStaysOpen(t *testing.T) {
	prevEvery, prevWait := keepAliveEvery, keepAliveWait
	keepAliveEvery, keepAliveWait = 30*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { keepAliveEvery, keepAliveWait = prevEvery, prevWait })
	c := dialTest(t, sshtest.Options{})
	time.Sleep(300 * time.Millisecond)
	if !c.alive() {
		t.Fatal("answered keepalives must keep the connection")
	}
}

func TestClose_IsSafeConcurrently(t *testing.T) {
	c := dialTest(t, sshtest.Options{})
	done := make(chan struct{})
	for range 8 {
		go func() { c.Close(); done <- struct{}{} }()
	}
	for range 8 {
		<-done
	}
}

func TestTransfers_ParallelTreeRoundTrip(t *testing.T) {
	c := dialTest(t, sshtest.Options{})
	src := t.TempDir()
	var want int64
	for i := range 25 {
		dir := src
		if i%5 == 0 {
			dir = filepath.Join(src, "sub", strconv.Itoa(i))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		data := strings.Repeat(strconv.Itoa(i), 1000+i*997)
		want += int64(len(data))
		if err := os.WriteFile(filepath.Join(dir, "f"+strconv.Itoa(i)+".txt"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var up atomic.Int64
	if err := c.Upload(Transfer{Ctx: context.Background(), Progress: func(n int64) { up.Add(n) }}, src, "/tree"); err != nil {
		t.Fatal(err)
	}
	if up.Load() != want || c.TreeSize(context.Background(), "/tree") != want {
		t.Fatalf("uploaded %d / remote %d, want %d", up.Load(), c.TreeSize(context.Background(), "/tree"), want)
	}
	back := filepath.Join(t.TempDir(), "back")
	var down atomic.Int64
	if err := c.Download(Transfer{Ctx: context.Background(), Progress: func(n int64) { down.Add(n) }}, "/tree", back); err != nil {
		t.Fatal(err)
	}
	if down.Load() != want {
		t.Fatalf("downloaded %d, want %d", down.Load(), want)
	}
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		a, _ := os.ReadFile(p)
		b, err := os.ReadFile(filepath.Join(back, rel))
		if err != nil || string(a) != string(b) {
			t.Errorf("%s differs after the round trip (%v)", rel, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestParallel_StopsAfterFirstError(t *testing.T) {
	var ran atomic.Int64
	err := parallel(100, func(i int) error {
		ran.Add(1)
		if i == 3 {
			return errors.New("boom")
		}
		time.Sleep(time.Millisecond)
		return nil
	})
	if err == nil || ran.Load() >= 100 {
		t.Fatalf("err=%v ran=%d", err, ran.Load())
	}
}

func TestCopyOnServer_RejectsAServerThatDidNotCopy(t *testing.T) {
	c := dialTest(t, sshtest.Options{}) // its exec prints metrics instead of running cp
	if err := c.Create(context.Background(), "/x.txt", false); err != nil {
		t.Fatal(err)
	}
	if err := c.CopyOnServer(context.Background(), "/x.txt", "/y.txt"); err == nil {
		t.Fatal("an unverified server-side copy must fail")
	}
}

func TestShellQuote(t *testing.T) {
	if got := ShellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("ShellQuote = %s", got)
	}
}
