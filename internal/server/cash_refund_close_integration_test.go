package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
)

func TestHTTPCashRefundIneligibleMakerClosureAndReplacement(t *testing.T) {
	s, pool := newAuthFixture(t)
	ctx := context.Background()
	tenant := uuid.NewString()
	maker, _ := authUser(t, s, pool, "finance_operator")
	replacement, _ := authUser(t, s, pool, "finance_operator")
	approver, _ := authUser(t, s, pool, "finance_approver")
	owner, _ := authUser(t, s, pool, "finance_approver")
	admin, _ := authUser(t, s, pool, "admin")
	authExec(t, pool, `INSERT INTO tenants(id,name) VALUES($1,'cash refund close')`, tenant)
	authExec(t, pool, `INSERT INTO memberships(tenant_id,user_id,role) VALUES($1,$2,'owner')`, tenant, owner)
	credit, err := s.Billing.CreateCredit(ctx, billing.CreditInput{TenantID: tenant, ActorID: replacement, Amount: 1000, BasisKind: "paid", FiatCurrency: "CNY", FiatAmount: 1000, BusinessRef: "paid:close-ineligible", ProofRef: "proof:paid", IdempotencyKey: "create-credit", RequestHMAC: "credit-intent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Billing.ApproveCredit(ctx, billing.ApprovalInput{TenantID: tenant, OrderID: credit.ID, ActorID: approver}); err != nil {
		t.Fatal(err)
	}
	var lot string
	if err = pool.QueryRow(ctx, `SELECT id FROM funding_lots WHERE tenant_id=$1 AND source_id=$2`, tenant, credit.ID).Scan(&lot); err != nil {
		t.Fatal(err)
	}
	request, err := s.Billing.CreateWalletRequest(ctx, billing.WalletRequestInput{TenantID: tenant, ActorID: owner, Kind: "cash_refund", Note: "customer refund request", IdempotencyKey: "request", RequestHMAC: "request-intent"})
	if err != nil {
		t.Fatal(err)
	}
	input := billing.CashRefundCreateInput{TenantID: tenant, LotID: lot, ActorID: maker, Reason: "original refund reason", BusinessRef: "cash:original", RequestID: request.ID, IdempotencyKey: "create", RequestHMAC: "create-intent"}
	order, err := s.Billing.CreateCashRefund(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	engine := s.Engine()
	path := "/api/platform/cash-refunds/" + order.ID
	adminRaw, adminCSRF := authSession(t, s, pool, admin, "", false, true)
	approverRaw, approverCSRF := authSession(t, s, pool, approver, "", false, true)
	ownerRaw, ownerCSRF := authSession(t, s, pool, owner, tenant, false, true)
	staleRaw, staleCSRF := authSession(t, s, pool, approver, "", false, false)
	call := func(method, path, raw, csrf, key, body string) (int, []byte) {
		h := http.Header{}
		if key != "" {
			h.Set("Idempotency-Key", key)
		}
		res := keyPolicyHTTP(t, engine, method, path, body, raw, csrf, s.Config.Origin, "", h)
		return res.Code, res.Body.Bytes()
	}
	expect := func(method, path, raw, csrf, key, body string, status int) []byte {
		t.Helper()
		got, response := call(method, path, raw, csrf, key, body)
		if got != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, got, status, response)
		}
		return response
	}
	closePath := path + "/close-ineligible"
	reason := `{"reason":"maker no longer eligible"}`
	expect("POST", closePath, approverRaw, approverCSRF, "kept-key", reason, 409)
	expect("POST", closePath, adminRaw, adminCSRF, "admin-key", reason, 403)
	expect("POST", closePath, approverRaw, "wrong-csrf", "bad-csrf", reason, 403)
	expect("POST", closePath, staleRaw, staleCSRF, "stale-key", reason, 403)
	expect("PATCH", "/api/platform/users/"+maker+"/role", adminRaw, adminCSRF, "", `{"expected_platform_role":"finance_operator","platform_role":"finance_approver"}`, 200)
	makerRaw, makerCSRF := authSession(t, s, pool, maker, "", false, true)
	expect("POST", closePath, makerRaw, makerCSRF, "maker-key", reason, 403)
	expect("POST", closePath, ownerRaw, ownerCSRF, "owner-key", reason, 403)
	expect("POST", closePath, approverRaw, approverCSRF, "bad-body", `{"reason":"x","amount":"1"}`, 400)
	read := func(path string, raw []byte) billing.CashRefundOrder {
		t.Helper()
		var data struct{ Data billing.CashRefundOrder }
		if err := json.Unmarshal(raw, &data); err != nil || data.Data.ID != order.ID {
			t.Fatalf("%s: %s %v", path, raw, err)
		}
		return data.Data
	}
	pending := read(path, expect("GET", path, approverRaw, "", "", "", 200))
	if pending.MakerEligible == nil || *pending.MakerEligible {
		t.Fatalf("pending maker eligibility = %v", pending.MakerEligible)
	}
	counts := func() string {
		t.Helper()
		var snapshot string
		err := pool.QueryRow(ctx, `SELECT jsonb_build_object('lot', to_jsonb(b),
		 'wallet',(SELECT jsonb_agg(a.balance ORDER BY a.id) FROM ledger_accounts a WHERE tenant_id=$1),
		 'journals',(SELECT count(*) FROM journals WHERE tenant_id=$1),
		 'events',(SELECT count(*) FROM funding_lot_events WHERE tenant_id=$1),
		 'projection',(SELECT count(*) FROM projection_outbox WHERE tenant_id=$1))::text
		 FROM funding_lot_balances b WHERE b.tenant_id=$1 AND b.lot_id=$2`, tenant, lot).Scan(&snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	before := counts()
	var wg sync.WaitGroup
	var approveStatus, closeStatus int
	wg.Add(2)
	go func() {
		defer wg.Done()
		approveStatus, _ = call("POST", path+"/approve", approverRaw, approverCSRF, "approve-race", `{}`)
	}()
	go func() {
		defer wg.Done()
		closeStatus, _ = call("POST", closePath, approverRaw, approverCSRF, "kept-key", reason)
	}()
	wg.Wait()
	if closeStatus != 200 || approveStatus != 409 {
		t.Fatalf("concurrent close=%d approve=%d", closeStatus, approveStatus)
	}
	closed := read(path, expect("GET", path, approverRaw, "", "", "", 200))
	replay := read(closePath, expect("POST", closePath, approverRaw, approverCSRF, "kept-key", reason, 200))
	if closed.State != "cancelled" || closed.Reason != input.Reason || closed.IneligibleClosedBy != approver || closed.IneligibleCloseReason != "maker no longer eligible" || closed.IneligibleClosedAt == nil || replay.IneligibleClosedAt == nil || !closed.IneligibleClosedAt.Equal(*replay.IneligibleClosedAt) || closed.HoldJournalID != "" || closed.ReleaseJournalID != "" || closed.RequestID != request.ID {
		t.Fatalf("incorrect terminal receipt: %+v; replay: %+v", closed, replay)
	}
	expect("POST", closePath, approverRaw, approverCSRF, "kept-key", `{"reason":"different"}`, 409)
	expect("POST", closePath, approverRaw, approverCSRF, "different-key", reason, 409)
	if after := counts(); before != after {
		t.Fatalf("closing changed funding facts: before=%s after=%s", before, after)
	}
	var requestState, linkedOrder string
	var auditCount int
	if err = pool.QueryRow(ctx, `SELECT w.state,w.linked_order_id,(SELECT count(*) FROM audit_events a WHERE a.target=$2 AND a.action='cash_refund.closed_ineligible') FROM wallet_requests w WHERE w.id=$1`, request.ID, order.ID).Scan(&requestState, &linkedOrder, &auditCount); err != nil || requestState != "closed" || linkedOrder != order.ID || auditCount != 1 {
		t.Fatalf("closed request/audit: %s %s %d %v", requestState, linkedOrder, auditCount, err)
	}
	input.ActorID, input.RequestID, input.IdempotencyKey, input.RequestHMAC = replacement, "", "replacement-colliding", "second-intent"
	if _, err = s.Billing.CreateCashRefund(ctx, input); err == nil {
		t.Fatal("old business reference was reusable")
	}
	input.BusinessRef, input.IdempotencyKey = "cash:replacement", "replacement"
	newOrder, err := s.Billing.CreateCashRefund(ctx, input)
	if err != nil || newOrder.ID == order.ID || newOrder.LotID != lot || newOrder.State != "requested" {
		t.Fatalf("could not reissue from original lot: %+v %v", newOrder, err)
	}
	newPath := "/api/platform/cash-refunds/" + newOrder.ID
	expect("POST", newPath+"/approve", approverRaw, approverCSRF, "approve-new", `{}`, 200)
	expect("POST", newPath+"/close-ineligible", approverRaw, approverCSRF, "close-approved", reason, 409)
}
