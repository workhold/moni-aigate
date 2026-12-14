package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/testsupport/meterquote"
	"github.com/moni-ai/moni-aigate/internal/testsupport/mockupstream"
)

func TestPlatformRequestLookupInterruptedStreamMissingUsage(t *testing.T) {
	const mockSecret = "lookup-local-mock-fixture"
	mock, err := mockupstream.New(mockupstream.Config{Candidates: map[string]mockupstream.Candidate{
		"lookup": {Secret: mockSecret, Models: []string{"provider-model"}, OutputTokens: 8},
	}}, mockupstream.Options{AllowDirectives: true})
	if err != nil {
		t.Fatal(err)
	}
	drop := func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/c/lookup" + r.URL.Path
		r.Header.Set("Authorization", "Bearer "+mockSecret)
		mock.Handler().ServeHTTP(w, r)
	}
	f := newGatewayFixture(t, []http.HandlerFunc{drop, gatewayStream(t, true)}, nil)
	body := `{"model":"retail-model","messages":[{"role":"user","content":"查单验收 [[mock:fault=drop_after_events:2]]"}],"max_tokens":16,"stream":true}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+f.token)
	response, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := io.ReadAll(io.LimitReader(response.Body, 102400))
	_ = response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Contains(wire, []byte("stream_failed")) ||
		bytes.Contains(wire, []byte("data: [DONE]")) {
		t.Fatalf("interrupted stream returned HTTP %d without the expected failure marker or with a success marker", response.StatusCode)
	}
	admin, _ := authUser(t, f.server, f.pool, "admin")
	raw, _ := authSession(t, f.server, f.pool, admin, "", true, false)
	lookup := authHTTP(t, f.server, http.MethodGet, "/api/platform/requests/"+id, raw, "", "", nil)
	requireAuthStatus(t, lookup, http.StatusOK)
	var result requestLookup
	if err = json.Unmarshal(authData(t, lookup), &result); err != nil {
		t.Fatal(err)
	}
	if result.RequestID != id || result.BillingStatus != "pending_reconciliation" || result.Status != "failed" ||
		result.ProtocolOutcome == nil || *result.ProtocolOutcome != "failed" || result.RouteRevision == nil ||
		string(result.Settlement) != "null" || len(result.Attempts) != 1 || f.posts.Load() != 1 {
		t.Fatalf("interrupted stream lost its failed/pending distinction or dispatched again: %+v", result)
	}
	attempt := result.Attempts[0]
	if !bytes.Contains(attempt.Usage, []byte(`"status":"missing"`)) || !bytes.Contains(attempt.Cost, []byte(`"amount":null`)) ||
		!bytes.Contains(attempt.Cost, []byte(`"status":"unknown"`)) || attempt.ChannelVersionID == nil || !canonicalUUID(*attempt.ChannelVersionID) {
		t.Fatalf("interrupted attempt lost its unknown usage, cost or version: %+v", attempt)
	}
	quality := readTestQuality(t, f.server, raw, url.Values{"model": {"provider-model"}})
	stats := quality.Summary
	if stats.Failed != 1 || stats.Pending != 1 || stats.Streams != 1 || stats.UsageGaps != 1 || stats.Input != nil || stats.Output != nil ||
		stats.UnknownCosts != 1 || len(stats.Costs) != 0 || len(quality.Channels) != 1 {
		t.Fatalf("interrupted stream quality: %+v", quality)
	}
	for _, status := range []string{"quality_failed", "pending"} {
		rows := quality.drill(t, f.server, raw, quality.Channels[0], "provider-model", status)
		if len(rows) != 1 || rows[0].RequestID != id || rows[0].ID != attempt.ID || f.posts.Load() != 1 {
			t.Fatalf("%s failed to recover interrupted attempt", status)
		}
	}
}

func TestPlatformRequestLookupActualNewAPIRelay(t *testing.T) {
	baseURL := os.Getenv("AIGATE_LOOKUP_NEW_API_BASE_URL")
	tokenFile := os.Getenv("AIGATE_LOOKUP_NEW_API_TOKEN_FILE")
	if baseURL == "" && tokenFile == "" {
		t.Skip("local real New API fixture is opt-in")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil || tokenFile == "" {
		t.Fatal("set the local New API base URL and fixture token file")
	}
	token, err := os.ReadFile(tokenFile)
	if err != nil || len(bytes.TrimSpace(token)) == 0 {
		t.Fatal("New API fixture token is unavailable")
	}
	ctx := t.Context()
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	statusRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	status, err := client.Do(statusRequest)
	if err != nil {
		t.Fatal("local New API status is unavailable")
	}
	var metadata struct {
		Success bool
		Data    struct{ Version string }
	}
	err = json.NewDecoder(io.LimitReader(status.Body, 102400)).Decode(&metadata)
	_ = status.Body.Close()
	if err != nil || status.StatusCode != http.StatusOK || !metadata.Success || metadata.Data.Version == "" {
		t.Fatal("local New API did not identify its version")
	}

	f := newRelayFixture(t)
	const upstreamModel = "qa-compose-chat"
	channel, err := f.server.Catalog.SaveChannel(ctx, f.operator, "", catalog.ChannelInput{
		Name: "actual-new-api-lookup", BaseURL: baseURL + "/v1", Secret: strings.TrimSpace(string(token)), Region: "global",
		ChannelKind: "new_api", AllowedCIDRs: []string{"127.0.0.1/32"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rate := int64(500000)
	meterquote.PublishCost(t, ctx, f.pool, meterquote.CostPrice{
		ChannelID: channel, UpstreamModel: upstreamModel, ModelID: f.model, Actor: f.approver,
		Basis: "contract", InputRate: &rate, OutputRate: &rate, EffectiveAt: time.Now().Add(-time.Hour),
	})
	revision := f.publish(t, catalog.BindingInput{ChannelID: channel, UpstreamModel: upstreamModel, Weight: 1, MaxInflight: 1})
	customerBody := `{"model":"retail-model","messages":[{"role":"user","content":"lookup relay verification"}],"max_tokens":8,"stream":true,"stream_options":{"include_usage":true}}`
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, f.http.URL+"/v1/chat/completions", strings.NewReader(customerBody))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+f.token)
	response, err := f.http.Client().Do(r)
	if err != nil {
		t.Fatal("aigate could not complete local relay request")
	}
	wire, err := io.ReadAll(io.LimitReader(response.Body, 102400))
	_ = response.Body.Close()
	requestID := response.Header.Get("X-Request-ID")
	if err != nil || response.StatusCode != http.StatusOK || !canonicalUUID(requestID) ||
		!bytes.Contains(wire, []byte("data: [DONE]")) {
		t.Fatalf("relay did not complete and provide a request ID: HTTP %d, final marker %v", response.StatusCode, bytes.Contains(wire, []byte("data: [DONE]")))
	}
	attempts, settled, actualRevision := f.requestFacts(t, requestID)
	if attempts != 1 || !settled || actualRevision != revision {
		t.Fatalf("relay facts attempts=%d settled=%t revision=%d want %d", attempts, settled, actualRevision, revision)
	}
	raw, _ := authSession(t, f.server, f.pool, f.approver, "", true, false)
	rec := authHTTP(t, f.server, http.MethodGet, "/api/platform/requests/"+requestID+"?tenant_id="+f.tenant, raw, "", "", nil)
	requireAuthStatus(t, rec, http.StatusOK)
	var lookup requestLookup
	if err = json.Unmarshal(authData(t, rec), &lookup); err != nil {
		t.Fatal(err)
	}
	if lookup.RequestID != requestID || lookup.TenantID != f.tenant || lookup.ModelID != f.model ||
		lookup.Status != "succeeded" || lookup.BillingStatus != "settled" || lookup.RouteRevision == nil ||
		*lookup.RouteRevision != strconv.FormatInt(revision, 10) || len(lookup.Attempts) != 1 {
		t.Fatalf("lookup did not match the settled relay request %s", requestID)
	}
	attempt := lookup.Attempts[0]
	if attempt.ChannelKind == nil || *attempt.ChannelKind != "new_api" || attempt.IntegrationMode == nil || *attempt.IntegrationMode != "external_relay" ||
		attempt.ChannelID == nil || *attempt.ChannelID != channel || attempt.UpstreamModel == nil || *attempt.UpstreamModel != upstreamModel ||
		attempt.ChannelVersionID == nil || !canonicalUUID(*attempt.ChannelVersionID) {
		t.Fatal("lookup did not preserve the real downstream route and version")
	}
	type lookupUsage struct {
		Status     string
		Quantities []struct {
			Dimension string
			Unit      string
			Quantity  string
		}
	}
	var retail, supplier lookupUsage
	var cost struct {
		Status, Amount, Currency, Source string
	}
	var settlement struct {
		Charged string `json:"charged_amount"`
	}
	if err = json.Unmarshal(lookup.Usage, &retail); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(attempt.Usage, &supplier); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(attempt.Cost, &cost); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(lookup.Settlement, &settlement); err != nil {
		t.Fatal(err)
	}
	quantities := func(v lookupUsage) (int64, int64) {
		t.Helper()
		if v.Status != "confirmed_final" || len(v.Quantities) != 2 {
			t.Fatalf("missing final quantity evidence: %+v", v)
		}
		in, inErr := strconv.ParseInt(v.Quantities[0].Quantity, 10, 64)
		out, outErr := strconv.ParseInt(v.Quantities[1].Quantity, 10, 64)
		if v.Quantities[0].Dimension != "text_input_token" || v.Quantities[1].Dimension != "text_output_token" ||
			v.Quantities[0].Unit != "token" || v.Quantities[1].Unit != "token" || inErr != nil || outErr != nil || in <= 0 || out <= 0 {
			t.Fatalf("invalid final quantity vector: %+v", v)
		}
		return in, out
	}
	input, output := quantities(retail)
	supplierInput, supplierOutput := quantities(supplier)
	wantCost := strconv.FormatInt((supplierInput+supplierOutput+1)/2, 10)
	wantCharge := strconv.FormatInt(input+2*output, 10)
	if input != supplierInput || output != supplierOutput || cost.Status != "contract" || cost.Currency != "CNY" ||
		cost.Source != "finalization" || cost.Amount != wantCost || settlement.Charged != wantCharge {
		t.Fatalf("unexpected measured cost or charge: usage=%d/%d supplier=%d/%d cost=%+v charge=%s", input, output, supplierInput, supplierOutput, cost, settlement.Charged)
	}
	viewer, _ := authUser(t, f.server, f.pool, "admin")
	session, _ := authSession(t, f.server, f.pool, viewer, "", true, false)
	quality := readTestQuality(t, f.server, session, url.Values{"channel_kind": {"new_api"}, "model": {upstreamModel}})
	stats := quality.Summary
	if stats.Attempts != 1 || stats.Completed != 1 || stats.Streams != 1 || stats.LatencySamples != 1 || stats.UsageSamples != 1 ||
		stats.Input == nil || *stats.Input != strconv.FormatInt(supplierInput, 10) || stats.Output == nil || *stats.Output != strconv.FormatInt(supplierOutput, 10) ||
		stats.Costs["CNY"] != wantCost || stats.UnknownCosts != 0 || len(quality.Channels) != 1 || quality.Channels[0].Version != *attempt.ChannelVersionID ||
		len(quality.Models) != 1 || quality.Models[0].Stats.Completed != 1 {
		t.Fatalf("New API quality did not match measured attempt: %+v", quality)
	}
	rows := quality.drill(t, f.server, session, quality.Channels[0], upstreamModel, "")
	if len(rows) != 1 || rows[0].RequestID != requestID || rows[0].ID != attempt.ID {
		t.Fatal("New API quality lost attempt identity")
	}
	t.Logf("local New API %s request %s: one attempt, input=%d output=%d cost=%s micro-CNY charge=%s micro-COIN",
		metadata.Data.Version, requestID, input, output, cost.Amount, settlement.Charged)
}
