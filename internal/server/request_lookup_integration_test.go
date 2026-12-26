package server

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
)

func TestPlatformRequestLookupAuthorizationAndExactTextMediaFacts(t *testing.T) {
	failedUpstream := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }
	fixture := newGatewayFixture(t, []http.HandlerFunc{failedUpstream, gatewaySuccess(t)}, []int{http.StatusTooManyRequests})
	ctx := t.Context()
	request := fixture.request(t, ctx, false, false)
	_ = request.Body.Close()
	id := request.Header.Get("X-Request-ID")
	if request.StatusCode != http.StatusOK || fixture.posts.Load() != 2 {
		t.Fatalf("expected a request with two attempts: status=%d attempts=%d", request.StatusCode, fixture.posts.Load())
	}
	admin, _ := authUser(t, fixture.server, fixture.pool, "admin")
	var operator, approver, attemptID string
	authExec(t, fixture.pool, `UPDATE tenants SET name='Lookup test tenant' WHERE id=$1`, fixture.tenant)
	if err := fixture.pool.QueryRow(ctx, `SELECT
		(SELECT id FROM users WHERE platform_role='finance_operator'),(SELECT id FROM users WHERE platform_role='finance_approver'),
		(SELECT id FROM upstream_attempts WHERE request_id=$1 AND sequence=2)`, id).Scan(&operator, &approver, &attemptID); err != nil {
		t.Fatal(err)
	}
	componentID := uuid.NewString()
	authExec(t, fixture.pool, `INSERT INTO attempt_cost_components(id,tenant_id,attempt_id,component_id,layer,source,source_event_id,revision,currency,basis,amount_micro,as_of,evidence_ref) VALUES
		($3,$1,$2,'hidden-component-key','inner','fixture','hidden-source-event',1,'USD','contract',7,clock_timestamp(),'hidden-store-reference'),
		($4,$1,$2,'hidden-component-key','inner','fixture','hidden-source-event',2,'USD','invoice',0,clock_timestamp(),'hidden-store-reference'),
		($5,$1,$2,'other-hidden-component','inner','fixture','other-hidden-event',1,'CNY','unknown',NULL,clock_timestamp(),'hidden-store-reference')`,
		fixture.tenant, attemptID, uuid.NewString(), componentID, uuid.NewString())
	adminSession, _ := authSession(t, fixture.server, fixture.pool, admin, "", false, false)
	operatorSession, _ := authSession(t, fixture.server, fixture.pool, operator, "", false, false)
	approverSession, _ := authSession(t, fixture.server, fixture.pool, approver, "", false, false)
	ownerSession, _ := keyPolicyOwner(t, fixture)
	engine := fixture.server.Engine()
	lookup := func(path, session string, status int, code string) requestLookup {
		t.Helper()
		response := keyPolicyHTTP(t, engine, http.MethodGet, "/api/platform/requests/"+path, "", session, "", "", "", nil)
		requireAuthStatus(t, response, status)
		if code != "" && !strings.Contains(response.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("missing error code %q: %s", code, response.Body.String())
		}
		if status != http.StatusOK {
			return requestLookup{}
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("lookup response is cacheable")
		}
		for _, forbidden := range []string{"hello", "credential_id", "base_url", "ciphertext", "request_shape", "cost_snapshot", "hidden-component-key", "hidden-source-event", "hidden-store-reference", "provider_handle", "provider_reference"} {
			if strings.Contains(response.Body.String(), forbidden) {
				t.Fatalf("lookup exposed %q: %s", forbidden, response.Body.String())
			}
		}
		payload := authData(t, response)
		var wire struct {
			RouteRevision *string `json:"route_revision"`
		}
		if err := json.Unmarshal(payload, &wire); err != nil {
			t.Fatalf("route revision must use the console's exact decimal string contract: %v", err)
		}
		var data requestLookup
		if err := json.Unmarshal(payload, &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	lookup(id, "", http.StatusUnauthorized, "invalid_credentials")
	lookup(id, ownerSession, http.StatusForbidden, "forbidden")
	for _, invalid := range []string{"not-an-id", strings.ToUpper(id), uuid.Nil.String(), id + "?tenant_id=", id + "?tenant_id=" + uuid.Nil.String(), id + "?tenant_id=" + fixture.tenant + "&tenant_id=" + fixture.tenant, id + "?from=2026-01-01", id + "?tenant_id=%aa"} {
		lookup(invalid, adminSession, http.StatusBadRequest, "invalid_request_lookup")
	}
	lookup(uuid.NewString(), adminSession, http.StatusNotFound, "not_found")
	lookup(id+"?tenant_id="+uuid.NewString(), adminSession, http.StatusNotFound, "not_found")
	for _, session := range []string{adminSession, operatorSession, approverSession} {
		result := lookup(id+"?tenant_id="+fixture.tenant, session, http.StatusOK, "")
		if result.RequestID != id || result.Source != "text" || result.TenantID != fixture.tenant || result.TenantName != "Lookup test tenant" || result.BillingStatus != "settled" || result.RouteRevision == nil || len(result.Attempts) != 2 || len(result.RouteDecisions) != 2 {
			t.Fatalf("incorrect text identity, settlement, or attempt sequence: %+v", result)
		}
		if result.Reconciliation != nil {
			t.Fatalf("ordinary settled text request unexpectedly had a reconciliation: %+v", result.Reconciliation)
		}
		first, second := result.Attempts[0], result.Attempts[1]
		if first.Sequence != 1 || second.Sequence != 2 || second.ID != attemptID || first.ChannelVersionID == nil || second.ChannelVersionID == nil ||
			!strings.Contains(string(first.Cost), `"amount":"0"`) || !strings.Contains(string(first.Usage), `"status":"missing"`) ||
			!strings.Contains(string(second.Cost), `"status":"unknown"`) || !strings.Contains(string(second.Usage), `"quantity":"10"`) || len(result.RouteDecisions[0].Candidates) == 0 {
			t.Fatalf("unexpected attempt facts: first=%+v second=%+v decisions=%+v", first, second, result.RouteDecisions)
		}
		var components []struct {
			ID, Currency, Status string
			Amount               *string
		}
		if err := json.Unmarshal(second.CostComponents, &components); err != nil || len(components) != 2 || components[0].ID != componentID || components[0].Currency != "USD" || components[0].Status != "invoice" || components[0].Amount == nil || *components[0].Amount != "0" || components[1].Currency != "CNY" || components[1].Status != "unknown" || components[1].Amount != nil {
			t.Fatalf("unexpected components %+v err=%v", components, err)
		}
	}

	var owner string
	if err := fixture.pool.QueryRow(ctx, `SELECT owner_id FROM api_keys WHERE id=$1`, fixture.key).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	reserveMedia := func(requestID string) string {
		t.Helper()
		attempt := uuid.NewString()
		digest := sha256.Sum256([]byte(requestID))
		_, err := fixture.server.Billing.ReserveMedia(ctx, billing.MediaReserveInput{
			TenantID: fixture.tenant, UserID: owner, KeyID: fixture.key, RequestID: requestID, AttemptID: attempt,
			Operation: "image_generation", ModelKey: "mock-image-generation", ProfileVersion: "11111111-1111-4111-8111-111111111111",
			IdempotencyKey: "lookup:" + requestID, RequestDigest: digest[:], QuantityBound: 1, Deadline: time.Now().Add(time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		return attempt
	}
	mediaID := uuid.NewString()
	mediaAttempt := reserveMedia(mediaID)
	media := lookup(mediaID, adminSession, http.StatusOK, "")
	if media.Source != "media" || media.BillingStatus != "reserved" || string(media.Settlement) != "null" || string(media.Usage) != "null" || len(media.Attempts) != 1 || media.Attempts[0].ID != mediaAttempt || len(media.RouteDecisions) != 0 {
		t.Fatalf("media reservation did not retain absence of usage and settlement: %+v", media)
	}
	if _, err := fixture.server.Billing.FinalizeMedia(ctx, billing.MediaFinalizationInput{
		TenantID: fixture.tenant, RequestID: mediaID, AttemptID: mediaAttempt, Source: "adapter", SourceEventID: uuid.NewString(),
		Operation: "image_generation", Outcome: "completed", UsageState: "confirmed_final", Quantity: 1,
	}); err != nil {
		t.Fatal(err)
	}
	media = lookup(mediaID+"?tenant_id="+fixture.tenant, adminSession, http.StatusOK, "")
	if media.RouteRevision != nil || media.BillingStatus != "settled" || !strings.Contains(string(media.Settlement), `"charged_amount":"1"`) ||
		!strings.Contains(string(media.Usage), `"unit":"image"`) || !strings.Contains(string(media.Attempts[0].Cost), `"currency":"CNY"`) {
		t.Fatalf("wrong persisted media settlement or usage: %+v", media)
	}
	reserveMedia(id)
	lookup(id, adminSession, http.StatusConflict, "request_id_ambiguous")
	lookup(id+"?tenant_id="+fixture.tenant, adminSession, http.StatusConflict, "request_id_ambiguous")
	for _, source := range []string{"text", "media"} {
		qualified := lookup(id+"?tenant_id="+fixture.tenant+"&source="+source, adminSession, http.StatusOK, "")
		if qualified.RequestID != id || qualified.Source != source || qualified.TenantID != fixture.tenant || qualified.Reconciliation != nil {
			t.Fatalf("source did not disambiguate request: %+v", qualified)
		}
	}
	lookup(mediaID+"?tenant_id="+fixture.tenant+"&source=text", adminSession, http.StatusNotFound, "not_found")
	for _, query := range []string{"source=text", "tenant_id=" + fixture.tenant + "&source=", "tenant_id=" + fixture.tenant + "&source=other", "tenant_id=" + fixture.tenant + "&source=media&source=text"} {
		lookup(id+"?"+query, adminSession, http.StatusBadRequest, "invalid_request_lookup")
	}
	if fixture.posts.Load() != 2 {
		t.Fatal("lookup triggered upstream work")
	}
}

func TestPlatformRequestLookupRetainsProvisionalRetailAndSupplierQuantities(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewayStream(t, false)}, nil)
	ctx := t.Context()
	response := fixture.request(t, ctx, true, true)
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	var attempt string
	if err := fixture.pool.QueryRow(ctx, `SELECT id FROM upstream_attempts WHERE tenant_id=$1 AND request_id=$2`, fixture.tenant, id).Scan(&attempt); err != nil {
		t.Fatal(err)
	}
	_, err := fixture.server.Billing.RecordFinalization(ctx, billing.FinalizationInput{
		TenantID: fixture.tenant, RequestID: id, AttemptID: attempt, Source: "adapter", SourceEventID: uuid.NewString(),
		Usage:           billing.Usage{Status: "provisional", InputTokens: 7, OutputTokens: 0, TotalTokens: 7},
		ProtocolOutcome: "incomplete", TransportEndReason: "eof", DeliveryStage: "content", ContentWritten: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	lookup, err := fixture.server.readPlatformRequest(ctx, id, fixture.tenant, "", false)
	if err != nil || len(lookup.Attempts) != 1 || lookup.BillingStatus != "pending_reconciliation" || lookup.Settlement != nil {
		t.Fatalf("provisional observation changed the pending request: %+v err=%v", lookup, err)
	}
	for _, raw := range []json.RawMessage{lookup.Usage, lookup.Attempts[0].Usage} {
		var usage struct {
			Status     string
			Quantities []struct{ Dimension, Unit, Quantity string }
		}
		if err = json.Unmarshal(raw, &usage); err != nil || usage.Status != "provisional" || len(usage.Quantities) != 2 ||
			usage.Quantities[0].Dimension != "text_input_token" || usage.Quantities[0].Quantity != "7" ||
			usage.Quantities[1].Dimension != "text_output_token" || usage.Quantities[1].Quantity != "0" {
			t.Fatalf("exact provisional quantities unavailable: %+v err=%v", usage, err)
		}
	}
}
