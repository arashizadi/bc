// Package aichat implements the AI chat utility (RFC K5): a provider-neutral conversation
// with streaming replies, and an Anthropic (Claude) provider using the official Go SDK.
//
// The model sees only what the user sends: messages, files the user attached explicitly,
// and (when the user allows it) the current folder's path. It cannot read or change files
// itself. To change files it proposes a Plan, which bc shows for review; nothing runs
// until the user applies it, and the model is told the outcome with the next message.
//
// Building with -tags noai leaves the SDK (and its dependencies) out of the binary; the
// chat then explains that this build has no AI support.
package aichat

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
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

// Request is one user turn.
type Request struct {
	Text string
	// Attachments are sent with this message only (they stay in the conversation).
	Attachments []Attachment
}

// Attachment is content the user attached explicitly: a file's text or a folder listing.
type Attachment struct {
	Name    string // how the model sees it, e.g. "notes/todo.md"
	Kind    string // "file" or "folder"
	Content string
}

// Plan is a set of file operations the model proposed. Nothing runs until the user reviews
// and applies it.
type Plan struct {
	ID         string   `json:"-"`
	Summary    string   `json:"summary"`
	Operations []PlanOp `json:"operations"`
}

// PlanOp is one proposed operation.
type PlanOp struct {
	// Op is "rename" (From to the new name or path To), "move" or "copy" (From into the
	// folder To), "mkdir" (create the folder To) or "trash" (move From to the trash).
	Op   string `json:"op"`
	From string `json:"from,omitzero"`
	To   string `json:"to,omitzero"`
}

// PlanOps are the operations a plan may contain.
var PlanOps = []string{"rename", "move", "copy", "mkdir", "trash"}

// MaxPlanOps bounds the size of a plan.
const MaxPlanOps = 200

// ParsePlan decodes and checks a proposed plan. Unknown fields are errors: a tool input
// cut short or mangled must never turn into a different operation.
func ParsePlan(input []byte) (*Plan, error) {
	var p Plan
	if err := json.Unmarshal(input, &p, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("invalid plan JSON: %w", err)
	}
	if strings.TrimSpace(p.Summary) == "" {
		return nil, errors.New("the plan needs a summary")
	}
	if len(p.Operations) == 0 {
		return nil, errors.New("the plan has no operations")
	}
	if len(p.Operations) > MaxPlanOps {
		return nil, fmt.Errorf("the plan has %d operations (at most %d)", len(p.Operations), MaxPlanOps)
	}
	for i, op := range p.Operations {
		if !slices.Contains(PlanOps, op.Op) {
			return nil, fmt.Errorf("operations[%d]: unknown op %q (use %s)", i, op.Op, strings.Join(PlanOps, ", "))
		}
		needFrom, needTo := op.Op != "mkdir", op.Op != "trash"
		if needFrom && strings.TrimSpace(op.From) == "" {
			return nil, fmt.Errorf("operations[%d] (%s) needs from", i, op.Op)
		}
		if needTo && strings.TrimSpace(op.To) == "" {
			return nil, fmt.Errorf("operations[%d] (%s) needs to", i, op.Op)
		}
		for _, s := range []string{op.From, op.To} {
			if strings.ContainsAny(s, "\x00\n\r") {
				return nil, fmt.Errorf("operations[%d]: paths must be single lines", i)
			}
		}
	}
	return &p, nil
}

// PlanToolName is the tool the model uses to propose changes.
const PlanToolName = "propose_plan"

// Provider streams assistant replies for a conversation.
type Provider interface {
	// Send adds the user's turn, streams the reply through onText and records it in the
	// conversation. A plan the model proposed is returned (nil otherwise). It is not safe
	// for concurrent use with itself.
	Send(ctx context.Context, req Request, onText func(string)) (*Plan, error)
	// PlanOutcome records what became of a proposed plan ("applied: 3 of 3 done",
	// "rejected"); the model learns it with the next message.
	PlanOutcome(id, outcome string)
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

// FormatAttachment renders an attachment for the model, labeled so it can be told apart
// from the user's own words.
func FormatAttachment(a Attachment) string {
	kind := a.Kind
	if kind == "" {
		kind = "file"
	}
	return "<attached " + kind + " name=\"" + strings.ReplaceAll(a.Name, `"`, "'") + "\">\n" + a.Content + "\n</attached>"
}
