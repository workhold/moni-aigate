package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type zqCreditFixture struct {
	*gatewayFixture
	prices, logs   atomic.Int32
	duplicateLog   atomic.Bool
	reuseID        atomic.Bool
	upstreamClosed chan struct{}
}

// The same origin serves an inference, a public catalogue and private debits.
// All generation and lookup calls are counted independently.
func newZQCreditFixture(t *testing.T) *zqCreditFixture {
	t.Helper()
	z := &zqCreditFixture{upstreamClosed: make(chan struct{}, 1)}
	var calls atomic.Int32
	post := func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model  string
			Stream bool
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "deepseek-flash" {
			t.Error("wrong model")
			return
		}
		sequence := calls.Add(1)
		if z.reuseID.Load() {
			sequence = 1
		}
		w.Header().Set("X-Request-ID", fmt.Sprintf("hidden-zq-debit-%d", sequence))
		if !body.Stream {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, gatewayJSON)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", gatewayContent)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			z.upstreamClosed <- struct{}{}
		case <-time.After(5 * time.Second):
			t.Error("cancelled client left supplier stream running")
		}
	}
	get := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.RequestURI {
		case "/api/pricing":
			z.prices.Add(1)
			if r.Header.Get("Authorization") != "" {
				t.Error("private key sent to public catalogue")
			}
			io.WriteString(w, `{"success":true,"data":[{"model_name":"deepseek-flash","input_price":1000,"output_price":4000,"cache_read_price":20,"cache_write_price":1000,"peak_input_price":2000,"peak_output_price":8000,"peak_cache_read_price":40,"peak_cache_write_price":2000,"peak_enabled":true,"peak_timezone":"beijing","peak_windows":"12345@09:00-12:00,12345@14:00-18:00"}]}`)
		case "/api/log/token":
			z.logs.Add(1)
			if r.Header.Get("Authorization") != "Bearer "+"local-fixture-secret" {
				t.Error("expected original execution key")
			}
			const other = `{"input_price":2000,"output_price":8000,"cache_read_price":40,"cache_write_price":2000,"is_peak":true,"peak_pricing":true,"cache_read_tokens":3,"cache_write_tokens":4,"reasoning_tokens":2,"total_tokens":15}`
			row := fmt.Sprintf(`{"request_id":"hidden-zq-debit-1","type":2,"model_name":"deepseek-flash","quota":1,"prompt_tokens":10,"completion_tokens":5,"cache_read_tokens":3,"cache_write_tokens":4,"reasoning_tokens":2,"created_at":1798439003,"other":%q,"username":"hidden-private-account"}`, other)
			if z.duplicateLog.Load() {
				row += "," + row
			}
			fmt.Fprintf(w, `{"success":true,"data":[%s]}`, row)
		default:
			t.Error("unexpected supplier read")
			w.WriteHeader(404)
		}
	}
	z.gatewayFixture = newGatewayFixtureWithBindingsAndGET(t, []http.HandlerFunc{post}, nil, 8, provider.ProtocolChat, nil, func(p *provider.Profile, b []catalog.BindingInput) {
		p.ChatUsageContract, p.ChatUsageChannelID = provider.ChatUsageZQFlashV1, b[0].ChannelID
		b[0].UpstreamModel = "deepseek-flash"
	}, get)
	// Run HTTP reads and writes under the actual restricted APP grants.
	procurementMeterApplication(t, z.gatewayFixture)
	z.http = httptest.NewServer(z.server.Engine())
	t.Cleanup(z.http.Close)
	return z
}

type zqTestRequest struct{ id, attempt string }

