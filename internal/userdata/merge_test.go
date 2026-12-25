package userdata

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestMerge_WindowsKeepEachOthersChanges(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	base := State{
		RenderIcons: true, CaretStyle: "bar", Bookmarks: []string{"/a", "/b"},
		Visits: map[string]Visit{"/a": {Count: 2, Last: t0}, "/old": {Count: 1, Last: t0}},
	}
	// The other window added /c, unpinned /a, turned icons off and visited /a and /x.
	disk := State{
		RenderIcons: false, CaretStyle: "bar", Bookmarks: []string{"/b", "/c"},
		Visits: map[string]Visit{"/a": {Count: 5, Last: t0.Add(time.Hour)}, "/old": {Count: 1, Last: t0}, "/x": {Count: 1, Last: t0}},
	}
	// This one added /d, changed the caret and visited /a once.
	mine := base
	mine.CaretStyle = "block"
	mine.Bookmarks = []string{"/a", "/b", "/d"}
	mine.Visits = map[string]Visit{"/a": {Count: 3, Last: t0.Add(2 * time.Hour)}}

	got := Merge(base, mine, disk)
	if got.RenderIcons || got.CaretStyle != "block" {
		t.Fatalf("settings: icons=%v caret=%q", got.RenderIcons, got.CaretStyle)
	}
	if !slices.Equal(got.Bookmarks, []string{"/b", "/c", "/d"}) {
		t.Fatalf("bookmarks = %v", got.Bookmarks)
	}
	if v := got.Visits["/a"]; v.Count != 6 || !v.Last.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("visits of /a = %+v", v)
	}
	if _, ok := got.Visits["/x"]; !ok || len(got.Visits) != 2 {
		t.Fatalf("visits = %v", got.Visits)
	}
}

func TestMergeList_SameDiskKeepsMyOrder(t *testing.T) {
	if got := MergeList([]int{1, 2}, []int{2, 1, 3}, []int{1, 2}); !slices.Equal(got, []int{2, 1, 3}) {
		t.Fatalf("got %v", got)
	}
}

// Unix file names are bytes. One name that is not UTF-8 must not stop every save.
func TestSave_NamesThatAreNotUTF8(t *testing.T) {
	p := filepath.Join(t.TempDir(), "userdata.json")
	if err := Save(p, State{
		Bookmarks: []string{"/caf\xe9", "/ok"}, Visits: map[string]Visit{"/caf\xe9": {}, "/caf\xe8": {}, "/ok": {}},
	}); err != nil {
		t.Fatal(err)
	}
	st, ok, err := Load(p)
	if err != nil || !ok || len(st.Bookmarks) != 2 || st.Bookmarks[1] != "/ok" {
		t.Fatalf("%+v %v %v", st, ok, err)
	}
}

func TestLoad_DamagedFileIsKeptAside(t *testing.T) {
	p := filepath.Join(t.TempDir(), "userdata.json")
	if err := os.WriteFile(p, []byte(`{"bookmarks": ["/a",`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(p, State{CaretStyle: "bar"}); err == nil {
		t.Fatal("a damaged file is reported")
	}
	if b, err := os.ReadFile(p + ".damaged"); err != nil || string(b) != `{"bookmarks": ["/a",` {
		t.Fatalf("the damaged file should be kept: %q %v", b, err)
	}
}
