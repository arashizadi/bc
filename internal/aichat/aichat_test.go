//go:build !noai

package aichat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"
)

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		var probe struct{ Type string }
		_ = json.Unmarshal([]byte(e), &probe)
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", probe.Type, e)
	}
	return b.String()
}

func reply(text, stop string) string {
	return sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":5,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+text[:2]+`"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+text[2:]+`"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"`+stop+`"},"usage":{"output_tokens":3}}`,
		`{"type":"message_stop"}`,
	)
}

func TestAnthropic_StreamsAndKeepsHistory(t *testing.T) {
	var bodies []map[string]any
	var betaHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		bodies = append(bodies, body)
		betaHeader = r.Header.Get("anthropic-beta")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, reply("Hello!", "end_turn"))
	}))
	defer srv.Close()
	p := newAnthropic(Config{Provider: "anthropic", System: "You help inside bc."}, option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))

	var got strings.Builder
	if _, err := p.Send(context.Background(), Request{Text: "hi"}, func(s string) { got.WriteString(s) }); err != nil {
		t.Fatal(err)
	}
	if got.String() != "Hello!" {
		t.Fatalf("streamed %q", got.String())
	}
	if _, err := p.Send(context.Background(), Request{Text: "again"}, nil); err != nil {
		t.Fatal(err)
	}
	last := bodies[len(bodies)-1]
	if last["model"] != DefaultModel || last["fallbacks"] != "default" || !strings.Contains(betaHeader, "server-side-fallback-2026-07-01") {
		t.Fatalf("request shape: model=%v fallbacks=%v beta=%q", last["model"], last["fallbacks"], betaHeader)
	}
	if oc, _ := last["output_config"].(map[string]any); oc["effort"] != "medium" {
		t.Fatalf("effort not set explicitly: %v", last["output_config"])
	}
	if msgs, _ := last["messages"].([]any); len(msgs) != 3 {
		t.Fatalf("second request should carry user, assistant, user turns; got %d", len(msgs))
	}
}

func TestAnthropic_RefusalAndAuthErrors(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"bad key"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, reply("No.", "refusal"))
	}))
	defer srv.Close()
	p := newAnthropic(Config{Provider: "anthropic"}, option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))

	var refused ErrRefused
	if _, err := p.Send(context.Background(), Request{Text: "x"}, nil); !errors.As(err, &refused) {
		t.Fatalf("expected refusal, got %v", err)
	}
	if len(p.history) != 0 {
		t.Fatal("a refused turn must not stay in history")
	}
	status = http.StatusUnauthorized
	if _, err := p.Send(context.Background(), Request{Text: "x"}, nil); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("expected auth error, got %v", err)
	}
	if _, err := New(Config{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured provider: %v", err)
	}
}

// planReply streams a short text and a propose_plan call whose input arrives in two parts.
func planReply(id, input string) string {
	half := len(input) / 2
	part := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return sse(
		`{"type":"message_start","message":{"id":"msg_p","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":5,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Here is a plan."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"`+id+`","name":"propose_plan","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":`+part(input[:half])+`}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":`+part(input[half:])+`}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":30}}`,
		`{"type":"message_stop"}`,
	)
}

