package clipboard

import (
	"os"
	"testing"
)

// TestRoundTrip replaces the real clipboard's content, so it is opt-in.
func TestRoundTrip(t *testing.T) {
	if os.Getenv("BC_TEST_CLIPBOARD") != "1" {
		t.Skip("set BC_TEST_CLIPBOARD=1 to write to the real clipboard")
	}
	const text = "bc clipboard test — ünïcode ✓\nline 2"
	if err := Write(text); err != nil {
		t.Skip(err)
	}
	got, err := read()
	if err != nil || got != text {
		t.Fatalf("read back %q, %v", got, err)
	}
}

func TestRemote(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	if Remote() {
		t.Fatal("not remote without SSH variables")
	}
	t.Setenv("SSH_TTY", "/dev/pts/1")
	if !Remote() {
		t.Fatal("SSH_TTY means an SSH session")
	}
}