func (z *zqCreditFixture) generate(t *testing.T, cancelAfterContent bool) zqTestRequest {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	res := z.request(t, ctx, cancelAfterContent, true)
	defer res.Body.Close()
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	if (err != nil && err != io.EOF) || res.StatusCode != 200 || !strings.Contains(line, "hello") || strings.Contains(line, "hidden-") {
		t.Fatalf("unexpected inference outcome %d", res.StatusCode)
	}
	if cancelAfterContent {
		cancel()
		res.Body.Close()
		select {
		case <-z.upstreamClosed:
		case <-time.After(3 * time.Second):
			t.Fatal("client cancellation did not reach provider")
		}
	}
	req := zqTestRequest{id: res.Header.Get("X-Request-ID")}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int
		if err := z.pool.QueryRow(t.Context(), `SELECT a.id,count(e.id) FROM upstream_attempts a LEFT JOIN execution_evidence e ON e.outer_attempt_id=a.id
        WHERE a.tenant_id=$1 AND a.request_id=$2 GROUP BY a.id`, z.tenant, req.id).Scan(&req.attempt, &count); err != nil {
			t.Fatal(err)
		}
		if count == 2 && z.server.Streams.Load() == 0 && len(z.server.global) == 0 {
			return req
		}
		if time.Now().After(deadline) {
			t.Fatal("missing adapter or terminal observation")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type zqTestSession struct{ raw, csrf string }

func (z *zqCreditFixture) session(t *testing.T, role string, recent bool) zqTestSession {
	t.Helper()
	var user string
	switch role {
	case "none":
		user = gatewayKeyOwner(t, z.gatewayFixture)
	case "platform_observer":
		user, _ = authUser(t, z.server, z.pool, role)
	default:
		if err := z.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE platform_role=$1", role).Scan(&user); err != nil {
			t.Fatal(err)
		}
	}
	raw, csrf := authSession(t, z.server, z.pool, user, "", true, recent)
	return zqTestSession{raw, csrf}
}

func (z *zqCreditFixture) call(t *testing.T, actor zqTestSession, id, key string, body any, status int) map[string]any {
	t.Helper()
	path := "/api/platform/requests/" + id
	method := http.MethodGet
	var payload []byte
	if body == nil {
		path += "/profit?tenant_id=" + z.tenant + "&source=text"
	} else {
		path += "/zq-credit"
		method = http.MethodPost
		var err error
		if payload, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, z.http.URL+path, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "moni_session", Value: actor.raw})
	req.Header.Set("Origin", z.server.Config.Origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", actor.csrf)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := z.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("unreadable or cacheable credit result")
	}
	assertZQRedacted(t, string(raw))
	if res.StatusCode != status {
		t.Fatalf("%s: got HTTP %d, want %d", method, res.StatusCode, status)
	}
	if status != 200 {
		return nil
	}
	var envelope struct{ Data map[string]any }
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if body != nil {
		return envelope.Data
	}
	credit, ok := envelope.Data["zq_credit"].(map[string]any)
	if !ok {
		t.Fatal("request profit did not include zq_credit")
	}
	return credit
}

func assertZQRedacted(t *testing.T, raw string) {
	t.Helper()
	for _, marker := range []string{"hidden-", "local-fixture-secret", "127.0.0.1", "username", "Authorization", `"other"`, "hello"} {
		if strings.Contains(raw, marker) {
			t.Fatal("private execution, provider or content data leaked")
		}
	}
}

func (z *zqCreditFixture) body(req zqTestRequest) map[string]string {
	return map[string]string{"tenant_id": z.tenant, "attempt_id": req.attempt}
}

func (z *zqCreditFixture) calls(t *testing.T, posts, reads int32) {
	t.Helper()
	if z.posts.Load() != posts || z.prices.Load() != reads || z.logs.Load() != reads {
		t.Fatalf("unexpected generation/price/debit counts: %d/%d/%d", z.posts.Load(), z.prices.Load(), z.logs.Load())
	}
}

