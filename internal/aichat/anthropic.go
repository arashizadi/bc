//go:build !noai

package aichat

import (
	"context"
	"errors"
	"fmt"
	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
	"os"
	"strings"
	"sync"
)

func newProvider(cfg Config) (Provider, error) { return newAnthropic(cfg), nil }

// planSchema is the JSON schema of the propose_plan tool's input.
var planSchema = map[string]any{
	"summary": map[string]any{"type": "string", "description": "One or two sentences on what the plan does and why."},
	"operations": map[string]any{
		"type":     "array",
		"maxItems": MaxPlanOps,
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"op":   map[string]any{"type": "string", "enum": PlanOps},
				"from": map[string]any{"type": "string", "description": "The existing file or folder (rename, move, copy, trash)."},
				"to":   map[string]any{"type": "string", "description": "rename: the new name (or path); move/copy: the destination folder; mkdir: the folder to create."},
			},
			"required":             []string{"op"},
			"additionalProperties": false,
		},
	},
}

// planToolDescription tells the model how the plan tool works.
const (
	planToolDescription = "Propose file operations for the user to review in bc (rename, move, copy, mkdir, trash). " +
		"Nothing runs until the user reviews the plan and applies it; you will be told the outcome with their next message. " +
		"Paths are relative to the user's current folder unless absolute. trash moves items to the Recycle Bin/Trash; there is " +
		"no permanent delete. Propose one plan per reply, only for changes the user asked for, and only for files you know exist " +
		"(attached files or listings)."
)

// planResultPending is the tool result for a plan the user has not decided on yet.
const planResultPending = "The plan was shown to the user for review. They have not applied it; do not assume any change was made."

// pendingResult is a tool result owed to the model: it goes first in the next user turn
// (the API requires every tool_use to be answered there).
type pendingResult struct {
	id, text string
	isError  bool
}

type anthropicProvider struct {
	client  anthropic.Client
	model   string
	system  string
	history []anthropic.BetaMessageParam

	// PlanOutcome may be called while Send runs: a plan's job can end at any time.
	mu sync.Mutex
	// pending answers the last reply's tool calls. news holds outcomes of plans whose
	// tool result was sent already.
	pending []pendingResult
	news    []string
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

// PlanOutcome records what the user did with the plan under review.
func (p *anthropicProvider) PlanOutcome(id, outcome string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.pending {
		if p.pending[i].id == id {
			p.pending[i].text = outcome
			return
		}
	}
	p.news = append(p.news, "(Update from bc on the earlier plan: "+outcome+")")
}

// maxPlanAttempts bounds how often an invalid plan is sent back for correction.
const maxPlanAttempts = 3

func (p *anthropicProvider) Send(ctx context.Context, req Request, onText func(string)) (*Plan, error) {
	p.mu.Lock()
	start, pending, news := len(p.history), p.pending, p.news
	p.pending, p.news = nil, nil
	p.mu.Unlock()
	rollback := func() {
		// Drop the whole exchange so the conversation stays valid for a retry; tool results
		// still owed go out with the next message instead.
		p.mu.Lock()
		defer p.mu.Unlock()
		p.history, p.pending, p.news = p.history[:start], pending, append(news, p.news...)
	}
	owe := func(results []pendingResult) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.pending = results
	}
	var blocks []anthropic.BetaContentBlockParamUnion
	for _, r := range pending {
		blocks = append(blocks, anthropic.NewBetaToolResultBlock(r.id, r.text, r.isError))
	}
	for _, n := range news {
		blocks = append(blocks, anthropic.NewBetaTextBlock(n))
	}
	for _, a := range req.Attachments {
		blocks = append(blocks, anthropic.NewBetaTextBlock(FormatAttachment(a)))
	}
	blocks = append(blocks, anthropic.NewBetaTextBlock(req.Text))
	p.history = append(p.history, anthropic.NewBetaUserMessage(blocks...))

	for attempt := 1; ; attempt++ {
		msg, err := p.stream(ctx, onText)
		if err != nil {
			rollback()
			return nil, describe(err)
		}
		if msg.StopReason == anthropic.BetaStopReasonRefusal {
			rollback()
			return nil, ErrRefused{Category: string(msg.StopDetails.Category), Explanation: msg.StopDetails.Explanation}
		}
		if len(msg.Content) == 0 {
			rollback() // an empty reply in the history would make every later request fail
			return nil, errors.New("the model sent an empty reply; try again")
		}
		// Append the full response (including any thinking blocks) unchanged: history stays
		// append-only, which keeps prompt caching and thinking-block replay valid.
		p.history = append(p.history, msg.ToParam())

		var plan *Plan
		var results []pendingResult
		var problem string
		for _, b := range msg.Content {
			if b.Type != "tool_use" {
				continue
			}
			switch {
			case b.Name != PlanToolName:
				results = append(results, pendingResult{b.ID, "Unknown tool " + b.Name + ".", true})
			case plan != nil:
				results = append(results, pendingResult{b.ID, "Only one plan can be reviewed at a time; this one was ignored.", true})
			case msg.StopReason == anthropic.BetaStopReasonMaxTokens:
				problem = "the plan was cut off (the reply hit its length limit); propose a smaller plan"
				results = append(results, pendingResult{b.ID, "INVALID_PLAN: " + problem, true})
			default:
				pl, err := ParsePlan(b.Input)
				if err != nil {
					problem = err.Error()
					results = append(results, pendingResult{b.ID, "INVALID_PLAN: " + problem + ". Call " + PlanToolName + " again with a corrected plan.", true})
					continue
				}
				pl.ID = b.ID
				plan = pl
				results = append(results, pendingResult{b.ID, planResultPending, false})
			}
		}
		if plan != nil || len(results) == 0 {
			owe(results)
			return plan, nil
		}
		// Every tool call failed: tell the model why and let it try again.
		if attempt >= maxPlanAttempts {
			owe(results)
			return nil, fmt.Errorf("the model did not produce a valid plan: %s", problem)
		}
		var fix []anthropic.BetaContentBlockParamUnion
		for _, r := range results {
			fix = append(fix, anthropic.NewBetaToolResultBlock(r.id, r.text, r.isError))
		}
		p.history = append(p.history, anthropic.NewBetaUserMessage(fix...))
	}
}

// stream runs one request over the conversation and returns the assembled reply.
func (p *anthropicProvider) stream(ctx context.Context, onText func(string)) (anthropic.BetaMessage, error) {
	params := anthropic.BetaMessageNewParams{
		Model:     p.model,
		MaxTokens: 64000,
		Messages:  p.history,
		Thinking:  anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}},
		// Chat is latency-sensitive; medium effort keeps replies prompt and thorough enough.
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
		// If a safety classifier declines, the server retries on a suitable model in the same call.
		Fallbacks: anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Tools: []anthropic.BetaToolUnionParam{{OfTool: &anthropic.BetaToolParam{
			Name:        PlanToolName,
			Description: anthropic.String(planToolDescription),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  planSchema,
				Required:    []string{"summary", "operations"},
				ExtraFields: map[string]any{"additionalProperties": false},
			},
			// Plans can be long; stream the input as it is written. ParsePlan validates it.
			EagerInputStreaming: anthropic.Bool(true),
		}}},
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
			return msg, err
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok && onText != nil {
				onText(t.Text)
			}
		}
	}
	return msg, stream.Err()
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
