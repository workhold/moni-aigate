package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

type qualityTestStats struct {
	Attempts         int               `json:"attempts"`
	Requests         int               `json:"requests"`
	Completed        int               `json:"completed"`
	Failed           int               `json:"failed"`
	Pending          int               `json:"pending"`
	FallbackRequests int               `json:"fallback_requests"`
	Streams          int               `json:"streams"`
	LatencySamples   int               `json:"latency_samples"`
	UsageSamples     int               `json:"usage_samples"`
	UsageGaps        int               `json:"usage_gaps"`
	Input            *string           `json:"input_tokens"`
	Output           *string           `json:"output_tokens"`
	Costs            map[string]string `json:"costs"`
	UnknownCosts     int               `json:"unknown_costs"`
}

type qualityTestChannel struct {
	ID      string           `json:"channel_id"`
	Kind    string           `json:"channel_kind"`
	Version string           `json:"version_id"`
	Current string           `json:"current_version"`
	Stats   qualityTestStats `json:"stats"`
}

type qualityTestResult struct {
	Window   string               `json:"window"`
	From     string               `json:"from"`
	To       string               `json:"to"`
	Summary  qualityTestStats     `json:"summary"`
	Channels []qualityTestChannel `json:"channels"`
	Models   []struct {
		Name  string           `json:"upstream_model"`
		Stats qualityTestStats `json:"stats"`
	} `json:"models"`
}

const qualityTestPath = "/api/platform/gateway-monitor/upstream"

func readTestQuality(t *testing.T, server *Server, session string, filters url.Values) qualityTestResult {
	t.Helper()
	response := authHTTP(t, server, http.MethodGet, qualityTestPath+"?"+filters.Encode(), session, "", "", nil)
	requireAuthStatus(t, response, http.StatusOK)
	for _, field := range []string{"credential_id", "base_url", "request_hmac", "supplier_quantities_canonical", "ciphertext"} {
		if bytes.Contains(response.Body.Bytes(), []byte(field)) {
			t.Fatalf("quality response exposed %s", field)
		}
	}
	var result qualityTestResult
	if err := json.Unmarshal(authData(t, response), &result); err != nil {
		t.Fatal(err)
	}
	if result.Channels == nil || result.Models == nil || result.From == "" || result.To == "" {
		t.Fatalf("incomplete result: %+v", result)
	}
	return result
}

func (reading qualityTestResult) drill(t *testing.T, server *Server, session string, row qualityTestChannel, model, status string) []channelRequestAttempt {
	t.Helper()
	query := url.Values{"version_id": {row.Version}, "from": {reading.From}, "to": {reading.To}, "model": {model}}
	if status != "" {
		query.Set("status", status)
	}
	path := channelRequestHistoryPath(row.ID, "request-attempts", query)
	response := authHTTP(t, server, http.MethodGet, path, session, "", "", nil)
	return readChannelRequestHistoryPage[channelRequestAttempt](t, response).Data
}

func TestUpstreamQualityDirectVersionsAndAccess(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	admin, _ := probeAdmin(t, fixture)
	finance, _ := authUser(t, fixture.server, fixture.pool, "finance_operator")
	financialSession, _ := authSession(t, fixture.server, fixture.pool, finance, "", true, false)
	get := func(session, suffix string, status int) {
		t.Helper()
		requireAuthStatus(t, authHTTP(t, fixture.server, http.MethodGet, qualityTestPath+suffix, session, "", "", nil), status)
	}
	get("", "", http.StatusUnauthorized)
	get(financialSession, "", http.StatusForbidden)
	version := uuid.NewString()
	get("", "?version_id="+version, http.StatusUnauthorized)
	get(financialSession, "?version_id="+version, http.StatusForbidden)
	for _, suffix := range []string{
		"?window=2d", "?window=24h&window=1h", "?model=", "?model=%00",
		"?channel_id=1", "?channel_kind=foo", "?to=bad", "?other=x",
		"?version_id=", "?version_id=bad", "?version_id=" + uuid.Nil.String(),
		"?version_id=" + version + "&version_id=" + version,
		"?to=2026-01-01T00:00:00.123456001Z", "?window=05m", "?window=9m",
	} {
		get(admin, suffix, http.StatusBadRequest)
	}
	for _, window := range []string{"5m", "10m"} {
		requireAuthStatus(t, authHTTP(t, fixture.server, http.MethodGet,
			"/api/platform/gateway-monitor/requests?window="+window, admin, "", "", nil), http.StatusBadRequest)
	}
	empty := readTestQuality(t, fixture.server, admin, nil)
	if empty.Window != "24h" || empty.Summary.Attempts != 0 || len(empty.Channels) != 1 || len(empty.Models) != 0 {
		t.Fatalf("empty current version: %+v", empty)
	}
	response := fixture.request(t, t.Context(), false, false)
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("direct HTTP %d", response.StatusCode)
	}
	requestID := response.Header.Get("X-Request-ID")
	channel := empty.Channels[0]
	var actor string
	if err := fixture.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE platform_role='admin'").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	_, next, err := fixture.server.Catalog.SaveChannelWithVersion(t.Context(), actor, channel.ID, catalog.ChannelInput{Status: "disabled"})
	if err != nil {
		t.Fatal(err)
	}
	reading := readTestQuality(t, fixture.server, admin, url.Values{"window": {"15m"}, "channel_kind": {"direct"}})
	if len(reading.Channels) != 2 || len(reading.Models) != 1 || reading.Models[0].Name != "provider-model" || reading.Models[0].Stats.Completed != 1 {
		t.Fatalf("version/model attribution: %+v", reading)
	}
	query := url.Values{"channel_id": {channel.ID}, "model": {"provider-model"}, "window": {"15m"}, "to": {reading.To}}
	filtered := readTestQuality(t, fixture.server, admin, query)
	stats := filtered.Summary
	if len(filtered.Channels) != 1 || filtered.Channels[0].Version != channel.Version || filtered.Channels[0].Current != next ||
		stats.Attempts != 1 || stats.Completed != 1 || stats.UsageSamples != 1 || stats.Input == nil || *stats.Input != "10" ||
		stats.Output == nil || *stats.Output != "5" || stats.LatencySamples != 0 || stats.UnknownCosts != 1 {
		t.Fatalf("direct totals: %+v", filtered)
	}
	records := filtered.drill(t, fixture.server, admin, filtered.Channels[0], "provider-model", "")
	if len(records) != 1 || records[0].RequestID != requestID || records[0].ChannelVersionID != channel.Version {
		t.Fatalf("wrong historical attempt: %+v", records)
	}
	query.Set("to", records[0].CreatedAt.Truncate(time.Millisecond).Format(time.RFC3339Nano))
	if before := readTestQuality(t, fixture.server, admin, query); before.Summary.Attempts != 0 {
		t.Fatal("attempt leaked past upper bound")
	}
	query.Set("to", reading.To)
	query.Set("model", "provider")
	if missed := readTestQuality(t, fixture.server, admin, query); len(missed.Channels) != 0 || missed.Summary.Attempts != 0 || fixture.posts.Load() != 1 {
		t.Fatal("partial model match or upstream side effect")
	}
}

