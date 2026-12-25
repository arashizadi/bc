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
	// Content is the entry that holds the data: the file itself, or for a hard link (tar)
	// the file it points to.
	Content string
	seq     int  // position in the archive
	skip    bool // a symbolic link or device: not listed and not extracted
}

// ErrEncrypted means an item is password-protected, which bc cannot read.
var ErrEncrypted = errors.New("password-protected (bc cannot open encrypted archives)")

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
	if n = path.Clean(n); n == "." {
		return "", nil // "./", as in archives made with "tar -c ."
	}
	return n, nil
}

type cached struct {
	mod     time.Time
	size    int64
	entries []Entry
	skipped []string
}

var (
	cacheMu sync.Mutex
	cache   = map[string]cached{}
)

// Index lists every entry of the archive (cached until the archive changes). Folders that
// exist only as prefixes of file names are added. When a name occurs more than once (tar
// archives that were appended to) the last one counts, as it does for tar itself.
func Index(archivePath string) ([]Entry, error) {
	entries, _, err := index(archivePath)
	return entries, err
}

// index also returns the names of links and devices, which bc does not extract.
func index(archivePath string) ([]Entry, []string, error) {
	fi, err := os.Stat(archivePath)
	if err != nil {
		return nil, nil, err
	}
	cacheMu.Lock()
	if c, ok := cache[archivePath]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
		cacheMu.Unlock()
		return c.entries, c.skipped, nil
	}
	cacheMu.Unlock()
	at := map[string]int{}
	var all []Entry
	err = walk(archivePath, func(e Entry, _ opener) error {
		if i, dup := at[e.Name]; dup {
			all[i] = e
			return nil
		}
		at[e.Name] = len(all)
		all = append(all, e)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	entries := make([]Entry, 0, len(all))
	var skipped []string
	for _, e := range all {
		// A hard link may point at another one; the limit stops a crafted loop.
		link := e.Content != e.Name
		for hops := 0; e.Content != e.Name && hops < 32; hops++ {
			i, ok := at[e.Content]
			if !ok || all[i].skip || all[i].IsDir {
				e.skip = true // points at nothing bc can read
				break
			}
			e.Size = all[i].Size
			if all[i].Content == all[i].Name {
				break
			}
			e.Content = all[i].Content
		}
		if link && !e.skip {
			i := at[e.Content]
			e.skip = all[i].Content != all[i].Name // still a link: a loop
		}
		if e.skip {
			skipped = append(skipped, e.Name)
			continue
		}
		entries = append(entries, e)
	}
	entries = addParents(entries)
	cacheMu.Lock()
	cache[archivePath] = cached{mod: fi.ModTime(), size: fi.Size(), entries: entries, skipped: skipped}
	cacheMu.Unlock()
	return entries, skipped, nil
}

func addParents(entries []Entry) []Entry {
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Name] = true
	}
	for _, e := range entries {
		for d := path.Dir(e.Name); d != "." && d != "/" && !seen[d]; d = path.Dir(d) {
			seen[d] = true
			entries = append(entries, Entry{Name: d, IsDir: true, Content: d, seq: -1})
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

// opener returns the data of the entry being visited, valid only during the visit. It is
// a function so that one unreadable item does not get in the way of the others.
type opener func() (io.Reader, error)

// walk visits the archive's entries in order.
func walk(archivePath string, visit func(Entry, opener) error) error {
	switch kindOf(archivePath) {
	case "zip":
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return err
		}
		defer zr.Close()
		for seq, f := range zr.File {
			name, err := cleanName(f.Name)
			if err != nil {
				return err
			}
			if name == "" {
				continue
			}
			var rc io.ReadCloser
			open := func() (io.Reader, error) {
				if f.Flags&1 != 0 {
					return nil, ErrEncrypted
				}
				var err error
				rc, err = f.Open()
				return rc, err
			}
			mode := f.Mode()
			err = visit(Entry{Name: name, IsDir: mode.IsDir(), Size: int64(f.UncompressedSize64), ModTime: f.Modified,
				Mode: mode, Content: name, seq: seq, skip: mode.Type()&^os.ModeDir != 0}, open)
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
		for seq := 0; ; seq++ {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if h.Typeflag == tar.TypeXGlobalHeader {
				continue // metadata (git archive writes one)
			}
			name, err := cleanName(h.Name)
			if err != nil {
				return err
			}
			if name == "" {
				continue
			}
			e := Entry{Name: name, IsDir: h.Typeflag == tar.TypeDir, Size: h.Size, ModTime: h.ModTime,
				Mode: os.FileMode(h.Mode).Perm(), Content: name, seq: seq}
			switch h.Typeflag {
			case tar.TypeReg, tar.TypeDir, tar.TypeGNUSparse:
			case tar.TypeLink:
				if e.Content, err = cleanName(h.Linkname); err != nil || e.Content == name {
					e.Content, e.skip = name, true
				}
			default:
				e.skip = true
			}
			if err := visit(e, func() (io.Reader, error) { return tr, nil }); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("not an archive bc can open: %s", archivePath)
}

// ReadFile returns up to max bytes of the inner file name.
func ReadFile(archivePath, name string, max int64) ([]byte, error) {
	name = strings.Trim(name, "/")
	entries, err := Index(archivePath)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.Name == name && !e.IsDir })
	if i < 0 {
		return nil, fmt.Errorf("%s: not in the archive", name)
	}
	want := entries[i]
	if j := slices.IndexFunc(entries, func(e Entry) bool { return e.Name == want.Content }); j >= 0 {
		want = entries[j]
	}
	var out []byte
	errStop := errors.New("stop")
	err = walk(archivePath, func(e Entry, open opener) error {
		if e.seq != want.seq {
			return nil
		}
		r, err := open()
		if err == nil {
			out, err = io.ReadAll(io.LimitReader(r, max))
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return errStop
	})
	if err != nil && !errors.Is(err, errStop) {
		return nil, err
	}
	return out, nil
}
