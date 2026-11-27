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
)

// Progress reports bytes processed.
type Progress func(done, total int64)

// Extract writes the inner items names (files or folders; empty means everything) of the
// archive into dst. Folders keep their inner structure below the item's own name, so
// extracting "docs" creates dst/docs/... . Writes are confined to dst with os.Root, so a
// crafted archive cannot place files anywhere else. Existing files are not replaced (the
// caller merges a staging folder with its usual conflict rules).
func Extract(ctx context.Context, archivePath string, names []string, dst string, progress Progress) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	want := make([]string, 0, len(names))
	for _, n := range names {
		c, err := cleanName(n)
		if err != nil {
			return err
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
	var total int64
	if entries, err := Index(archivePath); err == nil {
		for _, e := range entries {
			if _, ok := strip(e.Name); ok && !e.IsDir {
				total += e.Size
			}
		}
	}
	var done int64
	return walk(archivePath, func(e Entry, r io.Reader) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		rel, ok := strip(e.Name)
		if !ok {
			return nil
		}
		rel = filepath.FromSlash(rel)
		if e.IsDir {
			return root.MkdirAll(rel, 0o755)
		}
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
			return fmt.Errorf("extract %s: %w", e.Name, err)
		}
		n, err := io.Copy(f, &ctxReader{ctx: ctx, r: r})
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = root.Remove(rel)
			return fmt.Errorf("extract %s: %w", e.Name, err)
		}
		if !e.ModTime.IsZero() {
			_ = os.Chtimes(filepath.Join(dst, rel), e.ModTime, e.ModTime)
		}
		done += n
		if progress != nil {
			progress(done, total)
		}
		return nil
	}, true)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if c.ctx != nil && c.ctx.Err() != nil {
		return 0, c.ctx.Err()
	}
	return c.r.Read(p)
}

// Zip writes the given files and folders into a new zip archive dst (written to a temp
// file and renamed into place when complete). Links are not followed.
func Zip(ctx context.Context, sources []string, dst string, progress Progress) (err error) {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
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
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	zw := zip.NewWriter(tmp)
	var done int64
	for _, src := range sources {
		base := filepath.Dir(src)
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
			if d.IsDir() {
				h, err := zip.FileInfoHeader(info)
				if err != nil {
					return err
				}
				h.Name = name + "/"
				_, err = zw.CreateHeader(h)
				return err
			}
			if !d.Type().IsRegular() {
				return nil // links and devices are skipped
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
			n, err := io.Copy(w, &ctxReader{ctx: ctx, r: f})
			f.Close()
			if err != nil {
				return err
			}
			done += n
			if progress != nil {
				progress(done, total)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err = zw.Close(); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if _, statErr := os.Lstat(dst); statErr == nil {
		return errors.New(dst + " appeared while zipping; not replacing it")
	}
	return os.Rename(tmp.Name(), dst)
}
