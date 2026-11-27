//go:build norich

package app

import "errors"

// Built with the norich tag: no syntax highlighting or rendered Markdown (smaller binary).

const richBuilt = false

func highlightLines(string, []string, bool) []string { return nil }

func renderMarkdown(string, int, bool) ([]string, error) {
	return nil, errors.New("rendered Markdown is not included in this build")
}
