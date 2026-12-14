package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type requestImpactPage struct {
	Data struct {
		Window        string                     `json:"window"`
		ObservedAt    string                     `json:"observed_at"`
		StartedAt     string                     `json:"started_at"`
		From          string                     `json:"from"`
		BucketSeconds int                        `json:"bucket_seconds"`
		Summary       map[string]json.RawMessage `json:"summary"`
		Series        []struct {
			From       string `json:"from"`
			To         string `json:"to"`
			Total      int64  `json:"total"`
			InProgress int64  `json:"in_progress"`
			Completed  int64  `json:"completed"`
			Rejected   int64  `json:"rejected"`
			Failed     int64  `json:"failed"`
			Cancelled  int64  `json:"cancelled"`
			Unknown    int64  `json:"unknown"`
		} `json:"series"`
	} `json:"data"`
	RequestID string `json:"request_id"`
}

func requestImpactGet(t *testing.T, f *gatewayFixture, session, suffix string) (int, []byte) {
	t.Helper()
	response := keyPolicyHTTP(t, f.http.Config.Handler, http.MethodGet, "/api/platform/gateway-monitor/requests"+suffix, "", session, "", "", "", nil)
	return response.Code, response.Body.Bytes()
}

func decodeRequestImpact(t *testing.T, f *gatewayFixture, session, suffix string) requestImpactPage {
	t.Helper()
	status, raw := requestImpactGet(t, f, session, suffix)
	if status != http.StatusOK {
		t.Fatalf("request impact HTTP=%d body=%s", status, raw)
	}
	var page requestImpactPage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&page); err != nil || page.RequestID == "" || page.Data.Summary == nil || page.Data.Series == nil {
		t.Fatalf("invalid request impact response: %v %s", err, raw)
	}
	for _, value := range []string{page.Data.ObservedAt, page.Data.StartedAt, page.Data.From} {
		if _, err := time.Parse(time.RFC3339Nano, value); err != nil || !strings.HasSuffix(value, "Z") {
			t.Fatalf("non-UTC request impact time %q", value)
		}
	}
	return page
}

func requestImpactCount(t *testing.T, page requestImpactPage, name string) int64 {
	t.Helper()
	raw, ok := page.Data.Summary[name]
	if !ok {
		t.Fatalf("summary omitted %s: %+v", name, page.Data.Summary)
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
		t.Fatalf("summary %s is not a non-negative integer: %s", name, raw)
	}
	return value
}

func requestImpactAssertSummary(t *testing.T, page requestImpactPage, expected map[string]int64) {
	t.Helper()
	for name, value := range expected {
		if got := requestImpactCount(t, page, name); got != value {
			t.Errorf("summary %s=%d want %d", name, got, value)
		}
	}
	for _, item := range page.Data.Series {
		from, fromErr := time.Parse(time.RFC3339Nano, item.From)
		to, toErr := time.Parse(time.RFC3339Nano, item.To)
		if fromErr != nil || toErr != nil || !to.After(from) {
			t.Fatalf("invalid series time: %+v", item)
		}
		if item.Total != item.InProgress+item.Completed+item.Rejected+item.Failed+item.Cancelled+item.Unknown {
			t.Fatalf("series total does not partition outcomes: %+v", item)
		}
	}
}

