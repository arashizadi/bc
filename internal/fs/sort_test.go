package fs

import (
	"fmt"
	"testing"
)

func BenchmarkSortEntries10k(b *testing.B) {
	base := make([]Entry, 10000)
	for i := range base {
		base[i] = Entry{Name: fmt.Sprintf("Photo_%d_IMG%05d.JPG", i%37, (i*7919)%10000)}
	}
	es := make([]Entry, len(base))
	for b.Loop() {
		copy(es, base)
		SortEntries(es, SortName, true)
	}
}

func TestNaturalCompare(t *testing.T) {
	ordered := []string{"a", "A1", "a2", "a10", "a010b", "a10b", "b", "file 2.txt", "file 10.txt", "Zeta", "ä", "日本"}
	for i := range ordered {
		for j := range ordered {
			got := NaturalCompare(ordered[i], ordered[j])
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			if got != want {
				t.Errorf("NaturalCompare(%q, %q) = %d, want %d", ordered[i], ordered[j], got, want)
			}
		}
	}
	if NaturalCompare("x9", "x10") >= 0 || NaturalCompare("IMG2", "img10") >= 0 {
		t.Fatal("numbers must compare by value, ignoring case")
	}
	if NaturalCompare("File", "file") == 0 {
		t.Fatal("names differing only in case still need a fixed order")
	}
}

func TestSortEntries_FoldersFirstNaturalAndDescending(t *testing.T) {
	es := []Entry{{Name: "f10"}, {Name: "f9"}, {Name: "D2", IsDir: true}, {Name: "d10", IsDir: true}}
	SortEntries(es, SortName, true)
	got := []string{es[0].Name, es[1].Name, es[2].Name, es[3].Name}
	if fmt.Sprint(got) != "[D2 d10 f9 f10]" {
		t.Fatalf("ascending = %v", got)
	}
	SortEntries(es, SortName, false)
	got = []string{es[0].Name, es[1].Name, es[2].Name, es[3].Name}
	if fmt.Sprint(got) != "[d10 D2 f10 f9]" {
		t.Fatalf("descending keeps folders first: %v", got)
	}
}

func TestNaturalCompare_DoesNotAllocate(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { _ = NaturalCompare("Résumé 12.pdf", "résumé 9.PDF") }); n != 0 {
		t.Fatalf("allocated %.0f times", n)
	}
}
