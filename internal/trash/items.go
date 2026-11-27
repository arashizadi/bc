package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Item is one entry in the trash.
type Item struct {
	ID           string // platform handle: the $I file (Windows), the .trashinfo file (XDG), the path (macOS)
	Name         string
	OriginalPath string // where it was deleted from; "" when the platform does not record it (macOS)
	Deleted      time.Time
	Size         int64
	IsDir        bool
	data         string // the item's content in the trash
}

// ErrNoOriginal means the trash does not know where an item came from; restore it to a
// folder of your choice instead.
var ErrNoOriginal = errors.New("the trash does not record where this item came from")

// List returns the current user's trash items, newest first.
func List() ([]Item, error) {
	items, err := list()
	sortNewest(items)
	return items, err
}

// Restore moves it back: to its original path when to is "", otherwise into the folder
// to. An existing item is never replaced; the restored item gets a free name instead. It
// returns the path the item was restored to.
func Restore(it Item, to string) (string, error) {
	dst := it.OriginalPath
	if to != "" {
		dst = filepath.Join(to, it.Name)
	}
	if dst == "" {
		return "", ErrNoOriginal
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	dst = freeName(dst)
	if err := os.Rename(it.data, dst); err != nil {
		return "", fmt.Errorf("restore %s: %w", it.Name, err)
	}
	cleanup(it)
	return dst, nil
}

// Purge deletes it from the trash for good.
func Purge(it Item) error {
	if err := os.RemoveAll(it.data); err != nil {
		return err
	}
	cleanup(it)
	return nil
}

// FindTrashed returns the newest trash item that came from path and was deleted at or
// after since (used to undo a "move to trash").
func FindTrashed(path string, since time.Time) (Item, bool) {
	items, _ := List()
	for _, it := range items {
		if strings.EqualFold(filepath.Clean(it.OriginalPath), filepath.Clean(path)) && !it.Deleted.Before(since.Add(-2*time.Second)) {
			return it, true
		}
	}
	return Item{}, false
}

// freeName returns p, or "name (restored).ext", "name (restored 2).ext"... when p exists.
func freeName(p string) string {
	if _, err := os.Lstat(p); err != nil {
		return p
	}
	dir, base := filepath.Split(p)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, ""
	}
	for i := 1; ; i++ {
		label := "restored"
		if i > 1 {
			label = fmt.Sprintf("restored %d", i)
		}
		c := filepath.Join(dir, stem+" ("+label+")"+ext)
		if _, err := os.Lstat(c); err != nil {
			return c
		}
	}
}

func sortNewest(items []Item) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].Deleted.After(items[j-1].Deleted); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}