func requestImpactCustomer(t *testing.T, f *gatewayFixture, body string) *http.Response {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+f.token)
	response, err := f.http.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestRequestImpactHTTPAuthorizationValidationAndReadOnly(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	admin, _ := probeAdmin(t, f)
	var ordinary string
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE platform_role='none' LIMIT 1").Scan(&ordinary); err != nil {
		t.Fatal(err)
	}
	ordinarySession, _ := authSession(t, f.server, f.pool, ordinary, "", true, false)
	var financeOperator, financeApprover string
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE platform_role='finance_operator'").Scan(&financeOperator); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE platform_role='finance_approver'").Scan(&financeApprover); err != nil {
		t.Fatal(err)
	}
	financeOperatorSession, _ := authSession(t, f.server, f.pool, financeOperator, "", true, false)
	financeApproverSession, _ := authSession(t, f.server, f.pool, financeApprover, "", true, false)
	for _, test := range []struct {
		session string
		suffix  string
		status  int
	}{
		{"", "", http.StatusUnauthorized},
		{ordinarySession, "", http.StatusForbidden},
		{financeOperatorSession, "", http.StatusForbidden},
		{financeApproverSession, "", http.StatusForbidden},
		{admin, "?window=2h", http.StatusBadRequest},
		{admin, "?window=24h&window=24h", http.StatusBadRequest},
		{admin, "?window=24h&unknown=true", http.StatusBadRequest},
		{admin, "?window=24h%26window=1h", http.StatusBadRequest},
	} {
		status, _ := requestImpactGet(t, f, test.session, test.suffix)
		if status != test.status {
			t.Errorf("GET %s with session status=%d want=%d", test.suffix, status, test.status)
		}
	}
	var beforeRequests, beforeAttempts, beforeSettlements int
	if err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM request_records),(SELECT count(*) FROM upstream_attempts),(SELECT count(*) FROM settlements)`).Scan(&beforeRequests, &beforeAttempts, &beforeSettlements); err != nil {
		t.Fatal(err)
	}
	page := decodeRequestImpact(t, f, admin, "?window=15m")
	requestImpactAssertSummary(t, page, map[string]int64{
		"total": 0, "in_progress": 0, "completed": 0, "rejected": 0, "failed": 0, "cancelled": 0, "unknown": 0,
		"auth_rejected": 0, "limited": 0, "budget_rejected": 0, "invalid_request": 0,
		"no_channel": 0, "timeout": 0, "write_failed": 0, "stream_failed": 0, "billing_pending": 0, "upstream_failed": 0, "platform_failed": 0,
		"without_attempt": 0, "not_sent": 0, "cache_hits": 0, "fallback_completed": 0, "protocol_completed": 0,
	})
	if page.Data.Window != "15m" || page.Data.BucketSeconds != 60 || len(page.Data.Series) < 1 || f.posts.Load() != 0 {
		t.Fatalf("empty request impact changed state: %+v upstream=%d", page.Data, f.posts.Load())
	}
	var afterRequests, afterAttempts, afterSettlements int
	if err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM request_records),(SELECT count(*) FROM upstream_attempts),(SELECT count(*) FROM settlements)`).Scan(&afterRequests, &afterAttempts, &afterSettlements); err != nil {
		t.Fatal(err)
	}
	if beforeRequests != afterRequests || beforeAttempts != afterAttempts || beforeSettlements != afterSettlements {
		t.Fatalf("impact read wrote business facts: before=%d/%d/%d after=%d/%d/%d", beforeRequests, beforeAttempts, beforeSettlements, afterRequests, afterAttempts, afterSettlements)
	}
}

func TestRequestImpactHTTPNoChannelAndRateLimit(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	admin, _ := probeAdmin(t, f)
	unauthorizedRequest, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/v1/chat/completions", strings.NewReader(`{"model":"retail-model","messages":[{"role":"user","content":"auth"}],"max_tokens":20}`))
	if err != nil {
		t.Fatal(err)
	}
	unauthorizedResponse, err := f.http.Client().Do(unauthorizedRequest)
	if err != nil {
		t.Fatal(err)
	}
	unauthorizedBody, _ := io.ReadAll(unauthorizedResponse.Body)
	_ = unauthorizedResponse.Body.Close()
	if unauthorizedResponse.StatusCode != http.StatusUnauthorized || !strings.Contains(string(unauthorizedBody), "invalid_credentials") {
		t.Fatalf("unauthorized request status=%d body=%s", unauthorizedResponse.StatusCode, unauthorizedBody)
	}
	if _, err = f.pool.Exec(t.Context(), "UPDATE channels SET enabled=false"); err != nil {
		t.Fatal(err)
	}
	noChannel := requestImpactCustomer(t, f, `{"model":"retail-model","messages":[{"role":"user","content":"no channel"}],"max_tokens":20}`)
	noChannelBody, _ := io.ReadAll(noChannel.Body)
	_ = noChannel.Body.Close()
	if noChannel.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(noChannelBody), "no_available_channel") {
		t.Fatalf("no-channel request status=%d body=%s", noChannel.StatusCode, noChannelBody)
	}
	if _, err = f.pool.Exec(t.Context(), "UPDATE channels SET enabled=true"); err != nil {
		t.Fatal(err)
	}
	keyRuntimePut(t, f, "1", 1, 1, 1)
	first := f.request(t, t.Context(), false, false)
	_, _ = io.ReadAll(first.Body)
	_ = first.Body.Close()
	second := f.request(t, t.Context(), false, false)
	secondBody, _ := io.ReadAll(second.Body)
	_ = second.Body.Close()
	if first.StatusCode != http.StatusOK || second.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(secondBody), "rate_limited") {
		t.Fatalf("rate-limited requests: first=%d second=%d body=%s", first.StatusCode, second.StatusCode, secondBody)
	}
	page := decodeRequestImpact(t, f, admin, "?window=1h")
	requestImpactAssertSummary(t, page, map[string]int64{
		"total": 4, "completed": 1, "rejected": 2, "failed": 1, "auth_rejected": 1, "limited": 1, "no_channel": 1, "without_attempt": 3,
		"fallback_completed": 0, "cache_hits": 0,
	})
}

