package fs

import (
	"cmp"
	"fmt"
	"math"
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
	// os.ReadDir would sort the names first, only for them to be sorted again below.
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read dir %s: %w", path, err)
	}
	nodes, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return nil, fmt.Errorf("read dir %s: %w", path, err)
	}
	dir := filepath.Clean(path)
	if !os.IsPathSeparator(dir[len(dir)-1]) {
		dir += string(filepath.Separator)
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
		full := dir + name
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
	SortEntriesSized(entries, sortBy, asc, nil)
}

// sortKey holds what decides most comparisons, so sorting moves 32 bytes instead of whole
// entries and rarely looks at the names themselves.
type sortKey struct {
	primary int64  // size or time
	name    uint64 // see namePrefix
	index   int32
	file    bool
}

// SortEntriesSized is SortEntries with the sizes of folders, which a listing does not know.
func SortEntriesSized(entries []Entry, sortBy SortMode, asc bool, dirSize func(path string) int64) {
	keys := make([]sortKey, len(entries))
	for i := range entries {
		e := &entries[i]
		k := sortKey{index: int32(i), file: !e.IsDir, name: namePrefix(e.Name)}
		switch sortBy {
		case SortSize:
			if !e.IsDir {
				k.primary = e.Size
			} else if dirSize != nil {
				k.primary = dirSize(e.Path)
			}
		case SortTime:
			if !e.ModTime.IsZero() { // UnixNano is undefined for the zero time
				k.primary = e.ModTime.UnixNano()
			} else {
				k.primary = math.MinInt64
			}
		}
		keys[i] = k
	}
	dir := 1
	if !asc {
		dir = -1
	}
	slices.SortFunc(keys, func(a, b sortKey) int {
		if a.file != b.file {
			if b.file {
				return -1
			}
			return 1
		}
		if a.primary != b.primary {
			return cmp.Compare(a.primary, b.primary) * dir
		}
		if sortBy == SortType {
			if c := strings.Compare(entries[a.index].Ext, entries[b.index].Ext); c != 0 {
				return c * dir
			}
		}
		if a.name != b.name {
			return cmp.Compare(a.name, b.name) * dir
		}
		if c := NaturalCompare(entries[a.index].Name, entries[b.index].Name); c != 0 {
			return c * dir
		}
		return cmp.Compare(a.index, b.index) // equal names keep their order
	})
	// Move every entry to its place, following each cycle of the permutation once.
	for i := range keys {
		if int(keys[i].index) == i {
			continue
		}
		held, at := entries[i], i
		for {
			from := int(keys[at].index)
			keys[at].index = int32(at)
			if from == i {
				entries[at] = held
				break
			}
			entries[at] = entries[from]
			at = from
		}
	}
}

// namePrefix packs the start of a name into a number that orders like NaturalCompare
// whenever two numbers differ. It stops at the first digit, because runs of digits compare
// by value, and at the first letter outside ASCII; both leave a mark that sorts correctly
// against other characters and equally among themselves.
func namePrefix(name string) uint64 {
	var out uint64
	for i, shift := 0, 56; i < len(name) && shift >= 0; shift -= 8 {
		c := name[i]
		if isDigit(c) {
			return out | uint64('0')<<shift
		}
		r, n := rune(c), 1
		if c >= utf8.RuneSelf {
			r, n = utf8.DecodeRuneInString(name[i:])
		}
		// A few letters outside ASCII have an ASCII lower case (the Kelvin sign: "k").
		if r = lower(r); r >= utf8.RuneSelf {
			return out | uint64(0xff)<<shift
		}
		out |= uint64(r) << shift
		i += n
	}
	return out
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
