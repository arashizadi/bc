package fs

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
// Hidden means a dot-name, or on Windows the hidden or system attribute.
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
		if !showHidden && isHiddenOnDisk(info) {
			continue // Windows hidden/system items: AppData, desktop.ini, $Recycle.Bin...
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

// SortEntries orders entries folders-first, then by the requested mode; names compare
// naturally ("file2" before "file10") and case-insensitively, and break every tie.
func SortEntries(entries []Entry, sortBy SortMode, asc bool) {
	dir := 1
	if !asc {
		dir = -1
	}
	slices.SortStableFunc(entries, func(a, b Entry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		switch sortBy {
		case SortSize:
			if c := cmp.Compare(a.Size, b.Size); c != 0 {
				return c * dir
			}
		case SortTime:
			if c := a.ModTime.Compare(b.ModTime); c != 0 {
				return c * dir
			}
		case SortType:
			if c := strings.Compare(a.Ext, b.Ext); c != 0 {
				return c * dir
			}
		}
		return NaturalCompare(a.Name, b.Name) * dir
	})
}

// NaturalCompare orders names the way people read them: case-insensitively, with runs of
// digits compared by their value ("img9" < "img10" < "IMG11"). Names that differ only in
// case or leading zeros fall back to a byte comparison, so the order is total and stable.
// It allocates nothing.
func NaturalCompare(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		if isDigit(ca) && isDigit(cb) {
			si, sj := i, j
			for si < len(a) && a[si] == '0' {
				si++
			}
			for sj < len(b) && b[sj] == '0' {
				sj++
			}
			ei, ej := si, sj
			for ei < len(a) && isDigit(a[ei]) {
				ei++
			}
			for ej < len(b) && isDigit(b[ej]) {
				ej++
			}
			if c := cmp.Compare(ei-si, ej-sj); c != 0 {
				return c // more significant digits: a larger number
			}
			if c := strings.Compare(a[si:ei], b[sj:ej]); c != 0 {
				return c
			}
			i, j = ei, ej
			continue
		}
		var ra, rb rune
		var na, nb int
		if ca < utf8.RuneSelf {
			ra, na = rune(ca), 1
		} else {
			ra, na = utf8.DecodeRuneInString(a[i:])
		}
		if cb < utf8.RuneSelf {
			rb, nb = rune(cb), 1
		} else {
			rb, nb = utf8.DecodeRuneInString(b[j:])
		}
		if ra != rb {
			if c := cmp.Compare(lower(ra), lower(rb)); c != 0 {
				return c
			}
		}
		i, j = i+na, j+nb
	}
	if c := cmp.Compare(len(a)-i, len(b)-j); c != 0 {
		return c // the shorter name (a prefix of the other) first
	}
	return strings.Compare(a, b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func lower(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}
	return unicode.ToLower(r)
}