func TestZQCreditObservationIsReadOnlyUntilExplicitFetch(t *testing.T) {
	z := newZQCreditFixture(t)
	req := z.generate(t, false)
	var admin zqTestSession
	admin.raw, admin.csrf = probeAdmin(t, z.gatewayFixture)
	before := z.state(t, req.id)
	original := readTestProfit(t, z.gatewayFixture, admin.raw, req.id, "", 200)
	z.assertSettled(t, req.id, 1)
	read := z.call(t, admin, req.id, "", nil, 200)
	if read["status"] != "unread" || read["can_fetch"] != true || read["statement"] != nil {
		t.Fatal("new execution must be unread")
	}
	z.calls(t, 1, 0)
	key := uuid.NewString()
	data := z.call(t, admin, req.id, key, z.body(req), 200)
	if data["attempt_id"] != req.attempt || data["can_fetch"] != false || data["cancelled"] != false || data["status"] != "hold" || data["usage_status"] != "match" || data["customer_status"] != "charged" || data["minimum_status"] != "unverified" || data["rounding_status"] != "unverified" {
		t.Fatal("debit misclassified")
	}
	statement, ok := data["statement"].(map[string]any)
	if !ok || statement["recorded_credits"] != "1" || statement["linear_credits"] != "0.05412" || statement["delta_credits"] != "0.94588" || statement["rate_status"] != "consistent" || statement["window_status"] != "consistent" {
		t.Fatal("wrong supplier amount, tariff or time window")
	}
	for _, op := range []string{key, uuid.NewString()} {
		if !reflect.DeepEqual(z.call(t, admin, req.id, op, z.body(req), 200), data) {
			t.Fatal("changed immutable debit on repeated POST")
		}
	}
	if !reflect.DeepEqual(z.call(t, admin, req.id, "", nil, 200), data) {
		t.Fatal("read-back differs")
	}
	z.calls(t, 1, 1)
	if z.state(t, req.id) != before {
		t.Fatal("supplier statement changed customer billing")
	}
	z.assertStored(t, req, 1)
	profit := readTestProfit(t, z.gatewayFixture, admin.raw, req.id, "", 200)
	if !reflect.DeepEqual(original.Report, profit.Report) || original.Report.UnknownProviderCosts != 1 {
		t.Fatal("credits changed fiat costs or operating profit")
	}
	// The owner can exercise the append-only trigger even without APP grants.
	for _, sql := range []string{"UPDATE zq_credit_statements SET actor=actor", "DELETE FROM zq_credit_statements"} {
		if _, err := z.pool.Exec(t.Context(), sql); err == nil {
			t.Fatal("statement not immutable")
		}
	}
	// A later full refund changes the customer projection but must not
	// rewrite or re-fetch the original supplier debit.
	var settlement, operator, approver string
	if err := z.pool.QueryRow(t.Context(), `SELECT id,(SELECT id FROM users WHERE platform_role='finance_operator'),
       (SELECT id FROM users WHERE platform_role='finance_approver') FROM settlements WHERE request_id=$1`, req.id).Scan(&settlement, &operator, &approver); err != nil {
		t.Fatal(err)
	}
	ref := uuid.NewString()
	order, err := z.server.Billing.CreateRefund(t.Context(), billing.RefundInput{TenantID: z.tenant, SettlementID: settlement, ActorID: operator, Amount: 20, BusinessRef: ref, Reason: "statement isolation", IdempotencyKey: ref, RequestHMAC: ref})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = z.server.Billing.ApproveRefund(t.Context(), billing.ApprovalInput{TenantID: z.tenant, OrderID: order.ID, ActorID: approver}); err != nil {
		t.Fatal(err)
	}
	refunded := z.call(t, admin, req.id, "", nil, 200)
	if refunded["customer_status"] != "refunded" || !reflect.DeepEqual(refunded["statement"], statement) {
		t.Fatal("customer refund lost or supplier debit changed")
	}
	second := z.generate(t, false)
	z.call(t, admin, second.id, key, z.body(second), 409)
	z.calls(t, 2, 1)
}

