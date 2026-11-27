//go:build darwin

package trash

import (
	"os"
	"path/filepath"
)

// list returns the items in ~/.Trash. macOS keeps their original location in a private
// Finder database, so OriginalPath is empty and items are restored into a chosen folder.
func list() ([]Item, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".Trash")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range entries {
		if e.Name() == ".DS_Store" {
			continue
		}
		p := filepath.Join(dir, e.Name())
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		items = append(items, Item{ID: p, Name: e.Name(), Deleted: fi.ModTime(), Size: fi.Size(), IsDir: fi.IsDir(), data: p})
	}
	return items, nil
}

func cleanup(Item) {}
