package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func TestGatewayOnboardingProbe(t *testing.T) {
	for _, scenario := range []struct {
		name, kind, wantStatus, wantCode string
		httpStatus                       int
		dispatched                       bool
	}{
		{"verified", "new_api", "passed", "", 200, true},
		{"redundant_completion_text", "openai_compatible_gateway", "passed", "", 200, true},
		{"incomplete", "openai_compatible_gateway", "failed", "upstream_incomplete", 200, true},
		{"missing_usage", "openai_compatible_gateway", "failed", "gateway_onboarding_usage_unconfirmed", 200, true},
		{"pending", "openai_compatible_gateway", "pending", "", 200, false},
		{"disabled", "new_api", "", "gateway_onboarding_probe_disabled", 403, false},
		{"forbidden", "new_api", "", "forbidden", 403, false},
		{"csrf", "new_api", "", "csrf_invalid", 403, false},
		{"stale", "new_api", "", "conflict", 409, false},
		{"revoked", "new_api", "", "conflict", 409, false},
		{"undiscovered", "new_api", "", "conflict", 409, false},
		{"direct", "direct", "", "conflict", 409, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := context.Background()
			fixture := &discoveryFixture{gatewayFixture: newGatewayFixture(t, []http.HandlerFunc{func(writer http.ResponseWriter, _ *http.Request) {
				t.Error("the existing customer route was called by onboarding")
				writer.WriteHeader(http.StatusBadGateway)
			}}, nil), format: "openai"}
			fixture.session, fixture.csrf = probeAdmin(t, fixture.gatewayFixture)
			fixture.server.Config.GatewayOnboardingProbeEnabled = scenario.name != "disabled"
			var releases atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.Header.Get("Authorization") != "Bearer onboarding-fixture-key" || request.Header.Get("Cookie") != "" {
					t.Error("incorrect or forwarded credentials")
				}
				if request.Method == http.MethodGet && request.URL.Path == "/v1/models" {
					writer.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(writer, `{"data":[{"id":"upstream-model"}]}`)
					return
				}
				releases.Add(1)
				if request.Method != http.MethodPost || request.URL.Path != "/v1/chat/completions" {
					t.Error("unexpected probe endpoint")
				}
				var payload struct {
					Model   string `json:"model"`
					Stream  bool   `json:"stream"`
					Limit   int    `json:"max_tokens"`
					Options struct {
						IncludeUsage bool `json:"include_usage"`
					} `json:"stream_options"`
					Messages []struct{ Content string } `json:"messages"`
				}
				if json.NewDecoder(request.Body).Decode(&payload) != nil || payload.Model != "upstream-model" || !payload.Stream || !payload.Options.IncludeUsage || payload.Limit != gatewayOnboardingOutputTokens || len(payload.Messages) != 1 || payload.Messages[0].Content != "Reply with exactly OK." {
					t.Error("probe must be one fixed, bounded streaming request")
				}
				writer.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(writer, "data: %s\n\n", gatewayContent)
				if scenario.name == "incomplete" {
					return
				}
				_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
				if scenario.name == "redundant_completion_text" {
					_, _ = io.WriteString(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":8,\"total_tokens\":18,\"completion_tokens_details\":{\"text_tokens\":8,\"reasoning_tokens\":0}}}\n\n")
				} else if scenario.name != "missing_usage" {
					_, _ = fmt.Fprintf(writer, "data: %s\n\n", gatewayUsage)
				}
				_, _ = io.WriteString(writer, "data: [DONE]\n\n")
			}))
			defer upstream.Close()
			code, response := fixture.call(t, "POST", "/api/platform/channels", fmt.Sprintf(
				`{"name":"onboard-test","base_url":%q,"secret":%q,"allowed_cidrs":["127.0.0.0/8"],"channel_kind":%q}`, upstream.URL+"/v1", "onboarding-fixture-key", scenario.kind), fixture.session, fixture.csrf)
			var created struct {
				Data struct {
					ID      string `json:"id"`
					Version string `json:"channel_version_id"`
				} `json:"data"`
			}
			if code != 200 || json.Unmarshal(response, &created) != nil || !canonicalUUID(created.Data.ID) || !canonicalUUID(created.Data.Version) || strings.Contains(string(response), "onboarding-fixture-key") {
				t.Fatalf("create channel: %d %s", code, response)
			}
			fixture.channel, fixture.version = created.Data.ID, created.Data.Version
			code, response = fixture.discover(t)
			var directory struct {
				Data catalog.DiscoveryView `json:"data"`
			}
			if code != 200 || json.Unmarshal(response, &directory) != nil || len(directory.Data.Models) != 1 {
				t.Fatalf("discover models: %d %s", code, response)
			}
			requestModel := "upstream-model"
			session, csrf := fixture.session, fixture.csrf
			switch scenario.name {
			case "stale":
				if _, err := fixture.server.Catalog.SaveChannel(ctx, directoryActor(t, fixture), fixture.channel, catalog.ChannelInput{Name: "rotated"}); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				if err := fixture.server.Catalog.RevokeCredential(ctx, directoryActor(t, fixture), fixture.channel, directory.Data.CredentialID); err != nil {
					t.Fatal(err)
				}
			case "undiscovered":
				requestModel = "unlisted-model"
			case "forbidden":
				var user string
				if err := fixture.pool.QueryRow(ctx, "SELECT user_id FROM memberships WHERE tenant_id=$1", fixture.tenant).Scan(&user); err != nil {
					t.Fatal(err)
				}
				session, csrf = authSession(t, fixture.server, fixture.pool, user, fixture.tenant, true, true)
			case "csrf":
				csrf = ""
			}
			payload := fmt.Sprintf(`{"expected_version":%q,"discovery_id":%q,"upstream_model":%q}`, fixture.version, directory.Data.ID, requestModel)
			query := url.Values{"expected_version": {fixture.version}, "discovery_id": {directory.Data.ID}, "upstream_model": {requestModel}}
			lookup := fixture.path("/onboarding-probe") + "?" + query.Encode()
			code, response = fixture.call(t, "GET", lookup, "", session, csrf)
			expectedLookupStatus := http.StatusNotFound
			if scenario.name == "forbidden" {
				expectedLookupStatus = http.StatusForbidden
			}
			if code != expectedLookupStatus {
				t.Fatalf("readback before probe: %d %s", code, response)
			}
			if scenario.name == "pending" {
				if _, _, err := fixture.server.Catalog.BeginGatewayOnboardingProbe(ctx, directoryActor(t, fixture), fixture.channel, catalog.GatewayOnboardingProbeInput{
					ExpectedVersion: fixture.version, DiscoveryID: directory.Data.ID, UpstreamModel: requestModel, OutputLimitField: "max_tokens",
				}); err != nil {
					t.Fatal(err)
				}
			}
			code, response = fixture.call(t, "POST", fixture.path("/onboarding-probe"), payload, session, csrf)
			if code != scenario.httpStatus || strings.Contains(string(response), "onboarding-fixture-key") || (scenario.wantCode != "" && !strings.Contains(string(response), `"code":"`+scenario.wantCode+`"`) && !strings.Contains(string(response), `"error_code":"`+scenario.wantCode+`"`)) {
				t.Fatalf("onboarding probe: %d %s", code, response)
			}
			var expected int
			if scenario.dispatched {
				expected = 1
			}
			if scenario.wantStatus != "" {
				var first, repeated struct {
					Data catalog.GatewayOnboardingProbe `json:"data"`
				}
				if err := json.Unmarshal(response, &first); err != nil || first.Data.Status != scenario.wantStatus || first.Data.CostStatus != "unknown" || first.Data.OK != (scenario.wantStatus == "passed") {
					t.Fatalf("invalid probe result: %s", response)
				}
				code, response = fixture.call(t, "POST", fixture.path("/onboarding-probe"), payload, session, csrf)
				if code != 200 || json.Unmarshal(response, &repeated) != nil || repeated != first {
					t.Fatalf("probe replay must read original result: %d %s", code, response)
				}
				code, response = fixture.call(t, "GET", lookup, "", session, csrf)
				if code != 200 || json.Unmarshal(response, &repeated) != nil || repeated != first {
					t.Fatalf("admin readback must return original result: %d %s", code, response)
				}
			}
			var attempts, results, bindings, requests, settlements int
			if err := fixture.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM gateway_onboarding_probes),
				(SELECT count(*) FROM gateway_onboarding_probe_results),
				(SELECT count(*) FROM model_bindings WHERE channel_id=$1),
				(SELECT count(*) FROM request_records),(SELECT count(*) FROM settlements)`, fixture.channel).Scan(&attempts, &results, &bindings, &requests, &settlements); err != nil {
				t.Fatal(err)
			}
			expectedAttempts := expected
			if scenario.name == "pending" {
				expectedAttempts = 1
			}
			if releases.Load() != int32(expected) || attempts != expectedAttempts || results != expected || bindings != 0 || requests != 0 || settlements != 0 {
				t.Fatalf("dispatch=%d attempts=%d results=%d bindings=%d requests=%d settlements=%d", releases.Load(), attempts, results, bindings, requests, settlements)
			}
		})
	}
}

func directoryActor(t *testing.T, fixture *discoveryFixture) string {
	t.Helper()
	var actor string
	if err := fixture.pool.QueryRow(context.Background(), "SELECT id FROM users WHERE platform_role='admin'").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	return actor
}
