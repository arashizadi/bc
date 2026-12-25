package userdata

import (
	"reflect"
	"slices"
)

// Merge combines what this bc holds (mine) with what is on disk now (disk), both of which
// started as base. Several bc windows share one file: each writes only what it changed
// itself, so closing one never undoes what another one saved.
func Merge(base, mine, disk State) State {
	out := mine
	vb, vm, vd, vo := reflect.ValueOf(base), reflect.ValueOf(mine), reflect.ValueOf(disk), reflect.ValueOf(&out).Elem()
	for i := range vo.NumField() {
		if reflect.DeepEqual(vb.Field(i).Interface(), vm.Field(i).Interface()) {
			vo.Field(i).Set(vd.Field(i))
		}
	}
	out.Bookmarks = MergeList(base.Bookmarks, mine.Bookmarks, disk.Bookmarks)
	out.Visits = mergeVisits(base.Visits, mine.Visits, disk.Visits)
	return out
}

// MergeList applies the difference between base and mine to disk: what mine added is
// added, what it removed is removed, and everything else stays as it is on disk.
func MergeList[T any](base, mine, disk []T) []T {
	has := func(list []T, v T) bool {
		return slices.ContainsFunc(list, func(o T) bool { return reflect.DeepEqual(o, v) })
	}
	if reflect.DeepEqual(base, disk) || (len(base) == 0 && len(disk) == 0) {
		return mine
	}
	var out []T
	for _, v := range disk {
		if !has(base, v) || has(mine, v) {
			out = append(out, v)
		}
	}
	for _, v := range mine {
		if !has(base, v) && !has(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// mergeVisits adds the visits counted here since base to those on disk.
func mergeVisits(base, mine, disk map[string]Visit) map[string]Visit {
	if len(disk) == 0 {
		return mine
	}
	out := make(map[string]Visit, len(disk))
	for p, d := range disk {
		b, inBase := base[p]
		m, inMine := mine[p]
		switch {
		case inMine:
			// Counts shrink with age, in every window for itself.
			d.Count = max(d.Count+m.Count-b.Count, min(d.Count, m.Count))
			if m.Last.After(d.Last) {
				d.Last = m.Last
			}
		case inBase:
			continue // too old: dropped here
		}
		out[p] = d
	}
	for p, m := range mine {
		if _, onDisk := disk[p]; onDisk {
			continue
		}
		if b, inBase := base[p]; !inBase || m.Count > b.Count {
			out[p] = m
		}
	}
	return out
}
