package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

func newZQDirectFixture(t *testing.T, tools bool, handlers ...http.HandlerFunc) (*gatewayFixture, string) {
	t.Helper()
	var channelID string
	f := newGatewayFixtureWithBindings(t, handlers, nil, 8, provider.ProtocolChat, nil, func(p *provider.Profile, b []catalog.BindingInput) {
		channelID = b[0].ChannelID
		p.ChatUsageContract = provider.ChatUsageZQFlashV1
		p.ChatUsageChannelID = channelID
		p.SupportsTools, p.SupportsParallelToolCalls = tools, tools
		b[0].UpstreamModel = "deepseek-flash"
	})
	return f, channelID
}

func TestZQDirectMeteringAndCustomerBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, detail   string
		stream, accept bool
	}{
		{"plain", `"created_cache_tokens":4,"multimodal_tokens":null`, false, true},
		{"stream", `"created_cache_tokens":4,"multimodal_tokens":null`, true, true},
		{"overlap", `"created_cache_tokens":8,"multimodal_tokens":null`, false, false},
		{"unsupported_modality", `"created_cache_tokens":4,"multimodal_tokens":1`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(body), `"deepseek-flash"`) || strings.Contains(string(body), "chat_usage_") {
					t.Error("unexpected model or internal configuration on wire")
				}
				decorate := func(s string) string {
					return strings.Replace(s, `"total_tokens":15`, `"total_tokens":15,"prompt_tokens_details":{"cached_tokens":3,`+tc.detail+`}`, 1)
				}
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					progress := strings.TrimSuffix(gatewayContent, "}") + `,"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11}}`
					for _, s := range []string{progress, gatewayFinish, decorate(gatewayUsage), "[DONE]"} {
						fmt.Fprintf(w, "data: %s\n\n", s)
					}
				} else {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, decorate(gatewayJSON))
				}
			}
			f, channelID := newZQDirectFixture(t, false, handler)
			ctx := context.Background()
			res := f.request(t, ctx, tc.stream, true)
			body, err := io.ReadAll(res.Body)
			if err != nil || f.posts.Load() != 1 || strings.Contains(string(body), "created_cache") || strings.Contains(string(body), channelID) {
				t.Fatal("bad response or repeated post")
			}
			req := res.Header.Get("X-Request-ID")
			if tc.accept {
				if res.StatusCode != 200 || !strings.Contains(string(body), "hello") || (tc.stream && strings.Count(string(body), "[DONE]") != 1) {
					t.Fatalf("status %d response %s", res.StatusCode, body)
				}
				f.assertSettled(t, req, 1)
				v := f.state(t, req)
				if v.usage != "confirmed_final" {
					t.Fatalf("unconfirmed state: %+v", v)
				}
			} else {
				v := f.state(t, req)
				if v.usage != "conflicting" || v.billing != "pending_reconciliation" || v.held != 140 || v.settlements != 0 || v.attempts != 1 || !strings.Contains(string(body), "billing_pending") {
					t.Fatalf("conflict not held: %+v", v)
				}
			}
			if tc.name == "plain" {
				var forbidden, strict bool
				if err = f.pool.QueryRow(ctx, "SELECT profile ? 'chat_usage_channel_id' OR profile ? 'chat_usage_contract', profile ? 'model' FROM ("+customerModelSelect()+") v WHERE id=$3", f.tenant, gatewayKeyOwner(t, f), f.model).Scan(&forbidden, &strict); err != nil || forbidden || !strict {
					t.Fatalf("tenant profile boundary: %v %v %v", err, forbidden, strict)
				}
			}
		})
	}
}