func TestUpstreamQualityFallback(t *testing.T) {
	reject := func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusTooManyRequests) }
	fixture := newGatewayFixture(t, []http.HandlerFunc{reject, gatewaySuccess(t)}, []int{http.StatusTooManyRequests})
	response := fixture.request(t, t.Context(), false, false)
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	fixture.assertSettled(t, id, 2)
	admin, _ := probeAdmin(t, fixture)
	reading := readTestQuality(t, fixture.server, admin, nil)
	stats := reading.Summary
	if stats.Attempts != 2 || stats.Requests != 1 || stats.Completed != 1 || stats.Failed != 1 || stats.FallbackRequests != 1 ||
		stats.UsageSamples != 1 || stats.UsageGaps != 0 || stats.Costs["CNY"] != "0" || len(reading.Channels) != 2 || len(reading.Models) != 1 {
		t.Fatalf("fallback totals: %+v", reading)
	}
	for _, row := range reading.Channels {
		failed := reading.drill(t, fixture.server, admin, row, "provider-model", "quality_failed")
		if len(failed) != row.Stats.Failed || len(failed) != row.Stats.FallbackRequests || len(failed) == 1 && (failed[0].Sequence != 1 || failed[0].RequestID != id) {
			t.Fatalf("failure drill: %+v %+v", row, failed)
		}
		isolated := readTestQuality(t, fixture.server, admin, url.Values{"channel_id": {row.ID}, "to": {reading.To}})
		if isolated.Summary.FallbackRequests != row.Stats.Failed || isolated.Summary.Attempts != 1 {
			t.Fatalf("lost cross-channel recovery: %+v", isolated)
		}
		if len(failed) == 1 {
			if row.Stats.Pending != 0 || row.Stats.Costs["CNY"] != "0" {
				t.Fatal("confirmed rejection should be known zero")
			}
			authExec(t, fixture.pool, `INSERT INTO attempt_cost_components(tenant_id,attempt_id,component_id,layer,source,source_event_id,revision,currency,basis,as_of,evidence_ref)
				VALUES($1,$2,'extra','inner','fixture','extra',1,'USD','unknown',clock_timestamp(),'private-ref')`, fixture.tenant, failed[0].ID)
			changed := readTestQuality(t, fixture.server, admin, url.Values{"channel_id": {row.ID}, "to": {reading.To}})
			pending := changed.drill(t, fixture.server, admin, row, "provider-model", "pending")
			if changed.Summary.Pending != 1 || changed.Summary.UnknownCosts != 1 || len(pending) != 1 || pending[0].ID != failed[0].ID {
				t.Fatal("inner-only cost gap did not appear in pending drill-down")
			}
		}
	}
	if fixture.posts.Load() != 2 {
		t.Fatal("reading quality generated more attempts")
	}
}