func TestAnthropic_PlansAreReturnedAndOutcomesReported(t *testing.T) {
	var bodies []map[string]any
	replies := []string{
		planReply("toolu_bad", `{"summary":"Tidy","operations":[{"op":"delete","from":"a.txt"}]}`),
		planReply("toolu_ok", `{"summary":"Tidy up","operations":[{"op":"mkdir","to":"docs"},{"op":"move","from":"a.md","to":"docs"}]}`),
		reply("Great!", "end_turn"),
		reply("Done.", "end_turn"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, replies[len(bodies)-1])
	}))
	defer srv.Close()
	p := newAnthropic(Config{Provider: "anthropic"}, option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))

	plan, err := p.Send(context.Background(), Request{Text: "organize", Attachments: []Attachment{{Name: "notes.md", Content: "# hi"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan == nil || plan.ID != "toolu_ok" || len(plan.Operations) != 2 || plan.Operations[1] != (PlanOp{Op: "move", From: "a.md", To: "docs"}) {
		t.Fatalf("plan %+v", plan)
	}
	if len(bodies) != 2 {
		t.Fatalf("an invalid plan is sent back once for correction; requests=%d", len(bodies))
	}
	tools, _ := bodies[0]["tools"].([]any)
	tool, _ := tools[0].(map[string]any)
	if tool["name"] != PlanToolName || tool["eager_input_streaming"] != true {
		t.Fatalf("tool definition: %v", tool)
	}
	if th, _ := bodies[0]["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("thinking: %v", bodies[0]["thinking"])
	}
	attached := false
	for _, b := range lastUserContent(t, bodies[0]) {
		text, _ := b.(map[string]any)["text"].(string)
		attached = attached || (strings.Contains(text, `<attached file name="notes.md">`) && strings.Contains(text, "# hi"))
	}
	if !attached {
		t.Fatalf("attachments go with the message, labeled: %v", lastUserContent(t, bodies[0]))
	}
	fix := lastUserContent(t, bodies[1])
	if r, _ := fix[0].(map[string]any); r["type"] != "tool_result" || r["tool_use_id"] != "toolu_bad" || r["is_error"] != true {
		t.Fatalf("correction: %v", fix)
	}

	p.PlanOutcome(plan.ID, "The user applied the plan: 2 of 2 done.")
	if _, err := p.Send(context.Background(), Request{Text: "thanks"}, nil); err != nil {
		t.Fatal(err)
	}
	next := lastUserContent(t, bodies[2])
	r, _ := next[0].(map[string]any)
	if r["type"] != "tool_result" || r["tool_use_id"] != "toolu_ok" || !strings.Contains(fmt.Sprint(r["content"]), "2 of 2 done") {
		t.Fatalf("the outcome goes first in the next message: %v", next)
	}

	// The plan's job ended after its result had gone out: the model still hears about it.
	p.PlanOutcome(plan.ID, "Finished: 1 of 2 done.")
	if _, err := p.Send(context.Background(), Request{Text: "and now?"}, nil); err != nil {
		t.Fatal(err)
	}
	if late := fmt.Sprint(lastUserContent(t, bodies[3])); !strings.Contains(late, "1 of 2 done") || strings.Contains(late, "tool_result") {
		t.Fatalf("a late outcome goes as text: %v", late)
	}
}

// An empty reply must not stay in the history, where it would make every later request fail.
func TestAnthropic_EmptyReplyLeavesNoTrace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse(
			`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":5,"output_tokens":0}}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`,
			`{"type":"message_stop"}`,
		))
	}))
	defer srv.Close()
	p := newAnthropic(Config{Provider: "anthropic"}, option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))
	if _, err := p.Send(context.Background(), Request{Text: "x"}, nil); err == nil {
		t.Fatal("an empty reply is an error")
	}
	if len(p.history) != 0 {
		t.Fatal("an empty reply must not stay in the history")
	}
}

func TestParsePlan(t *testing.T) {
	for _, bad := range []string{
		`{"summary":"x","operations":[]}`,
		`{"summary":"","operations":[{"op":"mkdir","to":"a"}]}`,
		`{"summary":"x","operations":[{"op":"rm","from":"a"}]}`,
		`{"summary":"x","operations":[{"op":"move","from":"a"}]}`,
		`{"summary":"x","operations":[{"op":"trash"}]}`,
		`{"summary":"x","operations":[{"op":"mkdir","to":"a"}],"extra":1}`,
		`{"summary":"x","operations":[{"op":"mkdir","to":"a\nb"}]}`,
		`{"summary":"x","operations":[{"op":"mkdir","to":"a"`,
	} {
		if _, err := ParsePlan([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if p, err := ParsePlan([]byte(`{"summary":"x","operations":[{"op":"trash","from":"a"},{"op":"rename","from":"b","to":"c"}]}`)); err != nil || len(p.Operations) != 2 {
		t.Fatalf("valid plan: %v", err)
	}
}

// lastUserContent returns the content blocks of the last message in a request body.
func lastUserContent(t *testing.T, body map[string]any) []any {
	t.Helper()
	msgs, _ := body["messages"].([]any)
	last, _ := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "user" {
		t.Fatalf("last message is %v", last["role"])
	}
	content, _ := last["content"].([]any)
	return content
}