func gatewayKeyOwner(t *testing.T, f *gatewayFixture) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(t.Context(), "SELECT owner_id FROM api_keys WHERE id=$1", f.key).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestZQDirectToolArgumentsAndTerminalUsage(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream_%t", stream), func(t *testing.T) {
			handler := func(w http.ResponseWriter, r *http.Request) {
				var in struct {
					Model string `json:"model"`
					Tools []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tools"`
					Stream bool `json:"stream"`
				}
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Model != "deepseek-flash" || in.Stream != stream ||
					len(in.Tools) != 2 || in.Tools[0].Function.Name != "weather" || in.Tools[1].Function.Name != "time" {
					t.Error("ZQ tool request lost its physical model, tool declarations or stream mode")
				}
				meter := func(raw string) string {
					return strings.Replace(raw, `"total_tokens":15`, `"total_tokens":15,"prompt_tokens_details":{"cached_tokens":3,"created_cache_tokens":4,"multimodal_tokens":null},"completion_tokens_details":{"reasoning_tokens":2}`, 1)
				}
				if !stream {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, meter(openAIChatToolJSON))
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range openAIChatToolChunks {
					fmt.Fprintf(w, "data: %s\n\n", meter(event))
				}
				io.WriteString(w, "data: [DONE]\n\n")
			}
			f, channel := newZQDirectFixture(t, true, handler)
			// Use the existing Chat client and argument assembler; the two tool
			// declarations are data only, and the gateway must dispatch once.
			id, status, raw := openAIChatToolRequest(t, &relayFixture{http: f.http, token: f.token}, stream)
			if status != http.StatusOK || f.posts.Load() != 1 || strings.Contains(string(raw), channel) ||
				strings.Contains(string(raw), "created_cache_tokens") || strings.Contains(string(raw), "multimodal_tokens") {
				t.Fatalf("tool request status=%d posts=%d or internal fields exposed", status, f.posts.Load())
			}
			assertOpenAIChatToolResponse(t, raw, stream)
			f.assertSettled(t, id, 1)
		})
	}
}

func TestZQDirectInterruptedAfterContent(t *testing.T) {
	for _, tc := range []struct{ name, reason, usage string }{
		{"upstream_eof", "provider_error", "provisional"},
		{"client_cancelled", "client_cancelled", "provisional"},
		{"cancel_without_progress", "client_cancelled", "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cancelClient := tc.reason == "client_cancelled"
			upstreamClosed := make(chan struct{}, 1)
			handler := func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					t.Error(err)
					return
				}
				chunk := gatewayContent
				if tc.usage == "provisional" {
					chunk = strings.TrimSuffix(chunk, "}") + `,"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11,"prompt_tokens_details":{"cached_tokens":3,"created_cache_tokens":4,"multimodal_tokens":null}}}`
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: %s\n\n", chunk)
				w.(http.Flusher).Flush()
				if cancelClient {
					select {
					case <-r.Context().Done():
						upstreamClosed <- struct{}{}
					case <-time.After(5 * time.Second):
						t.Error("cancelled upstream connection stayed open")
					}
				}
				// No finish, final usage or DONE. The client may only have seen a
				// provisional counter and the existing fallback must not run.
			}
			f, _ := newZQDirectFixture(t, false, handler, gatewaySuccess(t))
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			res := f.request(t, ctx, true, true)
			reader := bufio.NewReader(res.Body)
			first, err := reader.ReadString('\n')
			if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(first, "hello") || strings.Contains(first, `"usage"`) {
				t.Fatalf("missing first content or leaked progress: status=%d err=%v", res.StatusCode, err)
			}
			if cancelClient {
				cancel()
				res.Body.Close()
				select {
				case <-upstreamClosed:
				case <-time.After(3 * time.Second):
					t.Fatal("client cancellation did not reach the ZQ fixture")
				}
			} else {
				rest, err := io.ReadAll(reader)
				if err != nil || !strings.Contains(string(rest), "stream_failed") || strings.Contains(string(rest), "[DONE]") || strings.Contains(string(rest), `"usage"`) {
					t.Fatalf("truncated ZQ stream reported successful completion: %v", err)
				}
			}
			deadline := time.Now().Add(3 * time.Second)
			for (f.server.Streams.Load() != 0 || len(f.server.global) != 0) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			id := res.Header.Get("X-Request-ID")
			v := f.state(t, id)
			if f.posts.Load() != 1 || f.server.Streams.Load() != 0 || len(f.server.global) != 0 || v.reason != tc.reason ||
				v.usage != tc.usage || !v.content || v.stage != "content" || v.attempts != 1 || v.settlements != 0 ||
				v.billing != "pending_reconciliation" || v.reservation != "pending_reconciliation" ||
				v.held != 140 || v.available != 860 || v.spent != 0 || v.keyHeld != 140 {
				t.Fatalf("interrupted ZQ request: %+v posts=%d streams=%d permits=%d", v, f.posts.Load(), f.server.Streams.Load(), len(f.server.global))
			}
			var pending bool
			err = f.pool.QueryRow(t.Context(), `SELECT a.cost_status='unknown' AND a.cost_amount IS NULL
				AND r.state='open' AND z.supplier_usage_state=$2
				FROM upstream_attempts a JOIN reconciliation_cases r ON r.request_id=a.request_id
				JOIN finalization_records z ON z.attempt_id=a.id WHERE a.request_id=$1`, id, tc.usage).Scan(&pending)
			if err != nil || !pending {
				t.Fatalf("interrupted usage changed cost or lost reconciliation: pending=%t err=%v", pending, err)
			}
		})
	}
}
