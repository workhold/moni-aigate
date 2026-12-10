package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRequestReconciliationExactHistoryAndRelease(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewayStream(t, false)}, nil)
	ctx := t.Context()
	response := fixture.request(t, ctx, true, true)
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	before := fixture.state(t, id)
	if before.billing != "pending_reconciliation" || before.attempts != 1 || before.settlements != 0 {
		t.Fatalf("fixture did not preserve the pending reservation: %+v", before)
	}
	var caseID, operator, approver string
	var deadline, caseCreated time.Time
	if err := fixture.pool.QueryRow(ctx, `SELECT x.id,x.created_at,v.deadline,
		(SELECT id FROM users WHERE platform_role='finance_operator'),(SELECT id FROM users WHERE platform_role='finance_approver')
		FROM reconciliation_cases x JOIN reservations v ON v.tenant_id=x.tenant_id AND v.request_id=x.request_id
		WHERE x.tenant_id=$1 AND x.request_id=$2`, fixture.tenant, id).Scan(&caseID, &caseCreated, &deadline, &operator, &approver); err != nil {
		t.Fatal(err)
	}
	adminSession, _ := probeAdmin(t, fixture)
	operatorSession, operatorCSRF := authSession(t, fixture.server, fixture.pool, operator, "", false, true)
	approverSession, approverCSRF := authSession(t, fixture.server, fixture.pool, approver, "", false, true)
	ownerSession, _ := keyPolicyOwner(t, fixture)
	otherTenant := uuid.NewString()
	authExec(t, fixture.pool, `INSERT INTO tenants(id,name) VALUES($1,'Unrelated reconciliation tenant')`, otherTenant)
	engine := fixture.server.Engine()
	listPath := "/api/platform/reconciliations"
	query := "?request_id=" + id + "&tenant_id=" + fixture.tenant
	lookupPath := "/api/platform/requests/" + id + "?tenant_id=" + fixture.tenant + "&source=text"
	get := func(path, session string, status int, code string) *httptest.ResponseRecorder {
		t.Helper()
		res := keyPolicyHTTP(t, engine, http.MethodGet, path, "", session, "", "", "", nil)
		requireAuthStatus(t, res, status)
		if code != "" && !strings.Contains(res.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("missing error code %q: %s", code, res.Body.String())
		}
		return res
	}
	type reconciliationRow struct {
		ID                string    `json:"id"`
		RequestID         string    `json:"request_id"`
		TenantID          string    `json:"tenant_id"`
		State             string    `json:"state"`
		Status            string    `json:"status"`
		ReservationStatus string    `json:"reservation_status"`
		Deadline          time.Time `json:"deadline"`
		SchemaID          string    `json:"schema_id"`
	}
	list := func(path, session string) []reconciliationRow {
		t.Helper()
		res := get(path, session, http.StatusOK, "")
		var result struct {
			Data       []reconciliationRow `json:"data"`
			RequestID  string              `json:"request_id"`
			NextCursor *string             `json:"next_cursor"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || result.Data == nil || result.RequestID == "" || result.NextCursor == nil || *result.NextCursor != "" {
			t.Fatalf("exact list lost the existing list envelope: %s (err=%v)", res.Body.String(), err)
		}
		return result.Data
	}
	checkLinked := func(session, wantCase, wantReservation string) {
		t.Helper()
		rows := list(listPath+query, session)
		if len(rows) != 1 || rows[0].ID != caseID || rows[0].RequestID != id || rows[0].TenantID != fixture.tenant ||
			rows[0].State != wantCase || rows[0].Status != wantCase || rows[0].ReservationStatus != wantReservation || rows[0].SchemaID == "" || !rows[0].Deadline.Equal(deadline) {
			t.Fatalf("exact case does not match stored case and reservation: %+v", rows)
		}
		var lookup requestLookup
		res := get(lookupPath, session, http.StatusOK, "")
		if err := json.Unmarshal(authData(t, res), &lookup); err != nil || lookup.RequestID != id || lookup.TenantID != fixture.tenant || lookup.Source != "text" || lookup.BillingStatus != wantReservation || lookup.Reconciliation == nil ||
			lookup.Reconciliation.ID != caseID || lookup.Reconciliation.State != wantCase || !lookup.Reconciliation.Deadline.Equal(deadline) {
			t.Fatalf("request detail did not match the linked case: %+v err=%v", lookup, err)
		}
	}
	for _, session := range []string{adminSession, operatorSession, approverSession} {
		checkLinked(session, "open", "pending_reconciliation")
	}
	get(listPath+query, ownerSession, http.StatusForbidden, "forbidden")
	get(lookupPath, ownerSession, http.StatusForbidden, "forbidden")
	get(listPath+query, "", http.StatusUnauthorized, "invalid_credentials")
	if results := list(listPath+"?request_id="+id+"&tenant_id="+otherTenant, adminSession); len(results) != 0 {
		t.Fatalf("foreign tenant matched the case: %+v", results)
	}
	if results := list(listPath+"?request_id="+uuid.NewString()+"&tenant_id="+fixture.tenant, adminSession); len(results) != 0 {
		t.Fatalf("absent request matched the case: %+v", results)
	}
	for _, suffix := range []string{
		"?request_id=" + id, "?tenant_id=" + fixture.tenant, "?request_id=&tenant_id=" + fixture.tenant,
		"?request_id=" + uuid.Nil.String() + "&tenant_id=" + fixture.tenant, "?request_id=" + strings.ToUpper(id) + "&tenant_id=" + fixture.tenant,
		query + "&request_id=" + id, query + "&tenant_id=" + fixture.tenant, query + "&cursor=", query + "&source=text", query + "&invalid=%zz",
	} {
		get(listPath+suffix, adminSession, http.StatusBadRequest, "invalid_reconciliation_filter")
	}
	if rows := list(listPath, adminSession); len(rows) != 1 || rows[0].ID != caseID {
		t.Fatalf("legacy list changed: %+v", rows)
	}
	encoded, err := json.Marshal(cursor{CreatedAt: caseCreated, ID: caseID})
	if err != nil {
		t.Fatal(err)
	}
	if rows := list(listPath+"?cursor="+base64.RawURLEncoding.EncodeToString(encoded), adminSession); len(rows) != 0 {
		t.Fatalf("legacy cursor was ignored: %+v", rows)
	}
	if after := fixture.state(t, id); after != before || fixture.posts.Load() != 1 {
		t.Fatalf("read operations changed billing or attempts: before=%+v after=%+v posts=%d", before, after, fixture.posts.Load())
	}

	release := func(session, csrf string, status int) {
		t.Helper()
		res := keyPolicyHTTP(t, engine, http.MethodPost, listPath+"/"+caseID+"/resolve", `{"action":"release","reason":"release original request hold"}`,
			session, csrf, fixture.server.Config.Origin, "", http.Header{"Idempotency-Key": []string{uuid.NewString()}})
		requireAuthStatus(t, res, status)
	}
	release(operatorSession, operatorCSRF, http.StatusForbidden)
	checkLinked(approverSession, "open", "pending_reconciliation")
	release(approverSession, approverCSRF, http.StatusOK)
	checkLinked(adminSession, "closed", "released")
	if after := fixture.state(t, id); after.billing != "released" || after.charge != 0 || after.settlements != 1 || after.held != 0 || after.attempts != 1 || fixture.posts.Load() != 1 {
		t.Fatalf("release or history read changed original request facts unexpectedly: %+v", after)
	}
	var auditCount int
	if err = fixture.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE tenant_scope=$1 AND target=$2 AND request_id=$3 AND actor=$4 AND action='reconciliation.released'`, fixture.tenant, caseID, id, approver).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("release audit count=%d error=%v", auditCount, err)
	}
}