func TestUpstreamQualityAlertVersionAndWindow(t *testing.T) {
	ctx := t.Context()
	reject := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }
	f := newGatewayFixture(t, []http.HandlerFunc{reject, gatewaySuccess(t)}, []int{http.StatusTooManyRequests})
	admin, _ := probeAdmin(t, f)
	observer, _ := authUser(t, f.server, f.pool, "platform_observer")
	session, _ := authSession(t, f.server, f.pool, observer, "", true, false)
	request := func() string {
		t.Helper()
		response := f.request(t, ctx, false, false)
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("customer HTTP %d", response.StatusCode)
		}
		return response.Header.Get("X-Request-ID")
	}
	original := request()
	channels := probeChannels(t, f)
	other, channel := channels[0], channels[1]
	var actor, previous string
	var created time.Time
	if err := f.pool.QueryRow(ctx, `SELECT u.id,a.channel_version_id,a.created_at
		FROM users u CROSS JOIN upstream_attempts a
		WHERE u.platform_role='admin' AND a.channel_id=$1 AND a.request_id=$2`, channel, original).Scan(&actor, &previous, &created); err != nil {
		t.Fatal(err)
	}
	_, current, err := f.server.Catalog.SaveChannelWithVersion(ctx, actor, channel, catalog.ChannelInput{Name: "updated"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.server.Catalog.Publish(ctx, actor, f.model, 1, []catalog.BindingInput{{
		ChannelID: channel, UpstreamModel: "provider-model", Priority: 1, Weight: 1, MaxInflight: 4,
	}}); err != nil {
		t.Fatal(err)
	}
	latest := request()
	all := readTestQuality(t, f.server, admin, url.Values{"model": {"provider-model"}})
	if all.Summary.Attempts != 3 || len(all.Channels) != 3 || len(all.Models) != 1 {
		t.Fatalf("expected the same model across three versions: %+v", all)
	}
	for _, test := range []struct{ version, window, request string }{
		{previous, "5m", original}, {current, "10m", latest},
	} {
		query := url.Values{"version_id": {test.version}, "window": {test.window}, "model": {"provider-model"}}
		got := readTestQuality(t, f.server, session, query)
		span, err := time.ParseDuration(test.window)
		if err != nil || parseChannelAttemptTime(got.To).Sub(parseChannelAttemptTime(got.From)) != span {
			t.Fatalf("window %s returned %s to %s", test.window, got.From, got.To)
		}
		if got.Window != test.window || len(got.Channels) != 1 || got.Channels[0].Version != test.version ||
			got.Channels[0].ID != channel || got.Channels[0].Current != current || len(got.Models) != 1 ||
			got.Models[0].Name != "provider-model" {
			t.Fatalf("version scope: %+v", got)
		}
		for _, stats := range []qualityTestStats{got.Summary, got.Channels[0].Stats, got.Models[0].Stats} {
			if stats.Attempts != 1 || stats.Completed != 1 || stats.Failed != 0 || stats.Input == nil || *stats.Input != "10" ||
				stats.Output == nil || *stats.Output != "5" || stats.UnknownCosts != 1 || len(stats.Costs) != 0 {
				t.Fatalf("cross-version facts: %+v", stats)
			}
		}
		if records := got.drill(t, f.server, session, got.Channels[0], "provider-model", ""); len(records) != 1 || records[0].RequestID != test.request {
			t.Fatalf("wrong version in call history: %+v", records)
		}
	}
	for _, query := range []url.Values{
		{"version_id": {uuid.NewString()}},
		{"version_id": {previous}, "channel_id": {other}},
		{"version_id": {previous}, "channel_kind": {"new_api"}},
		{"version_id": {previous}, "model": {"Provider-model"}},
	} {
		got := readTestQuality(t, f.server, admin, query)
		if len(got.Channels) != 0 || len(got.Models) != 0 || got.Summary.Attempts != 0 || got.Summary.Input != nil || len(got.Summary.Costs) != 0 {
			t.Fatalf("conflicting filters %v leaked data: %+v", query, got)
		}
	}
	query := url.Values{"version_id": {previous}, "channel_id": {channel}, "channel_kind": {"direct"}, "window": {"5m"}}
	for _, bound := range []struct {
		to       time.Time
		attempts int
	}{
		{created, 0}, {created.Add(time.Microsecond), 1},
		{created.Add(5 * time.Minute), 1}, {created.Add(5*time.Minute + time.Microsecond), 0},
	} {
		query.Set("to", bound.to.Format(time.RFC3339Nano))
		got := readTestQuality(t, f.server, session, query)
		if !parseChannelAttemptTime(got.To).Equal(bound.to) || !parseChannelAttemptTime(got.From).Equal(bound.to.Add(-5*time.Minute)) ||
			got.Summary.Attempts != bound.attempts || len(got.Models) != bound.attempts || len(got.Channels) != 1 || got.Channels[0].Version != previous {
			t.Fatalf("incorrect half-open window ending %s: %+v", bound.to, got)
		}
		records := got.drill(t, f.server, session, got.Channels[0], "provider-model", "")
		if len(records) != bound.attempts {
			t.Fatalf("quality and history disagree for %s: %+v", bound.to, records)
		}
	}
	if f.posts.Load() != 3 {
		t.Fatal("reading alert scope generated extra calls")
	}
}
