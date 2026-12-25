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
		if strings.Contains(t, q) || Subsequence(t, q) {
			res = append(res, i)
		}
	}
	return res
}

// Subsequence reports whether the characters of q appear in text in that order.
func Subsequence(text, q string) bool {
	rest := []rune(q)
	for _, r := range text {
		if len(rest) > 0 && r == rest[0] {
			rest = rest[1:]
		}
	}
	return len(rest) == 0
}
