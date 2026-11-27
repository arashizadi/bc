// Package archive lets bc browse zip and tar archives like folders, read files from
// them, extract them, and create zip archives. Archives are read-only: entries are listed
// from the archive's index, and extraction writes only inside the destination folder
// (names that would escape it, "zip slip", are refused).
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// Entry is one file or folder inside an archive. Name is the full inner path with "/"
// separators and no leading or trailing slash.
type Entry struct {
	Name    string
	IsDir   bool
	Size    int64
	ModTime time.Time
	Mode    os.FileMode
}

// Supported reports whether bc can open name as an archive.
func Supported(name string) bool {
	return kindOf(name) != ""
}

func kindOf(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".zip"), strings.HasSuffix(n, ".jar"):
		return "zip"
	case strings.HasSuffix(n, ".tar"):
		return "tar"
	case strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"):
		return "tgz"
	case strings.HasSuffix(n, ".tar.bz2"), strings.HasSuffix(n, ".tbz2"), strings.HasSuffix(n, ".tbz"):
		return "tbz"
	}
	return ""
}

// cleanName validates an inner path: no absolute paths, no ".." parts, no drive letters.
func cleanName(name string) (string, error) {
	n := strings.ReplaceAll(name, `\`, "/")
	n = strings.Trim(n, "/")
	if n == "" {
		return "", nil
	}
	if len(n) > 1 && n[1] == ':' {
		return "", fmt.Errorf("unsafe name in archive: %q", name)
	}
	for part := range strings.SplitSeq(n, "/") {
		if part == ".." {
			return "", fmt.Errorf("unsafe name in archive: %q", name)
		}
	}
	return path.Clean(n), nil
}

type cached struct {
	mod     time.Time
	size    int64
	entries []Entry
}

var (
	cacheMu sync.Mutex
	cache   = map[string]cached{}
)

// Index lists every entry of the archive (cached until the archive changes). Folders that
// exist only as prefixes of file names are added.
func Index(archivePath string) ([]Entry, error) {
	fi, err := os.Stat(archivePath)
	if err != nil {
		return nil, err
	}
	cacheMu.Lock()
	if c, ok := cache[archivePath]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
		cacheMu.Unlock()
		return c.entries, nil
	}
	cacheMu.Unlock()
	var entries []Entry
	err = walk(archivePath, func(e Entry, _ io.Reader) error {
		entries = append(entries, e)
		return nil
	}, false)
	if err != nil {
		return nil, err
	}
	entries = addParents(entries)
	cacheMu.Lock()
	cache[archivePath] = cached{mod: fi.ModTime(), size: fi.Size(), entries: entries}
	cacheMu.Unlock()
	return entries, nil
}

func addParents(entries []Entry) []Entry {
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Name] = true
	}
	for _, e := range entries {
		for d := path.Dir(e.Name); d != "." && d != "/" && !seen[d]; d = path.Dir(d) {
			seen[d] = true
			entries = append(entries, Entry{Name: d, IsDir: true})
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries
}

// List returns the direct children of the inner folder dir ("" for the top).
func List(archivePath, dir string) ([]Entry, error) {
	all, err := Index(archivePath)
	if err != nil {
		return nil, err
	}
	dir = strings.Trim(dir, "/")
	var out []Entry
	for _, e := range all {
		parent := path.Dir(e.Name)
		if parent == "." {
			parent = ""
		}
		if parent == dir && e.Name != dir {
			out = append(out, e)
		}
	}
	return out, nil
}

// walk visits the archive's entries in order. With content, files come with a reader for
// their data (valid only during the call).
func walk(archivePath string, visit func(Entry, io.Reader) error, content bool) error {
	switch kindOf(archivePath) {
	case "zip":
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return err
		}
		defer zr.Close()
		for _, f := range zr.File {
			name, err := cleanName(f.Name)
			if err != nil {
				return err
			}
			if name == "" {
				continue
			}
			e := Entry{Name: name, IsDir: f.FileInfo().IsDir(), Size: int64(f.UncompressedSize64), ModTime: f.Modified, Mode: f.Mode()}
			var r io.Reader
			var rc io.ReadCloser
			if content && !e.IsDir {
				if rc, err = f.Open(); err != nil {
					return err
				}
				r = rc
			}
			err = visit(e, r)
			if rc != nil {
				rc.Close()
			}
			if err != nil {
				return err
			}
		}
		return nil
	case "tar", "tgz", "tbz":
		f, err := os.Open(archivePath)
		if err != nil {
			return err
		}
		defer f.Close()
		var r io.Reader = f
		switch kindOf(archivePath) {
		case "tgz":
			gz, err := gzip.NewReader(f)
			if err != nil {
				return err
			}
			defer gz.Close()
			r = gz
		case "tbz":
			r = bzip2.NewReader(f)
		}
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
				continue // links, devices: not extracted
			}
			name, err := cleanName(h.Name)
			if err != nil {
				return err
			}
			if name == "" {
				continue
			}
			e := Entry{Name: name, IsDir: h.Typeflag == tar.TypeDir, Size: h.Size, ModTime: h.ModTime, Mode: os.FileMode(h.Mode).Perm()}
			var content io.Reader
			if !e.IsDir {
				content = tr
			}
			if err := visit(e, content); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("not an archive bc can open: %s", archivePath)
}

// ReadFile returns up to max bytes of the inner file name.
func ReadFile(archivePath, name string, max int64) ([]byte, error) {
	name = strings.Trim(name, "/")
	var out []byte
	found := false
	errStop := errors.New("stop")
	err := walk(archivePath, func(e Entry, r io.Reader) error {
		if e.Name != name || e.IsDir {
			return nil
		}
		found = true
		b, err := io.ReadAll(io.LimitReader(r, max))
		out = b
		if err != nil {
			return err
		}
		return errStop
	}, true)
	if err != nil && !errors.Is(err, errStop) {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%s: not in the archive", name)
	}
	return out, nil
}
