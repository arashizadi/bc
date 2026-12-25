package fs

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// slowSort is the plain definition of the order that SortEntriesSized must produce.
func slowSort(entries []Entry, mode SortMode, asc bool, dirSize func(string) int64) {
	dir := 1
	if !asc {
		dir = -1
	}
	size := func(e Entry) int64 {
		if !e.IsDir {
			return e.Size
		}
		return dirSize(e.Path)
	}
	slices.SortStableFunc(entries, func(a, b Entry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		c := 0
		switch mode {
		case SortSize:
			c = cmp.Compare(size(a), size(b))
		case SortTime:
			c = a.ModTime.Compare(b.ModTime)
		case SortType:
			c = strings.Compare(a.Ext, b.Ext)
		}
		if c == 0 {
			c = NaturalCompare(a.Name, b.Name)
		}
		return c * dir
	})
}

func TestSortEntries_MatchesPlainDefinition(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"a", "B", "b", "img", "IMG", "_", "-", " ", "0", "007", "7", "12", "é", "É", "日本", "\u212a", "k", "K", ".", "~", "İ", "\xff", "report"}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sizes := func(p string) int64 { return int64(len(p) % 3) }
	for round := range 60 {
		var in []Entry
		for i := range rng.IntN(120) {
			var b strings.Builder
			for range 1 + rng.IntN(5) {
				b.WriteString(pieces[rng.IntN(len(pieces))])
			}
			e := Entry{Name: b.String(), Path: fmt.Sprintf("%s#%d", b.String(), i), IsDir: rng.IntN(4) == 0,
				Size: int64(rng.IntN(4)), Ext: []string{"", ".go", ".txt"}[rng.IntN(3)]}
			if rng.IntN(5) > 0 {
				e.ModTime = base.Add(time.Duration(rng.IntN(4)) * time.Hour)
			}
			in = append(in, e)
		}
		for _, mode := range []SortMode{SortName, SortSize, SortTime, SortType} {
			for _, asc := range []bool{true, false} {
				got, want := slices.Clone(in), slices.Clone(in)
				SortEntriesSized(got, mode, asc, sizes)
				slowSort(want, mode, asc, sizes)
				for i := range want {
					if got[i].Path != want[i].Path {
						t.Fatalf("round %d %s asc=%v: item %d is %q, want %q", round, mode, asc, i, got[i].Path, want[i].Path)
					}
				}
			}
		}
	}
}

func TestDiskFree(t *testing.T) {
	n, err := DiskFree(t.TempDir())
	if err != nil || n <= 0 {
		t.Fatalf("free = %d, %v", n, err)
	}
}
