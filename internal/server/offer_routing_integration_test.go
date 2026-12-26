package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

func offerRead(t *testing.T, f *discoveryFixture, session, path string, want int, out any) {
	t.Helper()
	status, body := f.call(t, http.MethodGet, "/api/platform/"+path, "", session, "")
	if status != want {
		t.Fatalf("%s status %d, want %d: %.300s", path, status, want, body)
	}
	for _, key := range []string{"credential_id", "secret_ciphertext", "allowed_cidrs", "base_url", "local-fixture-secret", "request_shape", "approval_evidence_id", "policy_snapshot", "candidates_digest", "session_id", "K3 private withdrawal"} {
		if strings.Contains(string(body), key) {
			t.Fatalf("workbench leaked %s", key)
		}
	}
	if out != nil {
		var result struct{ Data json.RawMessage }
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(result.Data, out); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOfferRoutingSelectionAndEmptyModel(t *testing.T) {
	f := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider I/O") })
	id, err := f.server.Catalog.CreateModel(t.Context(), f.actor, catalog.ModelInput{PublicName: "empty_%", ContextLimit: 100, OutputLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	var hits struct{ Items []struct{ ID string } }
	offerRead(t, f, f.session, "offer-routing?q=%25", 200, &hits)
	if len(hits.Items) != 1 || hits.Items[0].ID != id {
		t.Fatalf("literal substring search: %+v", hits)
	}
	path := "models/" + id + "/offer-routing"
	var empty struct {
		ID                   string
		Managed              bool
		Policy, Offer, Price any
		Candidates, Samples  []any
	}
	offerRead(t, f, f.session, path, 200, &empty)
	if empty.ID != id || empty.Managed || empty.Policy != nil || empty.Offer != nil || empty.Price != nil || empty.Candidates == nil || empty.Samples == nil || len(empty.Candidates)+len(empty.Samples) != 0 {
		t.Fatalf("unpublished model: %+v", empty)
	}
	var normal struct {
		ID         string
		Managed    bool
		Policy     struct{ Revision int }
		Candidates []struct{ Release string }
	}
	offerRead(t, f, f.session, "models/"+f.model+"/offer-routing", 200, &normal)
	if normal.ID != f.model || normal.Managed || normal.Policy.Revision != 2 || len(normal.Candidates) != 1 || normal.Candidates[0].Release != "not_attached" {
		t.Fatalf("ordinary model: %+v", normal)
	}
	for _, invalid := range []string{"offer-routing?q=a&q=b", "offer-routing?sort=1", "models/INVALID/offer-routing", path + "?q=bad"} {
		offerRead(t, f, f.session, invalid, 400, nil)
	}
	offerRead(t, f, f.session, "models/"+uuid.NewString()+"/offer-routing", 404, nil)
	if f.gets.Load()+f.posts.Load() != 0 {
		t.Fatal("read contacted provider")
	}
}

func TestOfferRoutingK3EvidenceAndDurableReplay(t *testing.T) {
	gateway := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, gatewayJSON)
	}}, nil)
	f := &discoveryFixture{gatewayFixture: gateway}
	f.session, f.csrf = probeAdmin(t, gateway)
	publishGatewayK3OfferWithStickiness(t, gateway, &routing.StickinessPolicy{Enabled: true, MaxAgeS: 300, BreakOn: []string{"health"}})
	var model string
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM models WHERE public_name='k3-dynamic'").Scan(&model); err != nil {
		t.Fatal(err)
	}
	response := k3GatewayPost(t, gateway, uuid.NewString(), nil)
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	id := response.Header.Get("X-Request-ID")
	assertK3Charged(t, gateway, id)
	path := "models/" + model + "/offer-routing"
	replay := path + "/" + id + "?tenant_id=" + f.tenant + "&revision=2"
	observer, _ := authUser(t, f.server, f.pool, "platform_observer")
	viewer, _ := authSession(t, f.server, f.pool, observer, "", true, true)
	finance, _ := authUser(t, f.server, f.pool, "finance_operator")
	denied, _ := authSession(t, f.server, f.pool, finance, "", true, true)
	for _, url := range []string{"offer-routing", path, replay} {
		offerRead(t, f, denied, url, 403, nil)
	}
	for _, session := range []string{viewer, f.session} {
		var detail struct {
			ID      string
			Managed bool
			Price   *struct{ ID string }
			Policy  struct {
				Revision   int
				Stickiness *routing.StickinessPolicy
			}
			Offer struct {
				State, Kind  string
				PriceSource  string `json:"price_source"`
				PriceCurrent bool   `json:"price_current"`
				Disclosure   *struct {
					Product string
					Rules   []any
				}
				Task string
			}
			Candidates []struct {
				Quality string
				Score   *int
				Bound   *int
			}
			Samples []struct {
				ID       string
				Attempts []string
				Sticky   bool
			}
		}
		offerRead(t, f, session, path, 200, &detail)
		if detail.ID != model || !detail.Managed || detail.Policy.Revision != 2 || detail.Price == nil || detail.Price.ID == "" || detail.Policy.Stickiness == nil || detail.Policy.Stickiness.MaxAgeS != 300 || detail.Offer.State != "test_active" || detail.Offer.Kind != "branded_dynamic" || detail.Offer.Task != "coding_non_reasoning" || detail.Offer.Disclosure == nil || len(detail.Offer.Disclosure.Rules) == 0 || len(detail.Candidates) != 2 || detail.Candidates[0].Quality != "meets_policy" || detail.Candidates[0].Score == nil {
			t.Fatalf("offer view lost evidence: %+v", detail)
		}
		if detail.Offer.PriceSource != "default" || !detail.Offer.PriceCurrent {
			t.Fatal("offer retail price not identified in its own pricing domain")
		}
		if detail.Candidates[0].Bound == nil || *detail.Candidates[0].Bound != 900000 {
			t.Fatal("quality threshold comparison bound missing")
		}
		if len(detail.Samples) != 1 || detail.Samples[0].ID != id || len(detail.Samples[0].Attempts) != 1 || detail.Samples[0].Attempts[0] != "deepseek-chat" {
			t.Fatalf("sample: %+v", detail.Samples)
		}
	}
	if _, err := f.pool.Exec(t.Context(), `INSERT INTO quality_evidence_withdrawals(evidence_id,withdrawn_by,reason) SELECT e.id,e.approved_by,'K3 private withdrawal' FROM quality_evidence e JOIN physical_models p ON p.id=e.physical_model_id WHERE p.logical_model_id=$1 AND p.upstream_model='deepseek-chat'`, model); err != nil {
		t.Fatal(err)
	}
	var changed struct{ Candidates []struct{ Quality string } }
	offerRead(t, f, viewer, path, 200, &changed)
	if len(changed.Candidates) != 2 || changed.Candidates[0].Quality != "quality_evidence_withdrawn" || changed.Candidates[1].Quality != "meets_policy" {
		t.Fatalf("updated quality state: %+v", changed)
	}
	var result struct {
		Steps []struct {
			Verdict    string
			Candidates []any
		}
	}
	offerRead(t, f, viewer, replay, 200, &result)
	if len(result.Steps) != 1 || result.Steps[0].Verdict != "matched" || len(result.Steps[0].Candidates) != 2 {
		t.Fatalf("replay must use the stored decision: %+v", result)
	}
	for _, bad := range []string{strings.Replace(replay, model, f.model, 1), strings.Replace(replay, f.tenant, uuid.NewString(), 1), strings.Replace(replay, "revision=2", "revision=1", 1)} {
		offerRead(t, f, viewer, bad, 404, nil)
	}
	for _, bad := range []string{replay + "&revision=2", replay + "&extra=1", path + "/" + id} {
		offerRead(t, f, viewer, bad, 400, nil)
	}
	if _, err := f.pool.Exec(t.Context(), "UPDATE models SET active_revision=1 WHERE id=$1", model); err != nil {
		t.Fatal(err)
	}
	var inactive struct {
		Managed bool
		Offer   any
		Samples []any
	}
	offerRead(t, f, viewer, path, 200, &inactive)
	if !inactive.Managed || inactive.Offer != nil || len(inactive.Samples) != 0 {
		t.Fatalf("cross-revision disclosure or samples: %+v", inactive)
	}
	if f.posts.Load() != 1 {
		t.Fatal("read replayed a model request")
	}
	assertK3Charged(t, gateway, id)
}