func TestRequestImpactHTTPFallbackCacheAndUnconfirmedStream(t *testing.T) {
	failed := func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusTooManyRequests)
	}
	fallback := newGatewayFixture(t, []http.HandlerFunc{failed, gatewaySuccess(t)}, []int{http.StatusTooManyRequests})
	admin, _ := probeAdmin(t, fallback)
	response := fallback.request(t, t.Context(), false, false)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("fallback HTTP=%d", response.StatusCode)
	}
	_, _ = io.ReadAll(response.Body)
	_ = response.Body.Close()
	page := decodeRequestImpact(t, fallback, admin, "?window=24h")
	requestImpactAssertSummary(t, page, map[string]int64{"total": 1, "completed": 1, "fallback_completed": 1, "protocol_completed": 1})

	cache := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	enableGatewayExactCache(t, cache)
	admin, _ = probeAdmin(t, cache)
	first := cache.request(t, t.Context(), false, false)
	second := cache.request(t, t.Context(), false, false)
	_, _ = io.ReadAll(first.Body)
	_, _ = io.ReadAll(second.Body)
	_ = first.Body.Close()
	_ = second.Body.Close()
	if first.StatusCode != http.StatusOK || second.StatusCode != http.StatusOK || cache.posts.Load() != 1 {
		t.Fatalf("cache requests first=%d second=%d upstream=%d", first.StatusCode, second.StatusCode, cache.posts.Load())
	}
	page = decodeRequestImpact(t, cache, admin, "?window=24h")
	requestImpactAssertSummary(t, page, map[string]int64{"total": 2, "completed": 2, "cache_hits": 1, "protocol_completed": 1})

	stream := newGatewayFixture(t, []http.HandlerFunc{gatewayStream(t, false)}, nil)
	admin, _ = probeAdmin(t, stream)
	response = stream.request(t, t.Context(), true, true)
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || strings.Contains(string(body), "[DONE]") || !strings.Contains(string(body), "billing_pending") {
		t.Fatalf("unconfirmed stream status=%d body=%s", response.StatusCode, body)
	}
	page = decodeRequestImpact(t, stream, admin, "?window=24h")
	requestImpactAssertSummary(t, page, map[string]int64{"total": 1, "failed": 1, "billing_pending": 1, "protocol_completed": 1})
}

func TestRequestImpactHTTPStreamFailureAndNoUpstreamRead(t *testing.T) {
	stream := newGatewayFixture(t, []http.HandlerFunc{func(writer http.ResponseWriter, request *http.Request) {
		gatewayValidateUpstream(t, request)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: "+gatewayContent+"\n\n")
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
	}}, nil)
	admin, _ := probeAdmin(t, stream)
	response := stream.request(t, t.Context(), true, true)
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), "stream_failed") || strings.Contains(string(body), "[DONE]") {
		t.Fatalf("stream failure status=%d body=%s", response.StatusCode, body)
	}
	posts := stream.posts.Load()
	page := decodeRequestImpact(t, stream, admin, "?window=24h")
	requestImpactAssertSummary(t, page, map[string]int64{"total": 1, "failed": 1, "stream_failed": 1, "protocol_completed": 0})
	if stream.posts.Load() != posts {
		t.Fatalf("impact read dispatched upstream: before=%d after=%d", posts, stream.posts.Load())
	}
}

func TestRequestImpactHTTPWindowAndRequestID(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	admin, _ := probeAdmin(t, f)
	for _, suffix := range []string{"?window=15m%20", "?window=24h&window=1h", "?window=15m&x=1", "?window="} {
		status, body := requestImpactGet(t, f, admin, suffix)
		if status != http.StatusBadRequest {
			t.Errorf("invalid suffix %s HTTP=%d body=%s", suffix, status, body)
		}
	}
	page := decodeRequestImpact(t, f, admin, "?window=7d")
	if page.Data.Window != "7d" || page.Data.BucketSeconds != 21600 || len(page.Data.Series) < 1 {
		t.Fatalf("invalid empty 7d response: %+v", page.Data)
	}
	if _, err := uuid.Parse(page.RequestID); err != nil {
		t.Fatalf("request_id is not UUID: %q", page.RequestID)
	}
	for _, suffix := range []string{"", "?window=%32%34h"} {
		if other := decodeRequestImpact(t, f, admin, suffix); other.Data.Window != "24h" || other.RequestID == page.RequestID {
			t.Fatalf("invalid default or encoded 24h response: %+v", other)
		}
	}
}
