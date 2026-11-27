//go:build noai

package aichat

func newProvider(Config) (Provider, error) { return nil, ErrNotBuilt }
