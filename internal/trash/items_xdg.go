//go:build !windows && !darwin

package trash

import (
	"bufio"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// list reads the freedesktop.org home trash: info/<name>.trashinfo records Path= and
// DeletionDate= for files/<name>.
func list() ([]Item, error) {
	dir, err := trashDir()
	if err != nil {
		return nil, err
	}
	infos, err := os.ReadDir(filepath.Join(dir, "info"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var items []Item
	for _, e := range infos {
		name, ok := strings.CutSuffix(e.Name(), ".trashinfo")
		if !ok {
			continue
		}
		info := filepath.Join(dir, "info", e.Name())
		it := Item{ID: info, Name: name, data: filepath.Join(dir, "files", name)}
		f, err := os.Open(info)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), "=")
			if !ok {
				continue
			}
			switch k {
			case "Path":
				if p, err := url.PathUnescape(v); err == nil {
					it.OriginalPath = p
					it.Name = filepath.Base(p)
				}
			case "DeletionDate":
				if t, err := time.ParseInLocation("2006-01-02T15:04:05", v, time.Local); err == nil {
					it.Deleted = t
				}
			}
		}
		f.Close()
		fi, err := os.Lstat(it.data)
		if err != nil {
			continue
		}
		it.IsDir, it.Size = fi.IsDir(), fi.Size()
		items = append(items, it)
	}
	return items, nil
}

func cleanup(it Item) { _ = os.Remove(it.ID) }
