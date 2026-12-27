package server

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
	"github.com/moni-ai/moni-aigate/internal/reporting"
)

type profitResponse struct {
	Lookup       requestLookup
	Report       reporting.RequestRow
	AsOf         time.Time `json:"as_of"`
	Observations []struct {
		AttemptID            string `json:"attempt_id"`
		Phase                string
		Conflict             bool
		DownstreamIDRecorded *bool `json:"downstream_id_recorded"`
	}
}

func readTestProfit(t *testing.T, f *gatewayFixture, session, id, query string, status int) profitResponse {
	t.Helper()
	response := authHTTP(t, f.server, http.MethodGet, "/api/platform/requests/"+id+"/profit"+query, session, "", "", nil)
	requireAuthStatus(t, response, status)
	var data profitResponse
	if status != http.StatusOK {
		return data
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("request profit response was cacheable")
	}
	for _, forbidden := range []string{"hidden-", "hello", "evidence_digest", "credential_id", "downstream_request_id", "source_event_id", "evidence_ref", "incoming_evidence", "request_shape", "base_url", "final_account_alias"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("request profit exposed %q", forbidden)
		}
	}
	if err := json.Unmarshal(authData(t, response), &data); err != nil {
		t.Fatal(err)
	}
	if data.Lookup.RequestID != id || data.Report.RequestID != id || data.Lookup.TenantID != f.tenant || data.Report.TenantID != f.tenant || data.AsOf.IsZero() || data.Observations == nil {
		t.Fatalf("profit identity or snapshot mismatch: %+v", data)
	}
	return data
}

