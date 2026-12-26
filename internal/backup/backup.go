// Package backup keeps copies of files before bc edits them in place (search & replace),
// so an edit can be undone. Each edit gets its own folder with the copies and a manifest:
//
//	<root>/20261127-143005-replace/
//	    manifest.json        [{"original": "C:\\src\\a.go", "backup": "0-a.go"}, ...]
//	    0-a.go
//	    1-b.go
package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arashizadi/bc/internal/atomicfile"
)

// Entry maps one original file to its copy inside the set's folder.
type Entry struct {
	Original string `json:"original"`
	Backup   string `json:"backup"` // file name inside the set folder
	// Edited is the SHA-256 of the file after bc's edit: a file that no longer has it was
	// changed since, and restoring would lose that work.
	Edited string `json:"edited,omitempty"`
}

// Set is one group of backups taken before an edit.
type Set struct {
	Dir     string
	Entries []Entry
}

// New creates an empty set folder under root, named after the time and label.
func New(root, label string) (*Set, error) {
	base := time.Now().Format("20060102-150405") + "-" + label
	for i := 0; ; i++ {
		dir := filepath.Join(root, base)
		if i > 0 {
			dir += "-" + strconv.Itoa(i)
		}
		if err := os.MkdirAll(root, 0o700); err != nil {
			return nil, err
		}
		if err := os.Mkdir(dir, 0o700); err == nil {
			return &Set{Dir: dir}, nil
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
}

// Add stores the current content of original in the set (before it is changed).
func (s *Set) Add(original string, content []byte) error {
	name := strconv.Itoa(len(s.Entries)) + "-" + filepath.Base(original)
	if err := os.WriteFile(filepath.Join(s.Dir, name), content, 0o600); err != nil {
		return fmt.Errorf("back up %s: %w", original, err)
	}
	s.Entries = append(s.Entries, Entry{Original: original, Backup: name})
	return s.Save()
}

// Edited records the new content written to original after Add.
func (s *Set) Edited(original string, content []byte) error {
	for i := len(s.Entries) - 1; i >= 0; i-- {
		if s.Entries[i].Original == original {
			s.Entries[i].Edited = hash(content)
			return s.Save()
		}
	}
	return nil
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Save writes the manifest (Add saves after every file, so a crash keeps what was taken).
func (s *Set) Save() error {
	b, err := json.MarshalIndent(s.Entries, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(s.Dir, "manifest.json"), b, 0o600)
}

// Open reads the set stored in dir.
func Open(dir string) (*Set, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	s := &Set{Dir: dir}
	if err := json.Unmarshal(b, &s.Entries); err != nil {
		return nil, fmt.Errorf("read backup manifest: %w", err)
	}
	return s, nil
}

// Restore writes every backed-up file back to its original path and returns the paths
// restored, and those left alone because they were changed after bc's edit. Files keep
// their current permissions.
func (s *Set) Restore() (done, changed []string, err error) {
	for _, e := range s.Entries {
		if strings.ContainsAny(e.Backup, `/\`) {
			return done, changed, fmt.Errorf("invalid backup name %q", e.Backup)
		}
		b, err := os.ReadFile(filepath.Join(s.Dir, e.Backup))
		if err != nil {
			return done, changed, err
		}
		if e.Edited != "" {
			if now, err := os.ReadFile(e.Original); err == nil && hash(now) != e.Edited && hash(now) != hash(b) {
				changed = append(changed, e.Original)
				continue
			}
		}
		perm := os.FileMode(0o644)
		if fi, err := os.Stat(e.Original); err == nil {
			perm = fi.Mode().Perm()
		}
		if err := atomicfile.WriteFile(e.Original, b, perm); err != nil {
			return done, changed, err
		}
		done = append(done, e.Original)
	}
	return done, changed, nil
}

// Prune removes the oldest sets under root beyond keep, and any older than maxAge.
func Prune(root string, keep int, maxAge time.Duration) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	slices.Sort(dirs) // names start with a sortable timestamp
	cutoff := time.Now().Add(-maxAge)
	for i, d := range dirs {
		old := false
		if t, err := time.ParseInLocation("20060102-150405", d[:min(15, len(d))], time.Local); err == nil && t.Before(cutoff) {
			old = true
		}
		if i < len(dirs)-keep || old {
			_ = os.RemoveAll(filepath.Join(root, d))
		}
	}
}