func (z *zqCreditFixture) assertStored(t *testing.T, req zqTestRequest, want int) {
	t.Helper()
	var n int
	var raw string
	err := z.pool.QueryRow(t.Context(), `SELECT count(*),COALESCE(jsonb_agg(to_jsonb(s))::text,'[]')
        FROM zq_credit_statements s WHERE tenant_id=$1 AND request_id=$2 AND attempt_id=$3`, z.tenant, req.id, req.attempt).Scan(&n, &raw)
	if err != nil || n != want {
		t.Fatalf("stored %d statements, want %d: %v", n, want, err)
	}
	assertZQRedacted(t, raw)
	var events int
	if err := z.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action='zq.credit.observe' AND tenant_scope=$1 AND target=$2`, z.tenant, req.attempt).Scan(&events); err != nil || events != want {
		t.Fatalf("got %d observation audits, want %d: %v", events, want, err)
	}
	var unchanged bool
	err = z.pool.QueryRow(t.Context(), `SELECT cost_amount IS NULL AND cost_status='unknown' AND latest_cost_correction_id IS NULL
       AND NOT EXISTS(SELECT 1 FROM provider_cost_corrections WHERE attempt_id=$1)
       AND NOT EXISTS(SELECT 1 FROM attempt_cost_components WHERE attempt_id=$1)
       FROM upstream_attempts WHERE id=$1`, req.attempt).Scan(&unchanged)
	if err != nil || !unchanged {
		t.Fatalf("credit observation changed fiat costs: %v", err)
	}
}

func TestZQCreditCancelledWithoutFinalUsageRemainsPending(t *testing.T) {
	z := newZQCreditFixture(t)
	req := z.generate(t, true)
	before := z.state(t, req.id)
	if before.reason != "client_cancelled" || !before.content || before.usage != "missing" || before.billing != "pending_reconciliation" || before.held != 140 || before.settlements != 0 {
		t.Fatalf("unexpected cancelled fixture: %+v", before)
	}
	actor := z.session(t, "finance_operator", true)
	// No unique debit means no append, not a free attempt. A later explicit
	// lookup may succeed without touching the standing customer hold.
	z.duplicateLog.Store(true)
	z.call(t, actor, req.id, uuid.NewString(), z.body(req), 502)
	z.assertStored(t, req, 0)
	if data := z.call(t, actor, req.id, "", nil, 200); data["status"] != "unread" || data["statement"] != nil {
		t.Fatal("ambiguous statement became a debit")
	}
	z.calls(t, 1, 1)
	z.duplicateLog.Store(false)
	data := z.call(t, actor, req.id, uuid.NewString(), z.body(req), 200)
	statement, ok := data["statement"].(map[string]any)
	if !ok || statement["recorded_credits"] != "1" || data["cancelled"] != true || data["customer_status"] != "pending" || data["usage_status"] != "unconfirmed" || data["status"] != "hold" {
		t.Fatal("cancellation lost or progress treated as final")
	}
	if got := z.call(t, actor, req.id, "", nil, 200); !reflect.DeepEqual(data, got) {
		t.Fatal("cancelled attempt changed on read-back")
	}
	z.calls(t, 1, 2)
	z.assertStored(t, req, 1)
	if z.state(t, req.id) != before {
		t.Fatal("supplier debit changed pending customer reservation")
	}
}

func TestZQCreditAuthorizationAndEvidenceGatesBeforeIO(t *testing.T) {
	z := newZQCreditFixture(t)
	req := z.generate(t, false)
	body := z.body(req)
	var admin zqTestSession
	admin.raw, admin.csrf = probeAdmin(t, z.gatewayFixture)
	for _, role := range []string{"platform_observer", "finance_approver", "none"} {
		actor := z.session(t, role, true)
		if role == "none" {
			z.call(t, actor, req.id, "", nil, 403)
		} else if data := z.call(t, actor, req.id, "", nil, 200); data["can_fetch"] != false {
			t.Fatalf("read-only role %s offered fetch", role)
		}
		z.call(t, actor, req.id, uuid.NewString(), body, 403)
	}
	z.call(t, zqTestSession{}, req.id, uuid.NewString(), body, 401)
	z.call(t, zqTestSession{raw: admin.raw}, req.id, uuid.NewString(), body, 403)
	z.call(t, z.session(t, "finance_operator", false), req.id, uuid.NewString(), body, 403)
	z.call(t, admin, req.id, "", body, 400)
	for _, field := range []string{"tenant_id", "attempt_id", "quota", "token", "downstream_request_id", "url"} {
		bad := z.body(req)
		bad[field] = uuid.NewString()
		status := 400
		if field == "tenant_id" || field == "attempt_id" {
			status = 404
		}
		z.call(t, admin, req.id, uuid.NewString(), bad, status)
	}
	blocked := func(r zqTestRequest) {
		t.Helper()
		data := z.call(t, admin, r.id, "", nil, 200)
		if data["status"] != "blocked" || data["can_fetch"] != false || data["statement"] != nil {
			t.Error("unsafe debit available")
		}
		z.call(t, admin, r.id, uuid.NewString(), z.body(r), 409)
		z.assertStored(t, r, 0)
	}
	authExec(t, z.pool, "UPDATE channels SET quarantined=true")
	blocked(req)
	authExec(t, z.pool, "UPDATE channels SET quarantined=false")
	// Force the same upstream ID on a different request even though both
	// independently received valid response bodies.
	z.reuseID.Store(true)
	duplicate := z.generate(t, false)
	blocked(req)
	blocked(duplicate)
	z.reuseID.Store(false)
	conflict := z.generate(t, false)
	authExec(t, z.pool, `INSERT INTO execution_evidence_conflicts(id,evidence_id,incoming_digest,incoming_evidence)
        SELECT $1,id,repeat('a',64),'{"downstream_request_id":"hidden-alternate"}'
        FROM execution_evidence WHERE outer_attempt_id=$2 AND source_event_id=$2||':execution'`, uuid.NewString(), conflict.attempt)
	blocked(conflict)
	revoked := z.generate(t, false)
	authExec(t, z.pool, "UPDATE channel_credentials SET revoked_at=clock_timestamp()")
	blocked(revoked)
	z.calls(t, 4, 0)
}