func TestRequestProfitOfferUsesOperatingRowAndRedactsEvidence(t *testing.T) {
	success := gatewaySuccess(t)
	f := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "hidden-downstream-id")
		success(w, r)
	}}, nil)
	publishGatewayProfitOffer(t, f)
	ctx := t.Context()
	response := f.request(t, ctx, false, false)
	_ = response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	if response.StatusCode != 200 {
		t.Fatal(response.StatusCode)
	}
	var attempt, operator, approver string
	if err := f.pool.QueryRow(ctx, `SELECT a.id,(SELECT id FROM users WHERE platform_role='finance_operator'),(SELECT id FROM users WHERE platform_role='finance_approver') FROM upstream_attempts a WHERE request_id=$1`, id).Scan(&attempt, &operator, &approver); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM execution_evidence WHERE outer_attempt_id=$1`, attempt).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected two persisted execution observations")
		}
		time.Sleep(20 * time.Millisecond)
	}
	authExec(t, f.pool, `INSERT INTO execution_evidence_conflicts(id,evidence_id,incoming_digest,incoming_evidence)
	SELECT $1,id,repeat('1',64),'{"actual_model":"hidden-model"}' FROM execution_evidence WHERE outer_attempt_id=$2 AND source_event_id=$2||':finalization'`, uuid.NewString(), attempt)
	// Run HTTP reads using the same restricted database role as the app.
	procurementMeterApplication(t, f)
	admin, _ := authUser(t, f.server, f.pool, "admin")
	observer, _ := authUser(t, f.server, f.pool, "platform_observer")
	owner, _ := keyPolicyOwner(t, f)
	readTestProfit(t, f, "", id, "", 401)
	readTestProfit(t, f, owner, id, "", 403)
	var session string
	for _, actor := range []string{operator, approver, observer, admin} {
		session, _ = authSession(t, f.server, f.pool, actor, "", false, false)
		data := readTestProfit(t, f, session, id, "", 200)
		if data.Report.OfferVersionID == "" || data.Report.TaskClass != "coding_non_reasoning" || data.Report.ProviderCost["CNY"] != "2" || data.Report.ProvisionalGrossMargin == nil || data.Report.BillConfirmedGrossMargin != nil {
			t.Fatalf("contract cost classified incorrectly: %+v", data.Report)
		}
		if len(data.Observations) != 2 || data.Observations[0].AttemptID != attempt || data.Observations[0].Phase != "execution" || data.Observations[0].DownstreamIDRecorded == nil || !*data.Observations[0].DownstreamIDRecorded || data.Observations[1].Phase != "finalization" || data.Observations[1].DownstreamIDRecorded != nil || !data.Observations[1].Conflict {
			t.Fatalf("execution facts lost: %+v", data.Observations)
		}
	}
	readTestProfit(t, f, session, "bad", "", 400)
	readTestProfit(t, f, session, id, "?source=text", 400)
	readTestProfit(t, f, session, id, "?tenant_id="+f.tenant+"&tenant_id="+f.tenant, 400)
	readTestProfit(t, f, session, id, "?tenant_id="+uuid.NewString(), 404)
	if err := f.server.Billing.RecordCostCorrection(ctx, billing.CostCorrectionInput{TenantID: f.tenant, AttemptID: attempt, OperationID: uuid.NewString(), EvidenceRef: "invoice:hidden-proof", Basis: "invoice", ActorID: operator, Amount: 0}); err != nil {
		t.Fatal(err)
	}
	data := readTestProfit(t, f, session, id, "?tenant_id="+f.tenant+"&source=text", 200)
	report, err := reporting.Read(ctx, f.pool, reporting.Filter{From: data.Lookup.CreatedAt.Add(-time.Second), To: data.Lookup.CreatedAt.Add(time.Second), TenantID: f.tenant})
	if err != nil || len(report.Requests) != 1 || !reflect.DeepEqual(report.Requests[0], data.Report) || data.Report.ProviderCost["CNY"] != "0" || data.Report.BillConfirmedGrossMargin == nil || data.Report.CostAsOf == nil || f.posts.Load() != 1 {
		t.Fatalf("invoice correction differs from operating row: %+v err=%v", data.Report, err)
	}
}

func TestRequestProfitSeparatesTextFallbackAndMediaWithSameID(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(429) }, gatewaySuccess(t)}, []int{429})
	ctx := t.Context()
	response := f.request(t, ctx, false, false)
	_ = response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	if response.StatusCode != 200 || f.posts.Load() != 2 {
		t.Fatalf("expected fallback success, got %d", response.StatusCode)
	}
	var owner, attempt string
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT owner_id FROM api_keys WHERE id=$1),id FROM upstream_attempts WHERE request_id=$2 AND sequence=2`, f.key, id).Scan(&owner, &attempt); err != nil {
		t.Fatal(err)
	}
	authExec(t, f.pool, `INSERT INTO attempt_cost_components(id,tenant_id,attempt_id,component_id,layer,source,source_event_id,revision,currency,basis,amount_micro,as_of,evidence_ref) VALUES
	($3,$1,$2,'hidden-component','inner','fixture','hidden-event',1,'USD','contract',17,clock_timestamp(),'hidden-proof'),
	($4,$1,$2,'hidden-component','inner','fixture','hidden-event',2,'USD','invoice',3,clock_timestamp(),'hidden-proof')`, f.tenant, attempt, uuid.NewString(), uuid.NewString())
	digest := sha256.Sum256([]byte(id))
	mediaID := uuid.NewString()
	_, err := f.server.Billing.ReserveMedia(ctx, billing.MediaReserveInput{TenantID: f.tenant, UserID: owner, KeyID: f.key, RequestID: id, AttemptID: mediaID, Operation: "image_generation", ModelKey: "mock-image-generation", ProfileVersion: "11111111-1111-4111-8111-111111111111", IdempotencyKey: "profit:" + id, RequestDigest: digest[:], QuantityBound: 1, Deadline: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	// Run HTTP reads using the same restricted database role as the app.
	procurementMeterApplication(t, f)
	admin, _ := authUser(t, f.server, f.pool, "admin")
	session, _ := authSession(t, f.server, f.pool, admin, "", false, false)
	query := "?tenant_id=" + f.tenant
	readTestProfit(t, f, session, id, query, 409)
	text := readTestProfit(t, f, session, id, query+"&source=text", 200)
	if text.Report.AttemptCount != 2 || text.Report.ProviderCost["USD"] != "3" || text.Report.ProviderCost["CNY"] != "0" || text.Report.UnknownProviderCosts != 1 || text.Report.GrossMargin != nil || len(text.Lookup.RouteDecisions) != 2 {
		t.Fatalf("failed and successful attempts or unknown cost lost: %+v", text.Report)
	}
	media := readTestProfit(t, f, session, id, query+"&source=media", 200)
	if media.Report.AttemptCount != 1 || media.Report.UnsettledRequests != 1 || media.Report.GrossMargin != nil || len(media.Observations) != 0 || len(media.Report.ProviderCost) != 0 || media.Lookup.Attempts[0].ID != mediaID {
		t.Fatal("unsettled media request mixed with text request")
	}
	if _, err = f.server.Billing.FinalizeMedia(ctx, billing.MediaFinalizationInput{TenantID: f.tenant, RequestID: id, AttemptID: mediaID, Source: "adapter", SourceEventID: uuid.NewString(), Operation: "image_generation", Outcome: "completed", UsageState: "confirmed_final", Quantity: 1}); err != nil {
		t.Fatal(err)
	}
	media = readTestProfit(t, f, session, id, query+"&source=media", 200)
	if media.Report.Charged != "1" || media.Report.UnsettledRequests != 0 || len(media.Report.ProviderCost) != 1 || media.Report.ProviderCost["CNY"] == "" || f.posts.Load() != 2 {
		t.Fatalf("media settlement mismatch: %+v", media.Report)
	}
	// The media settlement applies to its own attempt only. A second attempt
	// cannot inherit that cost or supply a second copy of the same charge.
	authExec(t, f.pool, `INSERT INTO media_attempts(tenant_id,id,request_id,supplier_rate_per_million,delivery_state)
		VALUES($1,$2,$3,100,'failed')`, f.tenant, uuid.NewString(), id)
	responseMulti := authHTTP(t, f.server, http.MethodGet, "/api/platform/requests/"+id+"/profit"+query+"&source=media", session, "", "", nil)
	requireAuthStatus(t, responseMulti, 200)
	var multi struct {
		Lookup requestLookup
		Report json.RawMessage
	}
	if err = json.Unmarshal(authData(t, responseMulti), &multi); err != nil || string(multi.Report) != "null" || len(multi.Lookup.Attempts) != 2 || !strings.Contains(string(multi.Lookup.Attempts[1].Cost), `"status":"unknown"`) {
		t.Fatal("workbench attributed the media settlement to an unrelated attempt or lost the original facts")
	}
}
