package termpane

import (
	"io"
	"strings"
	"testing"
	"time"
)

// A shell that is not reading must never hold up the program that sends it keys.
func TestInputQueue_WritesNeverWaitForTheShell(t *testing.T) {
	r, w := io.Pipe()
	q := inputQueue{ready: make(chan struct{}, 1)}
	stopped := make(chan struct{})
	go func() { q.copyTo(w); close(stopped) }()

	big := strings.Repeat("0123456789", 100_000)
	sent := make(chan struct{})
	go func() {
		_, _ = q.Write([]byte(big))
		_, _ = q.Write([]byte("end"))
		close(sent)
	}()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("writing waited for a reader")
	}
	got := make([]byte, len(big)+3)
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != big+"end" {
		t.Fatal("the input arrived changed")
	}
	q.Close()
	if _, err := q.Write([]byte("x")); err == nil {
		t.Fatal("a closed queue takes no more input")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the copier kept running after Close")
	}
}
