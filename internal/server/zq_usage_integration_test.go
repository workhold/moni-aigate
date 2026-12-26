package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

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
			var channelID string
			f := newGatewayFixtureWithBindings(t, []http.HandlerFunc{handler}, nil, 8, provider.ProtocolChat, nil, func(p *provider.Profile, b []catalog.BindingInput) {
				channelID = b[0].ChannelID
				p.ChatUsageContract = provider.ChatUsageZQFlashV1
				p.ChatUsageChannelID = channelID
				b[0].UpstreamModel = "deepseek-flash"
			})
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
