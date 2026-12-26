package trash

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMove_RefusesRoot(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	if err := Move(root); err == nil {
		t.Fatal("trashing a root must be refused")
	}
}

// TestMove_RealTrash sends a temp file to the real trash. It is opt-in on Windows and macOS
// (BC_TEST_REAL_TRASH=1) because it leaves an item in the user's Recycle Bin / Trash.
func TestMove_RealTrash(t *testing.T) {
	if runtime.GOOS != "linux" && os.Getenv("BC_TEST_REAL_TRASH") != "1" {
		t.Skip("set BC_TEST_REAL_TRASH=1 to exercise the platform trash")
	}
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_DATA_HOME", t.TempDir())
	}
	f := filepath.Join(t.TempDir(), "bc-trash-test.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Move(f); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("file still present after trashing")
	}
	if runtime.GOOS == "linux" {
		info, _ := os.ReadFile(filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash", "info", "bc-trash-test.txt.trashinfo"))
		if !strings.Contains(string(info), "Path=") || !strings.Contains(string(info), "DeletionDate=") {
			t.Fatalf("trashinfo = %q", info)
		}
	}
}

func TestTrashName_NeverReusesOne(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 1, 2, 14, 5, 31, 0, time.UTC)
	seen := map[string]bool{}
	for range 4 {
		p := trashName(dir, "notes.txt", now)
		if seen[p] {
			t.Fatalf("%s was handed out twice", p)
		}
		seen[p] = true
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !seen[filepath.Join(dir, "notes 14.05.31.txt")] {
		t.Fatalf("names = %v", seen)
	}
	if got := filepath.Base(trashName(dir, ".env", now)); got != ".env 14.05.31" {
		t.Fatalf("hidden file = %q", got)
	}
}

// exclusiveRename is a rename that leaves an existing target alone.
func exclusiveRename(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	}
	return os.Rename(from, to)
}

func TestMoveInto_NeverReplaces(t *testing.T) {
	for name, rename := range map[string]func(dir string) func(from, to string) error{
		"exclusive": func(string) func(from, to string) error { return exclusiveRename },
		"unsupported": func(string) func(from, to string) error {
			return func(_, _ string) error { return errNoExclusive }
		},
		// An item with the chosen name arrives between choosing it and the rename.
		"race": func(string) func(from, to string) error {
			raced := false
			return func(from, to string) error {
				if !raced {
					raced = true
					if err := os.WriteFile(to, []byte("other"), 0o600); err != nil {
						return err
					}
				}
				return exclusiveRename(from, to)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			src, dir := t.TempDir(), t.TempDir()
			move := rename(dir)
			want := map[string]bool{"one": true, "two": true, "three": true}
			for text := range want {
				p := filepath.Join(src, "notes.txt")
				if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := moveInto(dir, p, move); err != nil {
					t.Fatal(err)
				}
			}
			if name == "race" {
				want["other"] = true
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				b, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				delete(want, string(b))
			}
			if len(want) != 0 {
				t.Fatalf("lost: %v", want)
			}
		})
	}
}

func TestMoveInto_FailureKeepsTheItem(t *testing.T) {
	p := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := moveInto(t.TempDir(), p, func(_, _ string) error { return os.ErrPermission })
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}
