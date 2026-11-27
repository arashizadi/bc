package search

import "strings"

// FuzzyFilter returns indexes of values that match the query by substring or subsequence.
func FuzzyFilter(values []string, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		out := make([]int, len(values))
		for i := range values {
			out[i] = i
		}
		return out
	}
	res := make([]int, 0, len(values))
	for i, v := range values {
		t := strings.ToLower(v)
		if strings.Contains(t, q) || fuzzySubsequence(t, q) {
			res = append(res, i)
		}
	}
	return res
}

func fuzzySubsequence(text, q string) bool {
	if q == "" {
		return true
	}
	qi := 0
	for _, r := range text {
		if qi < len(q) && byte(r) == q[qi] {
			qi++
		}
	}
	return qi == len(q)
}
