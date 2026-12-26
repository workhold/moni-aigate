package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

type routeRevisionHTTPView struct {
	Data []struct {
		ID             string `json:"id"`
		Revision       int64  `json:"revision"`
		CreatedAt      string `json:"created_at"`
		ReleaseIntent  string `json:"release_intent"`
		Active         bool   `json:"active"`
		OfferManaged   *bool  `json:"offer_managed"`
		CurrentProfile bool   `json:"current_profile"`
		Bindings       []struct {
			ChannelID       string `json:"channel_id"`
			ChannelKind     string `json:"channel_kind"`
			IntegrationMode string `json:"integration_mode"`
			UpstreamModel   string `json:"upstream_model"`
		} `json:"bindings"`
	} `json:"data"`
	Next string `json:"next_cursor"`
}

func readRouteRevisionHTTP(t *testing.T, f *discoveryFixture) routeRevisionHTTPView {
	t.Helper()
	status, raw := f.call(t, http.MethodGet, "/api/platform/models/"+f.model+"/route-revisions", "", f.session, f.csrf)
	if status != http.StatusOK {
		t.Fatalf("route history returned HTTP %d: %s", status, raw)
	}
	for _, canary := range []string{"directory-secret", "local-fixture-secret", "base_url", "allowed_cidrs", "secret_ciphertext", "release_evidence_id", "cost_amount"} {
		if strings.Contains(string(raw), canary) {
			t.Fatalf("route history leaked %s: %s", canary, raw)
		}
	}
	var view routeRevisionHTTPView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestRouteRevisionHTTPHistoryAndNonMonotonicRollback(t *testing.T) {
	f := newDiscoveryFixture(t, "openai", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[]}`)) })
	path := "/api/platform/models/" + f.model + "/route-revisions"
	view := readRouteRevisionHTTP(t, f)
	if len(view.Data) != 2 || view.Data[0].Revision != 2 || !view.Data[0].Active || view.Data[1].Revision != 1 || view.Data[1].Active || view.Next != "" {
		t.Fatalf("unexpected initial history: %+v", view)
	}
	for _, row := range view.Data {
		if row.OfferManaged == nil || *row.OfferManaged || !row.CurrentProfile || row.ReleaseIntent != "test_only" || len(row.Bindings) != 1 || row.Bindings[0].ChannelKind != "direct" || row.Bindings[0].IntegrationMode != "embedded_adapter" || row.Bindings[0].UpstreamModel != "provider-model" || row.CreatedAt == "" {
			t.Fatalf("unsafe or incomplete route projection: %+v", row)
		}
	}
	if f.gets.Load() != 0 || f.posts.Load() != 0 {
		t.Fatal("route history performed provider I/O")
	}
	status, raw := f.call(t, http.MethodGet, path+"?cursor=not-a-cursor", "", f.session, f.csrf)
	if status != http.StatusBadRequest || !strings.Contains(string(raw), "invalid_cursor") {
		t.Fatalf("invalid cursor: %d %s", status, raw)
	}
	status, raw = f.call(t, http.MethodGet, "/api/platform/models/"+uuid.NewString()+"/route-revisions", "", f.session, f.csrf)
	if status != http.StatusOK || !strings.Contains(string(raw), `"data":[]`) {
		t.Fatalf("unknown model history: %d %s", status, raw)
	}
	status, raw = f.call(t, http.MethodPost, path+"/1/activate", `{"expected_revision":2}`, f.session, "")
	if status != http.StatusForbidden || !strings.Contains(string(raw), "csrf_invalid") {
		t.Fatalf("activation skipped CSRF: %d %s", status, raw)
	}
	f.server.Config.RecoveryMode = true
	status, raw = f.call(t, http.MethodPost, path+"/1/activate", `{"expected_revision":2}`, f.session, f.csrf)
	if status != http.StatusServiceUnavailable || !strings.Contains(string(raw), "recovery_mode") {
		t.Fatalf("activation skipped recovery gate: %d %s", status, raw)
	}
	f.server.Config.RecoveryMode = false
	if _, err := f.pool.Exec(context.Background(), `UPDATE sessions SET reauthenticated_at=NULL WHERE digest=$1`, f.server.Config.Secrets.Digest(f.session)); err != nil {
		t.Fatal(err)
	}
	status, raw = f.call(t, http.MethodPost, path+"/1/activate", `{"expected_revision":2}`, f.session, f.csrf)
	if status != http.StatusForbidden || !strings.Contains(string(raw), "reauth_required") {
		t.Fatalf("activation skipped reauthentication: %d %s", status, raw)
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE sessions SET reauthenticated_at=clock_timestamp() WHERE digest=$1`, f.server.Config.Secrets.Digest(f.session)); err != nil {
		t.Fatal(err)
	}
	status, raw = f.call(t, http.MethodPost, path+"/1/activate", `{"expected_revision":2}`, f.session, f.csrf)
	if status != http.StatusOK || !strings.Contains(string(raw), `"revision":1`) {
		t.Fatalf("non-monotonic rollback failed: %d %s", status, raw)
	}
	view = readRouteRevisionHTTP(t, f)
	if len(view.Data) != 2 || !view.Data[1].Active || view.Data[0].Active {
		t.Fatalf("rollback did not move only the active pointer: %+v", view)
	}
	status, raw = f.call(t, http.MethodPost, path+"/2/activate", `{"expected_revision":2}`, f.session, f.csrf)
	if status != http.StatusConflict {
		t.Fatalf("stale activation returned %d: %s", status, raw)
	}
	var active int64
	if err := f.pool.QueryRow(context.Background(), `SELECT active_revision FROM models WHERE id=$1`, f.model).Scan(&active); err != nil || active != 1 {
		t.Fatalf("stale activation changed route: %d %v", active, err)
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE users SET platform_role='finance_operator' WHERE id=$1`, f.actor); err != nil {
		t.Fatal(err)
	}
	status, raw = f.call(t, http.MethodGet, path, "", f.session, f.csrf)
	if status != http.StatusForbidden {
		t.Fatalf("non-admin read returned %d: %s", status, raw)
	}
	if f.gets.Load() != 0 || f.posts.Load() != 0 {
		t.Fatal(fmt.Sprintf("route activation unexpectedly performed provider I/O: gets=%d posts=%d", f.gets.Load(), f.posts.Load()))
	}
}

func TestRouteRevisionHTTPPagination(t *testing.T) {
	f := newDiscoveryFixture(t, "openai", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[]}`)) })
	for expected := int64(2); expected < 52; expected++ {
		if _, err := f.server.Catalog.Publish(context.Background(), f.actor, f.model, expected, []catalog.BindingInput{{ChannelID: f.channel, UpstreamModel: "provider-model", Weight: 1, MaxInflight: 4}}); err != nil {
			t.Fatalf("publish revision %d: %v", expected+1, err)
		}
	}
	path := "/api/platform/models/" + f.model + "/route-revisions"
	first := readRouteRevisionHTTP(t, f)
	if len(first.Data) != 50 || first.Next == "" {
		t.Fatalf("first route history page: rows=%d next=%q", len(first.Data), first.Next)
	}
	status, raw := f.call(t, http.MethodGet, path+"?cursor="+first.Next, "", f.session, f.csrf)
	if status != http.StatusOK {
		t.Fatalf("second route history page: %d %s", status, raw)
	}
	var second routeRevisionHTTPView
	if err := json.Unmarshal(raw, &second); err != nil || len(second.Data) != 2 || second.Next != "" {
		t.Fatalf("second route history payload: rows=%d next=%q err=%v", len(second.Data), second.Next, err)
	}
	seen, active := map[string]bool{}, 0
	for _, row := range append(first.Data, second.Data...) {
		if seen[row.ID] {
			t.Fatalf("duplicate route history row %s", row.ID)
		}
		seen[row.ID] = true
		if row.Active {
			active++
		}
	}
	if len(seen) != 52 || active != 1 {
		t.Fatalf("pagination lost or duplicated route history: rows=%d active=%d", len(seen), active)
	}
	if f.gets.Load() != 0 || f.posts.Load() != 0 {
		t.Fatal("route history pagination performed provider I/O")
	}
}

