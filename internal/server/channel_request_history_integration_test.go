package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"golang.org/x/time/rate"
)

func readChannelRequestHistoryPage[Item any](t *testing.T, response *httptest.ResponseRecorder) gatewayHistoryPage[Item] {
	t.Helper()
	requireAuthStatus(t, response, http.StatusOK)
	var page gatewayHistoryPage[Item]
	decoder := json.NewDecoder(bytes.NewReader(response.Body.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&page); err != nil || page.Data == nil || page.RequestID == "" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected page: %s (%v)", response.Body.String(), err)
	}
	return page
}

func channelRequestHistoryPath(channel, endpoint string, query url.Values) string {
	path := "/api/platform/channels/" + channel + "/" + endpoint
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

func TestChannelRequestHistoryExactAttemptAttribution(t *testing.T) {
	failed := func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusTooManyRequests) }
	fixture := newGatewayFixture(t, []http.HandlerFunc{failed, gatewaySuccess(t)}, []int{http.StatusTooManyRequests})
	ctx := t.Context()
	request := fixture.request(t, ctx, false, false)
	_ = request.Body.Close()
	id := request.Header.Get("X-Request-ID")
	if request.StatusCode != http.StatusOK || fixture.posts.Load() != 2 {
		t.Fatalf("customer fallback: HTTP %d, attempts %d", request.StatusCode, fixture.posts.Load())
	}
	channels := probeChannels(t, fixture)
	firstChannel, secondChannel := channels[0], channels[1]
	currentVersion := func(channel string) string {
		t.Helper()
		var version string
		if err := fixture.pool.QueryRow(ctx, "SELECT current_version FROM channels WHERE id=$1", channel).Scan(&version); err != nil {
			t.Fatal(err)
		}
		return version
	}
	oldVersion, secondVersion := currentVersion(firstChannel), currentVersion(secondChannel)
	adminSession, _ := probeAdmin(t, fixture)
	var admin, finance string
	if err := fixture.pool.QueryRow(ctx, `SELECT
		(SELECT id FROM users WHERE platform_role='admin'),
		(SELECT id FROM users WHERE platform_role='finance_operator')`).Scan(&admin, &finance); err != nil {
		t.Fatal(err)
	}
	_, newVersion, err := fixture.server.Catalog.SaveChannelWithVersion(ctx, admin, firstChannel, catalog.ChannelInput{Status: "disabled"})
	if err != nil {
		t.Fatal(err)
	}
	financeSession, _ := authSession(t, fixture.server, fixture.pool, finance, "", true, false)
	engine := fixture.server.Engine()
	get := func(path, session string) *httptest.ResponseRecorder {
		return keyPolicyHTTP(t, engine, http.MethodGet, path, "", session, "", "", "", nil)
	}
	versionsPath := channelRequestHistoryPath(firstChannel, "request-versions", nil)
	versions := readChannelRequestHistoryPage[catalog.ChannelHistoryVersion](t, get(versionsPath, adminSession))
	if len(versions.Data) != 2 || versions.NextCursor != "" || versions.Data[0].ID != newVersion || !versions.Data[0].IsCurrent ||
		versions.Data[1].ID != oldVersion || versions.Data[1].IsCurrent || versions.Data[0].ChannelID != firstChannel {
		t.Fatalf("wrong direct channel versions: %+v", versions)
	}
	attempts := func(channel, version string, query url.Values) gatewayHistoryPage[channelRequestAttempt] {
		t.Helper()
		if query == nil {
			query = url.Values{}
		}
		query.Set("version_id", version)
		response := get(channelRequestHistoryPath(channel, "request-attempts", query), adminSession)
		for _, forbidden := range []string{"credential_id", "base_url", "ciphertext", "hello", "request_shape", "cost_snapshot"} {
			if strings.Contains(response.Body.String(), forbidden) {
				t.Fatalf("attempt history exposed %q", forbidden)
			}
		}
		return readChannelRequestHistoryPage[channelRequestAttempt](t, response)
	}
	firstPage := attempts(firstChannel, oldVersion, url.Values{"status": {"failed"}})
	secondPage := attempts(secondChannel, secondVersion, nil)
	if len(firstPage.Data) != 1 || len(secondPage.Data) != 1 || firstPage.NextCursor != "" || secondPage.NextCursor != "" {
		t.Fatalf("each channel should own only its attempt: %+v %+v", firstPage, secondPage)
	}
	first, second := firstPage.Data[0], secondPage.Data[0]
	for _, attempt := range []channelRequestAttempt{first, second} {
		if attempt.RequestID != id || attempt.TenantID != fixture.tenant || attempt.ModelName != "retail-model" ||
			attempt.UpstreamModel != "provider-model" || attempt.BillingStatus != "settled" ||
			attempt.ProtocolOutcome == nil || attempt.SupplierUsageStatus == nil || attempt.CreatedAt.Location() != time.UTC {
			t.Fatalf("wrong attempt preview: %+v", attempt)
		}
	}
	if first.Sequence != 1 || first.ChannelID != firstChannel || first.ChannelVersionID != oldVersion ||
		*first.ProtocolOutcome != "failed" || first.CostStatus != "contract" ||
		second.Sequence != 2 || second.ChannelID != secondChannel || second.ChannelVersionID != secondVersion ||
		*second.ProtocolOutcome != "completed" || *second.SupplierUsageStatus != "confirmed_final" || second.CostStatus != "unknown" {
		t.Fatalf("wrong failover attribution: first=%+v second=%+v", first, second)
	}
	if len(attempts(secondChannel, secondVersion, url.Values{"status": {"failed"}}).Data) != 0 ||
		len(attempts(secondChannel, secondVersion, url.Values{"status": {"pending"}}).Data) != 1 ||
		len(attempts(firstChannel, newVersion, nil).Data) != 0 ||
		len(attempts(firstChannel, oldVersion, url.Values{"model": {"provider"}}).Data) != 0 {
		t.Fatal("wrong attempt state, version, or exact model filtering")
	}
	instant := first.CreatedAt
	offset := time.FixedZone("test UTC+8", 8*60*60)
	window := url.Values{"from": {instant.In(offset).Format(time.RFC3339Nano)},
		"to": {instant.Add(time.Nanosecond).Format(time.RFC3339Nano)}, "model": {"provider-model"}}
	if len(attempts(firstChannel, oldVersion, window).Data) != 1 {
		t.Fatal("left-inclusive sub-microsecond window lost the attempt")
	}
	window.Set("from", instant.Add(-time.Microsecond).Format(time.RFC3339Nano))
	window.Set("to", instant.Format(time.RFC3339Nano))
	if len(attempts(firstChannel, oldVersion, window).Data) != 0 {
		t.Fatal("exclusive upper boundary included the attempt")
	}
	path := channelRequestHistoryPath(firstChannel, "request-attempts", url.Values{"version_id": {oldVersion}})
	for _, restrictedPath := range []string{path, versionsPath} {
		requireAuthStatus(t, get(restrictedPath, ""), http.StatusUnauthorized)
		requireAuthStatus(t, get(restrictedPath, financeSession), http.StatusForbidden)
	}
	for _, malformedPath := range []string{
		path + "&model=", path + "&model=%00", path + "&model=%FF", path + "&status=unknown",
		path + "&status=failed&status=pending", path + "&version_id=" + newVersion,
		path + "&to=2026-01-01T00:00:00Z", path + "&cursor=", path + "&unknown=true",
		path + "&from=2026-01-01T00:00:00Z&to=2026-02-02T00:00:00Z",
		path + "&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00",
		channelRequestHistoryPath(firstChannel, "request-attempts", nil),
		channelRequestHistoryPath(firstChannel, "request-attempts", url.Values{"version_id": {uuid.Nil.String()}}),
		channelRequestHistoryPath(uuid.Nil.String(), "request-versions", nil),
		versionsPath + "?cursor=bad!",
	} {
		requireAuthStatus(t, get(malformedPath, adminSession), http.StatusBadRequest)
	}
	for _, absentPath := range []string{
		channelRequestHistoryPath(secondChannel, "request-attempts", url.Values{"version_id": {oldVersion}}),
		channelRequestHistoryPath(firstChannel, "request-attempts", url.Values{"version_id": {uuid.NewString()}}),
		channelRequestHistoryPath(uuid.NewString(), "request-versions", nil),
	} {
		requireAuthStatus(t, get(absentPath, adminSession), http.StatusNotFound)
	}
	lookup := get("/api/platform/requests/"+id+"?tenant_id="+fixture.tenant+"&source=text", adminSession)
	requireAuthStatus(t, lookup, http.StatusOK)
	var result requestLookup
	if err := json.Unmarshal(authData(t, lookup), &result); err != nil || len(result.Attempts) != 2 ||
		result.Attempts[0].ID != first.ID || result.Attempts[1].ID != second.ID || fixture.posts.Load() != 2 {
		t.Fatalf("history cannot link back to persisted attempts: %+v (%v)", result, err)
	}
}

