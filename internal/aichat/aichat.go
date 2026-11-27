// Package aichat implements the AI chat utility (RFC K5): a provider-neutral conversation
// with streaming replies, and an Anthropic (Claude) provider using the official Go SDK.
//
// Building with -tags noai leaves the SDK (and its dependencies) out of the binary; the
// chat then explains that this build has no AI support.
package aichat

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// DefaultModel is used when config does not name one.
const DefaultModel = "claude-opus-5-5"

// ErrNotConfigured means no provider is set up; the UI explains how to enable one.
var ErrNotConfigured = errors.New(`AI chat is not configured: add "ai: {provider: anthropic}" to config.yaml and set ANTHROPIC_API_KEY (or run "ant auth login")`)

// ErrRefused means the model declined the request (stop_reason "refusal").
type ErrRefused struct{ Category, Explanation string }

func (e ErrRefused) Error() string {
	msg := "the model declined this request"
	if e.Category != "" {
		msg += " (" + e.Category + ")"
	}
	if e.Explanation != "" {
		msg += ": " + e.Explanation
	}
	return msg
}

// Provider streams one assistant reply for the conversation so far.
type Provider interface {
	// Send appends the user's message, streams the reply through onText, and records the
	// reply in the conversation. It is not safe for concurrent use with itself.
	Send(ctx context.Context, user string, onText func(string)) error
	Name() string
}

// Config selects and configures a provider.
type Config struct {
	Provider  string // "anthropic" or "" (not configured)
	Model     string
	APIKeyEnv string // optional: read the API key from this variable
	System    string // system prompt (stable across the conversation, so it caches)
}

// New returns the configured provider.
func New(cfg Config) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "anthropic", "claude":
		return newProvider(cfg)
	case "":
		return nil, ErrNotConfigured
	}
	return nil, fmt.Errorf("unknown ai.provider %q (supported: anthropic)", cfg.Provider)
}

// ErrNotBuilt is returned by builds made with -tags noai.
var ErrNotBuilt = errors.New("this build of bc has no AI chat (built with -tags noai)")