func TestRouteRevisionHTTPOfferManaged(t *testing.T) {
	f := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider I/O") })
	ctx := t.Context()
	if revision := publishGatewayK3Offer(t, f.gatewayFixture); revision != 2 {
		t.Fatal("expected a published offer on the second revision")
	}
	var model, channel, version string
	if err := f.pool.QueryRow(ctx, `SELECT m.id,c.id,c.current_version FROM models m CROSS JOIN channels c
		WHERE m.public_name='k3-dynamic' AND c.name='upstream-0'`).Scan(&model, &channel, &version); err != nil {
		t.Fatal(err)
	}
	observer, _ := authUser(t, f.server, f.pool, "platform_observer")
	observerSession, observerCSRF := authSession(t, f.server, f.pool, observer, "", true, true)
	finance, _ := authUser(t, f.server, f.pool, "finance_operator")
	financeSession, _ := authSession(t, f.server, f.pool, finance, "", true, true)
	base := "/api/platform/models/" + model
	history := base + "/route-revisions"
	checkReads := func(active int64) {
		t.Helper()
		for _, session := range []string{f.session, observerSession} {
			status, raw := f.call(t, http.MethodGet, history, "", session, "")
			var view routeRevisionHTTPView
			if status != http.StatusOK || json.Unmarshal(raw, &view) != nil || len(view.Data) != 2 {
				t.Fatalf("expected two readable revisions, got status %d", status)
			}
			for _, row := range view.Data {
				if row.OfferManaged == nil || !*row.OfferManaged || row.Active != (row.Revision == active) {
					t.Errorf("revision %d did not retain model ownership or active status", row.Revision)
				}
			}
			status, raw = f.call(t, http.MethodGet, "/api/platform/models", "", session, "")
			var models struct {
				Data []struct {
					ID      string `json:"id"`
					Managed bool   `json:"service_offer_managed"`
				} `json:"data"`
			}
			if status != http.StatusOK || json.Unmarshal(raw, &models) != nil {
				t.Fatalf("models status %d", status)
			}
			found := false
			for _, row := range models.Data {
				if row.ID == model {
					found = row.Managed
				}
				if row.ID == f.model && row.Managed {
					t.Error("unrelated model marked managed")
				}
			}
			if !found {
				t.Error("offer management missing from model list")
			}
		}
	}
	if status, _ := f.call(t, http.MethodGet, history, "", financeSession, ""); status != http.StatusForbidden {
		t.Fatal("finance read managed routes")
	}
	checkReads(2)
	binding := fmt.Sprintf(`{"channel_id":%q,"expected_channel_version_id":%q,"upstream_model":"deepseek-chat","weight":1,"max_inflight":4}`, channel, version)
	full := fmt.Sprintf(`{"expected_revision":2,"bindings":[%s]}`, binding)
	edit := fmt.Sprintf(`{"expected_revision":2,"preserve_existing_policy":true,"cost_policy":{"mode":"manual","unknown_cost_policy":"allow"},"bindings":[%s]}`, binding)
	state := func() string {
		t.Helper()
		var value string
		err := f.pool.QueryRow(ctx, `SELECT jsonb_build_array(
			(SELECT active_revision FROM models WHERE id=$1),(SELECT count(*) FROM route_policy_versions),
			(SELECT count(*) FROM model_bindings),(SELECT count(*) FROM service_offer_versions),
			(SELECT count(*) FROM audit_events),(SELECT count(*) FROM reservations),
			(SELECT count(*) FROM settlements),(SELECT count(*) FROM journals))::text`, model).Scan(&value)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := state()
	for _, check := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"POST", history + "/1/activate", `{"expected_revision":1}`, 409, "conflict"},
		{"PUT", base + "/bindings", strings.Replace(full, `"expected_revision":2`, `"expected_revision":1`, 1), 409, "revision_conflict"},
		{"PUT", base + "/bindings", strings.Replace(edit, `"expected_revision":2`, `"expected_revision":1`, 1), 409, "revision_conflict"},
		{"POST", history + "/2/activate", `{"expected_revision":2}`, 200, ""},
		{"PUT", base + "/bindings", edit, 422, "route_edit_managed"},
		{"PUT", base + "/bindings", full, 422, "route_edit_managed"},
		{"POST", history + "/1/activate", `{"expected_revision":2}`, 422, "route_edit_managed"},
	} {
		if status, _ := f.call(t, check.method, check.path, check.body, observerSession, observerCSRF); status != 403 {
			t.Errorf("observer %s status %d", check.method, status)
		}
		status, raw := f.call(t, check.method, check.path, check.body, f.session, f.csrf)
		if status != check.status || check.code != "" && !strings.Contains(string(raw), `"code":"`+check.code+`"`) || check.status == 200 && !strings.Contains(string(raw), `"revision":2`) {
			t.Errorf("%s %s expected %d %s, got %d %s", check.method, check.path, check.status, check.code, status, raw)
		}
	}
	if after := state(); after != before || f.posts.Load() != 0 || f.gets.Load() != 0 {
		t.Errorf("managed writes changed state: %s -> %s", before, after)
	}
	// A legacy pointer to a pre-offer revision must not re-enable ordinary edits.
	if _, err := f.pool.Exec(ctx, `UPDATE models SET active_revision=1 WHERE id=$1`, model); err != nil {
		t.Fatal(err)
	}
	checkReads(1)
	// Restoring an unassigned active pointer cannot unlock the editor either.
	if _, err := f.pool.Exec(ctx, `UPDATE models SET active_revision=0 WHERE id=$1`, model); err != nil {
		t.Fatal(err)
	}
	checkReads(0)
}
