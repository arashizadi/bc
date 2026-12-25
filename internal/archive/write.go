package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Progress reports bytes processed. It is called often, and may block to pause the work.
type Progress func(done, total int64)

// Extract writes the inner items names (files or folders; empty means everything) of the
// archive into dst. Folders keep their inner structure below the item's own name, so
// extracting "docs" creates dst/docs/... . Writes are confined to dst with os.Root, so a
// crafted archive cannot place files anywhere else. Existing files are not replaced (the
// caller merges a staging folder with its usual conflict rules). skipped counts symbolic
// links and devices, which are not extracted; hard links become ordinary files.
func Extract(ctx context.Context, archivePath string, names []string, dst string, progress Progress) (skipped int, err error) {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	want := make([]string, 0, len(names))
	for _, n := range names {
		c, err := cleanName(n)
		if err != nil {
			return 0, err
		}
		want = append(want, c)
	}
	// strip makes an inner path relative to the selected item's parent, so the item itself
	// appears at the top of dst.
	strip := func(name string) (string, bool) {
		if len(want) == 0 || (len(want) == 1 && want[0] == "") {
			return name, true
		}
		for _, w := range want {
			if name == w || strings.HasPrefix(name, w+"/") {
				parent := path.Dir(w)
				if parent == "." {
					return name, true
				}
				return strings.TrimPrefix(name, parent+"/"), true
			}
		}
		return "", false
	}
	entries, links, err := index(archivePath)
	if err != nil {
		return 0, err
	}
	for _, l := range links {
		if _, ok := strip(l); ok {
			skipped++
		}
	}
	// What to write for each stored file: itself and any selected hard links to it.
	bySeq := map[int][]Entry{}
	seqOf := map[string]int{}
	for _, e := range entries {
		seqOf[e.Name] = e.seq
	}
	var total int64
	for _, e := range entries {
		if _, ok := strip(e.Name); !ok {
			continue
		}
		if !e.IsDir {
			total += e.Size
		}
		at := seqOf[e.Content]
		bySeq[at] = append(bySeq[at], e)
	}
	var done int64
	report := func(n int) {
		done += int64(n)
		if progress != nil {
			progress(done, total)
		}
	}
	err = walk(archivePath, func(stored Entry, open opener) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		first := ""
		for _, e := range bySeq[stored.seq] {
			rel, _ := strip(e.Name)
			rel = filepath.FromSlash(rel)
			if e.IsDir {
				if err := root.MkdirAll(rel, 0o755); err != nil {
					return err
				}
				continue
			}
			write := func() (err error) {
				var r io.Reader
				if first == "" {
					r, err = open()
				} else { // a tar can be read only once: copy what was written
					var f *os.File
					if f, err = root.Open(first); err == nil {
						defer f.Close()
						r = f
					}
				}
				if err != nil {
					return err
				}
				return extractFile(root, rel, e, &ctxReader{ctx: ctx, r: r, onRead: report})
			}
			if err := write(); err != nil {
				return fmt.Errorf("extract %s: %w", e.Name, err)
			}
			if first == "" {
				first = rel
			}
		}
		return nil
	})
	return skipped, err
}

// extractFile writes one new file below root.
func extractFile(root *os.Root, rel string, e Entry, r io.Reader) error {
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	perm := e.Mode.Perm()
	if perm == 0 {
		perm = 0o644
	}
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm|0o200)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = root.Remove(rel)
		return err
	}
	if !e.ModTime.IsZero() {
		_ = root.Chtimes(rel, e.ModTime, e.ModTime)
	}
	return nil
}

// ctxReader stops at a canceled context and reports what it read.
type ctxReader struct {
	ctx    context.Context
	r      io.Reader
	onRead func(n int)
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if c.ctx != nil && c.ctx.Err() != nil {
		return 0, c.ctx.Err()
	}
	n, err := c.r.Read(p)
	if n > 0 && c.onRead != nil {
		c.onRead(n)
	}
	return n, err
}

// Zip writes the given files and folders into a new zip archive dst (written to a temp
// file and renamed into place when complete). Links are not followed: skipped counts them.
func Zip(ctx context.Context, sources []string, dst string, progress Progress) (skipped int, err error) {
	if _, err := os.Lstat(dst); err == nil {
		return 0, fmt.Errorf("%s already exists", dst)
	}
	var total int64
	for _, s := range sources {
		_ = filepath.WalkDir(s, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if fi, err := d.Info(); err == nil {
					total += fi.Size()
				}
			}
			return nil
		})
	}
	// Not os.CreateTemp: its files are private to the user, and the zip would stay so.
	tmp, err := os.OpenFile(filepath.Join(filepath.Dir(dst), fmt.Sprintf(".%s.tmp-%d", filepath.Base(dst), time.Now().UnixNano())),
		os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return 0, err
	}
	tmpInfo, err := tmp.Stat()
	if err != nil {
		tmp.Close()
		_ = os.Remove(tmp.Name())
		return 0, err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	zw := zip.NewWriter(tmp)
	var done int64
	top := map[string]bool{}
	for _, src := range sources {
		base := filepath.Dir(src)
		if name := filepath.Base(src); top[name] {
			err = fmt.Errorf("two items named %q: zip them separately", name)
			return skipped, err
		} else {
			top[name] = true
		}
		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			rel, err := filepath.Rel(base, p)
			if err != nil {
				return err
			}
			name := filepath.ToSlash(rel)
			info, err := d.Info()
			if err != nil {
				return err
			}
			if os.SameFile(info, tmpInfo) {
				return nil // the zip itself, when it is made inside a folder being zipped
			}
			if d.IsDir() {
				h, err := zip.FileInfoHeader(info)
				if err != nil {
					return err
				}
				h.Name = name + "/"
				_, err = zw.CreateHeader(h)
				return err
			}
			if !info.Mode().IsRegular() {
				skipped++ // links and devices
				return nil
			}
			h, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			h.Name, h.Method = name, zip.Deflate
			w, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(w, &ctxReader{ctx: ctx, r: f, onRead: func(n int) {
				done += int64(n)
				if progress != nil {
					progress(done, total)
				}
			}})
			f.Close()
			return err
		})
		if err != nil {
			return skipped, err
		}
	}
	if err = zw.Close(); err != nil {
		return skipped, err
	}
	if err = tmp.Sync(); err != nil {
		return skipped, err
	}
	if err = tmp.Close(); err != nil {
		return skipped, err
	}
	if _, statErr := os.Lstat(dst); statErr == nil {
		err = errors.New(dst + " appeared while zipping; not replacing it")
		return skipped, err
	}
	err = os.Rename(tmp.Name(), dst)
	return skipped, err
}
