package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func TestAdminOperationHTTPContract(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	ctx := t.Context()
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	desired := json.RawMessage(`{"blocked":true}`)
	_, desiredDigest, err := catalog.CanonicalAdminOperation(catalog.PrepareAdminOperationInput{
		Kind: "litellm", ResourceType: "deployment", ResourceID: "dep-1",
		BaselineDigest: digest("baseline"), Desired: desired,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"kind":"litellm","resource_type":"deployment","resource_id":"dep-1","baseline_digest":"%s","desired":{"blocked":true},"digest":"%s"}`,
		digest("baseline"), desiredDigest)
	// A digest mismatch must be rejected before any write.
	status, raw := fixture.call(t, "POST", "/api/platform/admin-operations", strings.Replace(body, desiredDigest, strings.Repeat("0", 64), 1), fixture.session, fixture.csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("digest mismatch accepted: %d %s", status, raw)
	}
	status, raw = fixture.call(t, "POST", "/api/platform/admin-operations", body, fixture.session, fixture.csrf)
	if status != http.StatusOK {
		t.Fatalf("prepare status %d: %s", status, raw)
	}
	var created struct {
		Data catalog.AdminOperation `json:"data"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.Data.ID == "" || created.Data.State != catalog.AdminOperationPrepared || string(created.Data.Desired) != string(desired) {
		t.Fatalf("invalid prepare response: %v %s", err, raw)
	}
	// Same resource again conflicts while the first is non-terminal.
	if status, _ = fixture.call(t, "POST", "/api/platform/admin-operations", body, fixture.session, fixture.csrf); status != http.StatusConflict {
		t.Fatalf("duplicate writer status %d", status)
	}
	// Observer reads but never writes.
	observer := uuid.NewString()
	authExec(t, fixture.pool, `INSERT INTO users(id,email,password_hash,platform_role) VALUES($1,$2,'fixture','platform_observer')`, observer, observer+"@observer.invalid")
	observerRaw, observerCSRF := authSession(t, fixture.server, fixture.pool, observer, "", true, false)
	if status, _ = fixture.call(t, "GET", "/api/platform/admin-operations/"+created.Data.ID, "", observerRaw, ""); status != http.StatusOK {
		t.Fatalf("observer read status %d", status)
	}
	if status, _ = fixture.call(t, "GET", "/api/platform/admin-operations", "", observerRaw, ""); status != http.StatusOK {
		t.Fatalf("observer list status %d", status)
	}
	if status, _ = fixture.call(t, "POST", "/api/platform/admin-operations", body, observerRaw, observerCSRF); status != http.StatusForbidden {
		t.Fatalf("observer write status %d", status)
	}
	// Finance has no access at all.
	finance, _ := authUser(t, fixture.server, fixture.pool, "finance_operator")
	financeRaw, _ := authSession(t, fixture.server, fixture.pool, finance, "", true, false)
	if status, _ = fixture.call(t, "GET", "/api/platform/admin-operations", "", financeRaw, ""); status != http.StatusForbidden {
		t.Fatalf("finance read status %d", status)
	}
	// reconcile refuses a non-unknown operation, and rejects without evidence.
	reconcile := fmt.Sprintf(`{"to_state":"rejected","reason":"not applied","readback_digest":"%s"}`, digest("readback"))
	if status, _ = fixture.call(t, "POST", "/api/platform/admin-operations/"+created.Data.ID+"/reconcile", reconcile, fixture.session, fixture.csrf); status != http.StatusConflict {
		t.Fatalf("reconcile on non-unknown status %d", status)
	}
	// Force unknown, then reconcile without a read-back digest.
	if _, err := fixture.server.Catalog.TransitionAdminOperation(ctx, fixture.actor, created.Data.ID,
		catalog.AdminOperationPrepared, catalog.AdminOperationUnknown, "probe", ""); err != nil {
		t.Fatal(err)
	}
	if status, _ = fixture.call(t, "POST", "/api/platform/admin-operations/"+created.Data.ID+"/reconcile",
		`{"to_state":"rejected","reason":"not applied"}`, fixture.session, fixture.csrf); status != http.StatusUnprocessableEntity {
		t.Fatalf("evidence-free reconcile status %d", status)
	}
	if status, _ = fixture.call(t, "POST", "/api/platform/admin-operations/"+created.Data.ID+"/reconcile", reconcile, fixture.session, fixture.csrf); status != http.StatusOK {
		t.Fatalf("evidence-backed reconcile status %d", status)
	}
	// Detail exposes the appended event and the frozen desired.
	status, raw = fixture.call(t, "GET", "/api/platform/admin-operations/"+created.Data.ID, "", fixture.session, "")
	var detail struct {
		Data struct {
			Operation catalog.AdminOperation        `json:"operation"`
			Events    []catalog.AdminOperationEvent `json:"events"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil || status != http.StatusOK || len(detail.Data.Events) != 2 {
		t.Fatalf("invalid detail: %d %v %s", status, err, raw)
	}
	if strings.Contains(string(raw), "private-key") || detail.Data.Operation.State != catalog.AdminOperationRejected ||
		string(detail.Data.Operation.Desired) != `{"blocked":true}` || detail.Data.Events[1].Reason != "not_applied_confirmed" {
		t.Fatalf("detail leaked or wrong state: %s", raw)
	}
}

func TestAdminOperationStartupRecoveryLocksPrepared(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	ctx := t.Context()
	store := fixture.server.Catalog
	input := catalog.PrepareAdminOperationInput{
		Kind: "new_api", ResourceType: "channel", ResourceID: "42",
		BaselineDigest: strings.Repeat("a", 64), Desired: json.RawMessage(`{"weight":4}`),
	}
	_, digest, err := catalog.CanonicalAdminOperation(input)
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.PrepareAdminOperation(ctx, fixture.actor, input, digest)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after the intent was written but before dispatch.
	if err = fixture.server.RecoverAdminOperations(ctx); err != nil {
		t.Fatal(err)
	}
	operation, events, err := store.AdminOperation(ctx, first.ID)
	if err != nil || operation.State != catalog.AdminOperationUnknown || len(events) != 1 || events[0].Reason != "startup_recovery" {
		t.Fatalf("startup did not lock prepared as unknown: %+v %+v %v", operation, events, err)
	}
	// A second startup run is a no-op: unknown is already non-terminal and
	// must not accumulate duplicate recovery events.
	if err = fixture.server.RecoverAdminOperations(ctx); err != nil {
		t.Fatal(err)
	}
	_, events, err = store.AdminOperation(ctx, first.ID)
	if err != nil || len(events) != 1 {
		t.Fatalf("recovery was not idempotent: %+v %v", events, err)
	}
	// The slot is still held, so a new intent on the same resource conflicts.
	if _, err = store.PrepareAdminOperation(ctx, fixture.actor, input, digest); err == nil {
		t.Fatal("recovered unknown released the writer slot")
	}
}

func TestAdminOperationRejectsAmbiguousAndSensitiveJSONBeforeWrite(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected downstream I/O") })
	body := func(id, desired string) string {
		digest := sha256.Sum256([]byte(desired))
		return fmt.Sprintf(`{"kind":"litellm","resource_type":"deployment","resource_id":"%s","baseline_digest":"%s","desired":%s,"digest":"%x"}`, id, strings.Repeat("a", 64), desired, digest)
	}
	const valid = `{"blocked":true}`
	for name, input := range map[string]string{
		"duplicate envelope": strings.Replace(body("dep-1", valid), `"kind":`, `"kind":"sentinel","kind":`, 1),
		"duplicate intent":   strings.Replace(body("dep-2", valid), valid, `{"blocked":"sentinel","blocked":true}`, 1),
		"trailing JSON":      body("dep-3", valid) + `{"token":"sentinel"}`,
		"secret field":       body("dep-4", `{"api_key":"sentinel","blocked":true}`),
		"secret resource":    body("sk-sentinel", valid),
	} {
		status, raw := fixture.call(t, "POST", "/api/platform/admin-operations", input, fixture.session, fixture.csrf)
		if status != http.StatusBadRequest || strings.Contains(string(raw), "sentinel") {
			t.Errorf("%s: status=%d or unsafe error", name, status)
		}
	}
	var writes int
	if err := fixture.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM admin_operations)
	    + (SELECT count(*) FROM audit_events WHERE action LIKE 'admin_operation.%')`).Scan(&writes); err != nil || writes != 0 {
		t.Fatalf("invalid intents produced %d rows: %v", writes, err)
	}
}

func TestAdminOperationLegacyRedactionAndReconcile(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected downstream I/O") })
	observer, _ := authUser(t, fixture.server, fixture.pool, "platform_observer")
	observerSession, _ := authSession(t, fixture.server, fixture.pool, observer, "", true, false)
	const path = "/api/platform/admin-operations"
	const unsafeDesired = `{"blocked":true,"api_key":"sentinel"}`
	back := strings.Repeat("b", 64)
	for _, tc := range []struct{ target, reason, kind, typ, resource string }{
		{"applied", "applied_confirmed", "litellm", "deployment", "dep-1"},
		{"partial_needs_review", "partial_needs_review", "litellm", "deployment", "sk-sentinel"},
		{"rejected", "not_applied_confirmed", "sentinel", "sentinel", "https://sentinel.invalid"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			id := uuid.NewString()
			authExec(t, fixture.pool, `INSERT INTO admin_operations(id,kind,resource_type,resource_id,baseline_digest,desired,actor,state)
				VALUES($1,$2,$3,$4,$5,$6,$7,'unknown')`, id, tc.kind, tc.typ, tc.resource, strings.Repeat("a", 64), unsafeDesired, fixture.actor)
			authExec(t, fixture.pool, `INSERT INTO admin_operation_events(id,operation_id,actor,from_state,to_state,reason)
				VALUES($1,$2,$3,'prepared','unknown','legacy reason sentinel')`, uuid.NewString(), id, fixture.actor)
			checkSafe := func(status int, raw []byte) {
				t.Helper()
				if status != http.StatusOK || !strings.Contains(string(raw), id) || strings.Contains(string(raw), "sentinel") || !strings.Contains(string(raw), `"desired":null`) {
					t.Errorf("unsafe or missing legacy record, HTTP %d", status)
				}
			}
			for _, session := range []string{fixture.session, observerSession} {
				checkSafe(fixture.call(t, "GET", path, "", session, ""))
				checkSafe(fixture.call(t, "GET", path+"/"+id, "", session, ""))
			}
			reconcile := func(reason, evidence string) (int, []byte) {
				body := fmt.Sprintf(`{"to_state":"%s","reason":"%s","readback_digest":"%s"}`, tc.target, reason, evidence)
				return fixture.call(t, "POST", path+"/"+id+"/reconcile", body, fixture.session, fixture.csrf)
			}
			for _, reason := range []string{"free text sentinel", "startup_recovery"} {
				if status, raw := reconcile(reason, back); status != http.StatusUnprocessableEntity || strings.Contains(string(raw), "sentinel") {
					t.Fatalf("unapproved reason accepted or reflected, HTTP %d", status)
				}
			}
			if status, _ := reconcile(tc.reason, ""); status != http.StatusUnprocessableEntity {
				t.Fatalf("missing readback accepted, HTTP %d", status)
			}
			checkSafe(reconcile(tc.reason, back))
			status, raw := fixture.call(t, "GET", path+"/"+id, "", observerSession, "")
			checkSafe(status, raw)
			if !strings.Contains(string(raw), `"reason":"redacted"`) || !strings.Contains(string(raw), tc.reason) || !strings.Contains(string(raw), back) {
				t.Error("missing redaction marker or safe reconcile evidence")
			}
			var intact bool
			err := fixture.pool.QueryRow(t.Context(), `SELECT desired = $2::jsonb AND resource_id = $3 AND state = $4
				AND (SELECT count(*) FROM admin_operation_events WHERE operation_id=$1) = 2
				AND EXISTS(SELECT 1 FROM admin_operation_events WHERE operation_id=$1 AND reason='legacy reason sentinel')
				AND EXISTS(SELECT 1 FROM audit_events WHERE target=$1 AND action='admin_operation.'||$4)
				FROM admin_operations WHERE id=$1`, id, unsafeDesired, tc.resource, tc.target).Scan(&intact)
			if err != nil || !intact {
				t.Errorf("original journal or reconcile audit missing: %v", err)
			}
		})
	}
}
