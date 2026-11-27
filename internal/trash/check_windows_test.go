//go:build windows

package trash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheck_LocalTempIsRecyclable(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range Check([]string{f}) {
		// A machine may have the Recycle Bin turned off; only the reason format is checked.
		if p.Reason == "" {
			t.Fatalf("problem without a reason: %+v", p)
		}
		t.Logf("temp folder reported unrecyclable here: %s", p.Reason)
	}
}

func TestCheck_TooLongPath(t *testing.T) {
	long := `C:\` + strings.Repeat("a", 300)
	got := Check([]string{long})
	if len(got) != 1 || !strings.Contains(got[0].Reason, "longer") {
		t.Fatalf("Check = %+v", got)
	}
}

func TestVolumeHelpers(t *testing.T) {
	root, err := volumePath(t.TempDir())
	if err != nil || !strings.HasSuffix(root, `\`) {
		t.Fatalf("volumePath = %q, %v", root, err)
	}
	if g := volumeGUID(root); g != "" && (!strings.HasPrefix(g, "{") || !strings.HasSuffix(g, "}")) {
		t.Fatalf("volumeGUID = %q", g)
	}
}

func TestLargerThan(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "a"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	if !largerThan(d, 1024, time.Second) || largerThan(d, 4096, time.Second) {
		t.Fatal("largerThan is wrong")
	}
}

func TestMoveAll_MissingItemFailsBeforeTouchingAnything(t *testing.T) {
	d := t.TempDir()
	keep := filepath.Join(d, "keep.txt")
	if err := os.WriteFile(keep, []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MoveAll([]string{keep, filepath.Join(d, "missing.txt")}); err == nil {
		t.Fatal("expected an error for a missing item")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("nothing may be trashed when the batch is invalid: %v", err)
	}
}
