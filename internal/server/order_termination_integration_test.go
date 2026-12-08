package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
)

func TestHTTPWalletOrderTerminationReceiptAndFinancialIsolation(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	ctx := t.Context()
	response := fixture.request(t, ctx, false, false)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("fixture request failed: %d", response.StatusCode)
	}
	_ = response.Body.Close()
	var settlement string
	if err := fixture.pool.QueryRow(ctx, `SELECT id FROM settlements WHERE request_id=$1`, response.Header.Get("X-Request-ID")).Scan(&settlement); err != nil {
		t.Fatal(err)
	}
	var operator, approver string
	if err := fixture.pool.QueryRow(ctx, `SELECT (SELECT id FROM users WHERE platform_role='finance_operator'),(SELECT id FROM users WHERE platform_role='finance_approver')`).Scan(&operator, &approver); err != nil {
		t.Fatal(err)
	}
	admin, _ := authUser(t, fixture.server, fixture.pool, "admin")
	otherOperator, _ := authUser(t, fixture.server, fixture.pool, "finance_operator")
	otherApprover, _ := authUser(t, fixture.server, fixture.pool, "finance_approver")
	operatorSession, operatorCSRF := authSession(t, fixture.server, fixture.pool, operator, "", false, true)
	approverSession, approverCSRF := authSession(t, fixture.server, fixture.pool, approver, "", false, true)
	adminSession, adminCSRF := authSession(t, fixture.server, fixture.pool, admin, "", false, true)
	otherOperatorSession, otherOperatorCSRF := authSession(t, fixture.server, fixture.pool, otherOperator, "", false, true)
	otherApproverSession, _ := authSession(t, fixture.server, fixture.pool, otherApprover, "", false, true)
	ownerSession, ownerCSRF := keyPolicyOwner(t, fixture)
	engine := fixture.server.Engine()
	call := func(method, path, session, csrf, key, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := keyPolicyHTTP(t, engine, method, path, body, session, csrf, fixture.server.Config.Origin, "", http.Header{"Idempotency-Key": []string{key}})
		requireAuthStatus(t, response, status)
		return response
	}
	walletResponse := call(http.MethodPost, "/api/wallet/requests", ownerSession, ownerCSRF, uuid.NewString(), `{"kind":"topup","note":"fixture"}`, http.StatusOK)
	var walletRequest billing.WalletRequest
	if err := json.Unmarshal(authData(t, walletResponse), &walletRequest); err != nil || walletRequest.ID == "" {
		t.Fatalf("wallet request: %+v %v", walletRequest, err)
	}
	var credit billing.CreditOrder
	creditBody := fmt.Sprintf(`{"tenant_id":%q,"request_id":%q,"amount":"25","basis_kind":"paid","fiat_currency":"CNY","fiat_amount":"25","business_ref":"bank:terminal:http","proof_ref":"proof:terminal:http"}`, fixture.tenant, walletRequest.ID)
	creditResponse := call(http.MethodPost, "/api/platform/credits", operatorSession, operatorCSRF, uuid.NewString(), creditBody, http.StatusOK)
	if err := json.Unmarshal(authData(t, creditResponse), &credit); err != nil || credit.State != "pending" {
		t.Fatalf("credit: %+v %v", credit, err)
	}
	var refund billing.RefundOrder
	refundBody := fmt.Sprintf(`{"tenant_id":%q,"settlement_id":%q,"amount":"1","reason":"fixture original reason"}`, fixture.tenant, settlement)
	refundResponse := call(http.MethodPost, "/api/platform/refunds", operatorSession, operatorCSRF, uuid.NewString(), refundBody, http.StatusOK)
	if err := json.Unmarshal(authData(t, refundResponse), &refund); err != nil || refund.State != "pending" {
		t.Fatalf("refund: %+v %v", refund, err)
	}
	financialSnapshot := func() string {
		t.Helper()
		var snapshot string
		err := fixture.pool.QueryRow(ctx, `SELECT jsonb_build_array((SELECT count(*) FROM journals), (SELECT count(*) FROM journal_lines),
		 (SELECT count(*) FROM funding_receipts), (SELECT count(*) FROM funding_lot_events), (SELECT count(*) FROM funding_consumption_refund_lots),
		 (SELECT count(*) FROM projection_outbox), (SELECT refunded_amount FROM settlements WHERE id=$1),
		 (SELECT jsonb_object_agg(id,balance) FROM ledger_accounts))::text`, settlement).Scan(&snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	before := financialSnapshot()
	creditPath, refundPath := "/api/platform/credits/"+credit.ID, "/api/platform/refunds/"+refund.ID
	key := uuid.NewString()
	call(http.MethodGet, creditPath+"/termination", approverSession, "", key, "", http.StatusNotFound)
	call(http.MethodPost, creditPath+"/reject", adminSession, adminCSRF, key, `{"reason":"reason"}`, http.StatusForbidden)
	call(http.MethodPost, creditPath+"/reject", ownerSession, ownerCSRF, key, `{"reason":"reason"}`, http.StatusForbidden)
	call(http.MethodPost, creditPath+"/reject", approverSession, "", key, `{"reason":"reason"}`, http.StatusForbidden)
	call(http.MethodPost, creditPath+"/reject", approverSession, approverCSRF, "", `{"reason":"reason"}`, http.StatusBadRequest)
	for _, raw := range []string{`{"reason":"   "}`, `{"reason":"a\u0000b"}`, `{"reason":"first","reason":"duplicate"}`, `{"reason":"` + strings.Repeat("字", 67) + `"}`} {
		call(http.MethodPost, creditPath+"/reject", approverSession, approverCSRF, key, raw, http.StatusBadRequest)
	}
	fixture.server.Config.RecoveryMode = true
	call(http.MethodPost, creditPath+"/reject", approverSession, approverCSRF, key, `{"reason":"reason"}`, http.StatusServiceUnavailable)
	fixture.server.Config.RecoveryMode = false
	creditResult := call(http.MethodPost, creditPath+"/reject", approverSession, approverCSRF, key, `{"reason":"  payment proof incomplete  "}`, http.StatusOK)
	var receipt billing.OrderTermination
	if err := json.Unmarshal(authData(t, creditResult), &receipt); err != nil || receipt.ID != credit.ID || receipt.State != "rejected" || receipt.TerminalActor != approver || receipt.TerminalReason != "payment proof incomplete" || receipt.TerminalAt.IsZero() {
		t.Fatalf("credit receipt: %+v %v", receipt, err)
	}
	for _, replay := range []*httptest.ResponseRecorder{
		call(http.MethodGet, creditPath+"/termination", approverSession, "", key, "", http.StatusOK),
		call(http.MethodPost, creditPath+"/reject", approverSession, approverCSRF, key, `{"reason":"payment proof incomplete"}`, http.StatusOK),
	} {
		if !bytes.Equal(authData(t, creditResult), authData(t, replay)) {
			t.Fatal("credit replay returned a different receipt")
		}
	}
	call(http.MethodGet, creditPath+"/termination", otherApproverSession, "", key, "", http.StatusNotFound)
	call(http.MethodGet, creditPath+"/termination", approverSession, "", uuid.NewString(), "", http.StatusNotFound)
	conflict := call(http.MethodPost, creditPath+"/reject", approverSession, approverCSRF, key, `{"reason":"changed reason"}`, http.StatusConflict)
	if !strings.Contains(conflict.Body.String(), `"idempotency_conflict"`) {
		t.Fatal(conflict.Body.String())
	}
	call(http.MethodPost, creditPath+"/approve", approverSession, approverCSRF, uuid.NewString(), `{}`, http.StatusConflict)
	call(http.MethodPost, refundPath+"/withdraw", otherOperatorSession, otherOperatorCSRF, uuid.NewString(), `{"reason":"reason"}`, http.StatusForbidden)
	call(http.MethodPost, refundPath+"/withdraw", operatorSession, operatorCSRF, key, `{"reason":"reason"}`, http.StatusConflict)
	refundResult := call(http.MethodPost, refundPath+"/withdraw", operatorSession, operatorCSRF, uuid.NewString(), `{"reason":"maker corrected amount"}`, http.StatusOK)
	if err := json.Unmarshal(authData(t, refundResult), &receipt); err != nil || receipt.ID != refund.ID || receipt.State != "withdrawn" || receipt.TerminalActor != operator || receipt.TerminalReason != "maker corrected amount" {
		t.Fatalf("refund receipt: %+v %v", receipt, err)
	}
	call(http.MethodPost, refundPath+"/approve", approverSession, approverCSRF, uuid.NewString(), `{}`, http.StatusConflict)
	for path, reason := range map[string]string{"/api/platform/credits": "payment proof incomplete", "/api/platform/refunds": "maker corrected amount"} {
		listed := call(http.MethodGet, path, operatorSession, "", "", "", http.StatusOK)
		if !strings.Contains(listed.Body.String(), `"terminal_reason":"`+reason+`"`) || !strings.Contains(listed.Body.String(), `"terminal_actor"`) || !strings.Contains(listed.Body.String(), `"terminal_at"`) {
			t.Fatalf("safe terminal metadata missing: %s", listed.Body.String())
		}
	}
	var state, linked string
	var audited int
	if err := fixture.pool.QueryRow(ctx, `SELECT state, linked_order_id, (SELECT count(*) FROM audit_events WHERE (target=$2 AND action='credit.rejected') OR (target=$3 AND action='refund.withdrawn') OR (target=$1 AND action='wallet.request.closed')) FROM wallet_requests WHERE id=$1`, walletRequest.ID, credit.ID, refund.ID).Scan(&state, &linked, &audited); err != nil || state != "closed" || linked != credit.ID || audited != 3 {
		t.Fatalf("linked request state=%q link=%q audit=%d err=%v", state, linked, audited, err)
	}
	if after := financialSnapshot(); after != before {
		t.Fatalf("termination changed financial facts: before=%s after=%s", before, after)
	}
}
