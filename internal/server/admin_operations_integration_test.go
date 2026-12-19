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
	if err := json.Unmarshal(raw, &created); err != nil || created.Data.ID == "" || created.Data.State != catalog.AdminOperationPrepared {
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
	if strings.Contains(string(raw), "private-key") || detail.Data.Operation.State != catalog.AdminOperationRejected {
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
