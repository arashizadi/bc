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
	if err := p.Send(context.Background(), "hi", func(s string) { got.WriteString(s) }); err != nil {
		t.Fatal(err)
	}
	if got.String() != "Hello!" {
		t.Fatalf("streamed %q", got.String())
	}
	if err := p.Send(context.Background(), "again", nil); err != nil {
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
	if err := p.Send(context.Background(), "x", nil); !errors.As(err, &refused) {
		t.Fatalf("expected refusal, got %v", err)
	}
	if len(p.history) != 0 {
		t.Fatal("a refused turn must not stay in history")
	}
	status = http.StatusUnauthorized
	if err := p.Send(context.Background(), "x", nil); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("expected auth error, got %v", err)
	}
	if _, err := New(Config{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured provider: %v", err)
	}
}
