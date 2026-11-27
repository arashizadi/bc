package search

import "testing"

func TestFuzzyFilter(t *testing.T) {
	values := []string{"alpha", "beta", "alpine", "gamma"}
	idx := FuzzyFilter(values, "alp")
	if len(idx) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(idx))
	}
	if idx[0] != 0 || idx[1] != 2 {
		t.Fatalf("unexpected indexes: %v", idx)
	}
}