func TestChannelRequestHistoryPendingTerminalReadback(t *testing.T) {
	release := make(chan struct{})
	fixture := newGatewayFixture(t, []http.HandlerFunc{func(writer http.ResponseWriter, request *http.Request) {
		gatewayValidateUpstream(t, request)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(writer, "data: %s\n\n", gatewayContent)
		writer.(http.Flusher).Flush()
		select {
		case <-release:
		case <-request.Context().Done():
		}
	}}, nil)
	session, _ := probeAdmin(t, fixture)
	customer := fixture.request(t, t.Context(), true, true)
	id := customer.Header.Get("X-Request-ID")
	var channel, version string
	if err := fixture.pool.QueryRow(t.Context(), "SELECT channel_id,channel_version_id FROM upstream_attempts WHERE request_id=$1", id).Scan(&channel, &version); err != nil {
		t.Fatal(err)
	}
	engine := fixture.server.Engine()
	read := func(status string) []channelRequestAttempt {
		t.Helper()
		query := url.Values{"version_id": {version}}
		if status != "" {
			query.Set("status", status)
		}
		path := channelRequestHistoryPath(channel, "request-attempts", query)
		return readChannelRequestHistoryPage[channelRequestAttempt](t, keyPolicyHTTP(t, engine, http.MethodGet, path, "", session, "", "", "", nil)).Data
	}
	before := read("")
	if len(before) != 1 || before[0].DeliveryState != "sending" || before[0].ProtocolOutcome != nil || before[0].SupplierUsageStatus != nil ||
		len(read("pending")) != 0 {
		t.Fatalf("in-progress call must not be pending without anomaly: %+v", before)
	}
	close(release)
	body, err := io.ReadAll(customer.Body)
	_ = customer.Body.Close()
	if err != nil || !strings.Contains(string(body), "stream_failed") {
		t.Fatalf("customer stream did not end with the expected failure: %s (%v)", body, err)
	}
	pending, failed := read("pending"), read("failed")
	if len(pending) != 1 || len(failed) != 1 || pending[0].ID != before[0].ID || failed[0].ID != before[0].ID ||
		pending[0].RequestID != id || pending[0].BillingStatus != "pending_reconciliation" || pending[0].CostStatus != "unknown" ||
		pending[0].SupplierUsageStatus == nil || *pending[0].SupplierUsageStatus != "missing" || fixture.posts.Load() != 1 {
		t.Fatalf("lost the original interrupted attempt: pending=%+v failed=%+v", pending, failed)
	}
}