func TestOfferRoutingReleaseWithdrawalDoesNotChangePublishIntent(t *testing.T) {
	f := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider I/O") })
	evidence, err := f.server.Catalog.RecordChannelProfileEvidence(t.Context(), f.actor, httpReleaseInput(t, f))
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"expected_revision":2,"release_intent":"commercial","bindings":[{"channel_id":%q,"upstream_model":"provider-model","priority":1,"weight":1,"max_inflight":2,"release_evidence_id":%q}]}`, f.channel, evidence.ID)
	path := "models/" + f.model
	if status, _ := f.call(t, "PUT", "/api/platform/"+path+"/bindings", body, f.session, f.csrf); status != 200 {
		t.Fatalf("commercial fixture status %d", status)
	}
	check := func(state string) {
		t.Helper()
		var detail struct {
			Policy struct {
				Intent   string `json:"release_intent"`
				Revision int
			}
			Candidates []struct{ Release string }
		}
		offerRead(t, f, f.session, path+"/offer-routing", 200, &detail)
		if detail.Policy.Intent != "commercial" || detail.Policy.Revision != 3 || len(detail.Candidates) != 1 || detail.Candidates[0].Release != state {
			t.Fatalf("release marker: %+v", detail)
		}
	}
	check("attached")
	if err = f.server.Catalog.WithdrawChannelProfileEvidence(t.Context(), f.actor, evidence.ID, "supplier_review_closed"); err != nil {
		t.Fatal(err)
	}
	check("withdrawn")
	if f.gets.Load()+f.posts.Load() != 0 {
		t.Fatal("read contacted provider")
	}
}

func TestOfferRoutingLegacyAndMissingSnapshotsNeverClaimReplay(t *testing.T) {
	for _, check := range []struct{ raw, verdict string }{{`{"algorithm_version":"legacy-v1"}`, "recorded"}, {`{"algorithm_version":"dynamic-v2"}`, "insufficient"}, {`{}`, "insufficient"}} {
		if got := offerReplayVerdict([]byte(check.raw)); got != check.verdict {
			t.Fatalf("expected %s got %s", check.verdict, got)
		}
	}
}
