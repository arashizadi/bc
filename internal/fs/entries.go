package fs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type SortMode string

const (
	SortName SortMode = "name"
	SortSize SortMode = "size"
	SortTime SortMode = "time"
	SortType SortMode = "type"
)

type Entry struct {
	Name    string
	Path    string
	IsDir   bool
	IsLink  bool // symlink or junction; IsDir reflects the link target
	Size    int64
	ModTime time.Time
	Ext     string
	// CloudOnly marks an online-only placeholder (OneDrive and similar): reading its
	// content downloads it, so bc does not read it unless asked to open it.
	CloudOnly bool
}

// ReadDir returns directory entries filtered by hidden mode and sorted by the requested mode.
func ReadDir(path string, showHidden bool, sortBy SortMode, asc bool) ([]Entry, error) {
	nodes, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("read dir %s: %w", path, err)
	}

	entries := make([]Entry, 0, len(nodes))
	for _, n := range nodes {
		name := n.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		info, err := n.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(path, name)
		isDir := n.IsDir()
		isLink := n.Type()&(os.ModeSymlink|os.ModeIrregular) != 0
		if isLink {
			// Follow symlinks/junctions so linked folders are navigable.
			if target, err := os.Stat(full); err == nil {
				isDir = target.IsDir()
			}
		}
		entries = append(entries, Entry{
			Name:      name,
			Path:      full,
			IsDir:     isDir,
			IsLink:    isLink,
			Size:      info.Size(),
			ModTime:   info.ModTime(),
			Ext:       strings.ToLower(filepath.Ext(name)),
			CloudOnly: !isDir && IsCloudOnly(info),
		})
	}

	SortEntries(entries, sortBy, asc)
	return entries, nil
}

func cmp(a, b int64, asc bool) bool {
	if asc {
		return a < b
	}
	return a > b
}

// SortEntries orders entries folders-first, then by the requested mode (ties by name).
func SortEntries(entries []Entry, sortBy SortMode, asc bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		a := entries[i]
		b := entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		switch sortBy {
		case SortSize:
			if a.Size != b.Size {
				return cmp(a.Size, b.Size, asc)
			}
		case SortTime:
			if !a.ModTime.Equal(b.ModTime) {
				return cmp(a.ModTime.UnixNano(), b.ModTime.UnixNano(), asc)
			}
		case SortType:
			if a.Ext != b.Ext {
				if asc {
					return a.Ext < b.Ext
				}
				return a.Ext > b.Ext
			}
		}
		if asc {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		return strings.ToLower(a.Name) > strings.ToLower(b.Name)
	})

}