func TestChannelRequestHistoryPagination(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{func(writer http.ResponseWriter, request *http.Request) {
		gatewayValidateUpstream(t, request)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, strings.Replace(gatewayJSON, `"prompt_tokens":10,"completion_tokens":5,"total_tokens":15`, `"prompt_tokens":1,"completion_tokens":1,"total_tokens":2`, 1))
	}}, nil)
	const seedCount = catalog.ChannelHistoryPageSize + 2
	keyRuntimePut(t, fixture, "1", 6000, seedCount, 4)
	// The inference endpoint also has a per-tenant burst of 40. Give this
	// fixture enough initial capacity to seed the page independently of timing.
	fixture.server.mu.Lock()
	fixture.server.limits["tenant:"+fixture.tenant] = rate.NewLimiter(rate.Every(200*time.Millisecond), seedCount)
	fixture.server.mu.Unlock()
	from := time.Now().UTC()
	for index := range seedCount {
		reply := fixture.request(t, t.Context(), false, false)
		if reply.StatusCode != http.StatusOK {
			var failure struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			_ = json.NewDecoder(io.LimitReader(reply.Body, 4096)).Decode(&failure)
			_ = reply.Body.Close()
			code := "unclassified"
			switch failure.Error.Code {
			case "rate_limited", "limiter_unavailable", "concurrency_limited", "insufficient_balance", "key_budget_exceeded",
				"periodic_budget_exceeded", "periodic_budget_unavailable", "upstream_unavailable":
				code = failure.Error.Code
			}
			t.Fatalf("seed customer call %d/%d returned HTTP %d (%s), request_id=%q",
				index+1, seedCount, reply.StatusCode, code, reply.Header.Get("X-Request-ID"))
		}
		_ = reply.Body.Close()
	}
	var channel, version string
	if err := fixture.pool.QueryRow(t.Context(), "SELECT id,current_version FROM channels").Scan(&channel, &version); err != nil {
		t.Fatal(err)
	}
	session, _ := probeAdmin(t, fixture)
	engine := fixture.server.Engine()
	get := func(query url.Values) *httptest.ResponseRecorder {
		t.Helper()
		path := channelRequestHistoryPath(channel, "request-attempts", query)
		return keyPolicyHTTP(t, engine, http.MethodGet, path, "", session, "", "", "", nil)
	}
	query := url.Values{"version_id": {version}, "from": {from.Format(time.RFC3339Nano)}, "to": {time.Now().UTC().Format(time.RFC3339Nano)}}
	first := readChannelRequestHistoryPage[channelRequestAttempt](t, get(query))
	if len(first.Data) != catalog.ChannelHistoryPageSize || first.NextCursor == "" {
		t.Fatalf("wrong first page: length %d, cursor %q", len(first.Data), first.NextCursor)
	}
	query.Set("cursor", first.NextCursor)
	second := readChannelRequestHistoryPage[channelRequestAttempt](t, get(query))
	if len(second.Data) != 2 || second.NextCursor != "" || fixture.posts.Load() != seedCount {
		t.Fatalf("wrong tail page: length %d, cursor %q, posts %d", len(second.Data), second.NextCursor, fixture.posts.Load())
	}
	items := append(first.Data, second.Data...)
	for index := 1; index < len(items); index++ {
		prior, item := items[index-1], items[index]
		if item.CreatedAt.After(prior.CreatedAt) || item.CreatedAt.Equal(prior.CreatedAt) && item.ID >= prior.ID {
			t.Fatalf("history repeats or misorders attempts at %d", index)
		}
	}
	query.Del("to")
	query.Del("from")
	requireAuthStatus(t, get(query), http.StatusBadRequest)
}
