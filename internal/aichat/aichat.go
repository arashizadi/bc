// Package aichat implements the AI chat utility (RFC K5): a provider-neutral conversation
// with streaming replies, and an Anthropic (Claude) provider using the official Go SDK.
package aichat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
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
		return newAnthropic(cfg), nil
	case "":
		return nil, ErrNotConfigured
	}
	return nil, fmt.Errorf("unknown ai.provider %q (supported: anthropic)", cfg.Provider)
}

type anthropicProvider struct {
	client  anthropic.Client
	model   string
	system  string
	history []anthropic.BetaMessageParam
}

func newAnthropic(cfg Config, extra ...option.RequestOption) *anthropicProvider {
	var opts []option.RequestOption
	if env := strings.TrimSpace(cfg.APIKeyEnv); env != "" {
		opts = append(opts, option.WithAPIKey(os.Getenv(env)))
	}
	// Without an explicit key the SDK resolves ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, or the
	// active `ant auth login` profile.
	model := cfg.Model
	if model == "" {
		model = DefaultModel
	}
	opts = append(opts, extra...)
	return &anthropicProvider{client: anthropic.NewClient(opts...), model: model, system: cfg.System}
}

func (p *anthropicProvider) Name() string { return "Claude (" + p.model + ")" }

func (p *anthropicProvider) Send(ctx context.Context, user string, onText func(string)) error {
	p.history = append(p.history, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user)))
	params := anthropic.BetaMessageNewParams{
		Model:     p.model,
		MaxTokens: 64000,
		Messages:  p.history,
		// Chat is latency-sensitive; medium effort keeps replies prompt and thorough enough.
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
		// If a safety classifier declines, the server retries on a suitable model in the same call.
		Fallbacks: anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	}
	if p.system != "" {
		params.System = []anthropic.BetaTextBlockParam{{Text: p.system, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}}
	}
	stream := p.client.Beta.Messages.NewStreaming(ctx, params)
	defer stream.Close()
	var msg anthropic.BetaMessage
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return err
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok && onText != nil {
				onText(t.Text)
			}
		}
	}
	if err := stream.Err(); err != nil {
		// Drop the unanswered user turn so the conversation stays valid for a retry.
		p.history = p.history[:len(p.history)-1]
		return describe(err)
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		p.history = p.history[:len(p.history)-1]
		return ErrRefused{Category: string(msg.StopDetails.Category), Explanation: msg.StopDetails.Explanation}
	}
	// Append the full response (including any thinking blocks) unchanged: history stays
	// append-only, which keeps prompt caching and thinking-block replay valid.
	p.history = append(p.history, msg.ToParam())
	return nil
}

// describe turns SDK errors into short, actionable messages.
func describe(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401, 403:
			return fmt.Errorf("authentication failed (%d): check ANTHROPIC_API_KEY or run \"ant auth login\"", apiErr.StatusCode)
		case 429:
			return fmt.Errorf("rate limited (429); try again shortly")
		}
		if apiErr.StatusCode >= 500 {
			return fmt.Errorf("the Claude API is unavailable (%d); try again", apiErr.StatusCode)
		}
	}
	return err
}
