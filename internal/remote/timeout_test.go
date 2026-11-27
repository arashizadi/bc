package remote

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arash/bc/internal/remote/sshtest"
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
