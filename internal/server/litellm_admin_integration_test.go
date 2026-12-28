package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/adminconnector"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func TestLiteLLMAdminReadOnly(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	ctx := t.Context()
	var calls atomic.Int32
	access := "sk-litellm-" + strings.Repeat("m", 24)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.RequestURI() != "/model/info" ||
			request.Header.Get("Authorization") != "Bearer "+access || request.Header.Get("Cookie") != "" {
			t.Error("unexpected management request")
		}
		writer.Header().Set("Content-Type", "application/json")
		call := calls.Add(1)
		if call == 3 {
			writer.WriteHeader(403)
			fmt.Fprint(writer, `{"detail":"private upstream error"}`)
			return
		}
		weight := "0.000001"
		if call > 1 {
			weight = "0.000002"
		}
		fmt.Fprintf(writer, `{"data":[{"model_name":"public","litellm_params":{"model":"openai/upstream","api_base":"https://upstream.invalid/v1","custom_llm_provider":"openai","api_key":"private-key"},"model_info":{"id":"dep-1","db_model":true,"input_cost_per_token":%s,"output_cost_per_token":0}},{"model_name":"public","litellm_params":{"model":"anthropic/other"},"model_info":{"id":"dep-2","db_model":false}}]}`, weight)
	}))
	t.Cleanup(upstream.Close)
	store := fixture.server.Catalog
	direct := fixture.channel
	channel, version, err := store.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: "litellm", BaseURL: upstream.URL + "/v1", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "litellm", Secret: "{{SECRET_hc9qezxd}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.channel = channel
	if _, err = store.Publish(ctx, fixture.actor, fixture.model, 2, []catalog.BindingInput{{ChannelID: channel, UpstreamModel: "public", Weight: 1, MaxInflight: 1}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "connections.json")
	data := fmt.Sprintf(`[{"name":"reader","service_url":"%s/v1","admin_url":"%s","token":"%s"}]`, upstream.URL, upstream.URL, access)
	if err = os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	fixture.server.Config.LiteLLMAdminConnectionsFile = file
	path := fixture.path("/litellm")
	check := func(method, url, body, session, csrf string, expected int) []byte {
		t.Helper()
		status, raw := fixture.call(t, method, url, body, session, csrf)
		if status != expected {
			t.Fatalf("%s %s status %d want %d: %s", method, url, status, expected, raw)
		}
		for _, hidden := range []string{access, "private-key", "private upstream error"} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal("management details exposed")
			}
		}
		return raw
	}
	read := func() catalog.LiteLLMView {
		t.Helper()
		var response struct {
			Data catalog.LiteLLMView `json:"data"`
		}
		raw := check("GET", path, "", fixture.session, "", 200)
		if err := json.Unmarshal(raw, &response); err != nil || response.Data.VersionID != version {
			t.Fatalf("invalid read response: %v", err)
		}
		return response.Data
	}
	input := func(observation string) string {
		return fmt.Sprintf(`{"expected_version":%q,"expected_observation":%q,"connection":"reader"}`, version, observation)
	}
	var finance string
	if err = fixture.pool.QueryRow(ctx, `SELECT id FROM users WHERE platform_role='finance_operator'`).Scan(&finance); err != nil {
		t.Fatal(err)
	}
	other, otherCSRF := authSession(t, fixture.server, fixture.pool, finance, "", true, true)
	check("GET", path, "", other, "", 403)
	check("GET", "/api/platform/channels/"+direct+"/litellm", "", fixture.session, "", 404)
	check("POST", path+"/refresh", input(""), other, otherCSRF, 403)
	check("POST", path+"/refresh", input(""), fixture.session, "", 403)
	check("POST", path+"/refresh", `{"admin_url":"https://example.org"}`, fixture.session, fixture.csrf, 400)
	if initial := read(); initial.Current != nil || calls.Load() != 0 {
		t.Fatal("history read caused a dispatch")
	}
	check("POST", path+"/refresh", input(""), fixture.session, fixture.csrf, 200)
	first := read()
	assertSupplySnapshot(t, fixture, channel, 2, -1)
	if first.Current == nil || first.Previous != nil || len(first.Current.Deployments) != 2 || !first.Current.Deployments[0].DBModel || first.Current.Deployments[0].InputCostPerToken == nil {
		t.Fatalf("incorrect initial snapshot: %+v", first.Current)
	}
	check("POST", path+"/refresh", input(""), fixture.session, fixture.csrf, 409)
	check("POST", path+"/refresh", input(first.ObservationID), fixture.session, fixture.csrf, 200)
	second := read()
	if second.Previous == nil || *second.Current.Deployments[0].InputCostPerToken == *second.Previous.Deployments[0].InputCostPerToken {
		t.Fatal("second snapshot lost the cost diff")
	}
	if err = store.RecordLiteLLMObservation(ctx, first.LiteLLMTarget, fixture.actor, "reader", upstream.URL, "read_failed", nil); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("late refresh overwrote the latest snapshot")
	}
	check("POST", path+"/refresh", input(second.ObservationID), fixture.session, fixture.csrf, 200)
	failed := read()
	assertSupplySnapshot(t, fixture, channel, len(second.Current.Deployments), 1)
	if failed.ErrorCode != "access_denied" || failed.Previous == nil || failed.Current == nil || calls.Load() != 3 {
		t.Fatalf("failed refresh lost snapshot history: %+v", failed)
	}
	var safe bool
	if err = fixture.pool.QueryRow(ctx, `SELECT count(*)=3 AND bool_and(coalesce(deployments::text,'') NOT LIKE '%private%') FROM litellm_model_observations WHERE channel_id=$1`, channel).Scan(&safe); err != nil || !safe {
		t.Fatal("unexpected data stored")
	}
	assertLiteLLMConnectorContract(t, fixture, channel, direct, access)
}

func assertLiteLLMConnectorContract(t *testing.T, fixture *discoveryFixture, channel, direct, access string) {
	t.Helper()
	path := fixture.path("/admin-connector")
	status, raw := fixture.call(t, "GET", path, "", fixture.session, "")
	if status != 200 {
		t.Fatalf("admin connector status %d: %s", status, raw)
	}
	for _, hidden := range []string{access, "private-key", "private upstream error"} {
		if strings.Contains(string(raw), hidden) {
			t.Fatal("admin connector leaked management details")
		}
	}
	var response struct {
		Data struct {
			Capabilities adminconnector.Capabilities `json:"capabilities"`
			Current      *adminconnector.Snapshot    `json:"current"`
			Previous     *adminconnector.Snapshot    `json:"previous"`
			ChangePlan   *adminconnector.ChangePlan  `json:"change_plan"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	capabilities := response.Data.Capabilities
	if capabilities.Kind != "litellm" || !capabilities.ReadSnapshot || !capabilities.BuildChangePlan || capabilities.Write ||
		capabilities.BlockedReason != "" || len(capabilities.Connections) != 1 || capabilities.Connections[0] != "reader" {
		t.Fatalf("unexpected capabilities: %+v", capabilities)
	}
	if response.Data.Current == nil || len(response.Data.Current.Resources) != 2 {
		t.Fatalf("missing generic snapshot: %+v", response.Data.Current)
	}
	resource := response.Data.Current.Resources[0]
	if resource.ID != "dep-1" || resource.Name != "public" || len(resource.Models) != 1 || resource.Models[0] != "public" {
		t.Fatalf("unexpected resource projection: %+v", resource)
	}
	fields := map[string]string{}
	for _, field := range resource.Fields {
		fields[field.Name] = field.Value
	}
	if fields["config_source"] != "database" || fields["litellm_model"] != "openai/upstream" || fields["input_cost_per_token"] == "unknown" {
		t.Fatalf("unexpected field projection: %+v", fields)
	}
	configOnly := response.Data.Current.Resources[1]
	for _, field := range configOnly.Fields {
		if field.Name == "config_source" && field.Value != "config" {
			t.Fatalf("config.yaml deployment mislabeled: %+v", field)
		}
	}
	if response.Data.ChangePlan == nil || response.Data.ChangePlan.Summary.Change != 1 {
		t.Fatalf("cost change not reported: %+v", response.Data.ChangePlan)
	}
	if status, _ := fixture.call(t, "GET", "/api/platform/channels/"+direct+"/admin-connector", "", fixture.session, ""); status != 404 {
		t.Fatalf("direct channel exposed a management connector: %d", status)
	}
}

func TestLiteLLMAdminProjectsOldAndNewSnapshots(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	ctx := t.Context()
	const token = "ObScUrE-FiXtUrE-Token"
	const canary = "hidden-suffix-fixture"
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		model := "public"
		if calls.Add(1) > 1 {
			model = "public-" + token
		}
		fmt.Fprintf(w, `{"data":[{"model_name":%q,"litellm_params":{"model":"upstream","api_base":"https://current.invalid/v1/%s?key=%s#%s"},"model_info":{"id":"a","db_model":true}}]}`, model, canary, canary, canary)
	}))
	t.Cleanup(upstream.Close)
	channel, version, err := fixture.server.Catalog.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: "litellm-history", BaseURL: upstream.URL + "/v1", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "litellm", Secret: "relay-fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.channel = channel
	file := filepath.Join(t.TempDir(), "connections.json")
	configuration := fmt.Sprintf(`[{"name":"reader","service_url":"%s/v1","admin_url":"%s","token":"%s"}]`, upstream.URL, upstream.URL, token)
	if err = os.WriteFile(file, []byte(configuration), 0600); err != nil {
		t.Fatal(err)
	}
	fixture.server.Config.LiteLLMAdminConnectionsFile = file
	// Append a pre-projection snapshot that cannot be rewritten in place.
	legacy := fmt.Sprintf(`[{"id":"a","model_name":"public","litellm_model":"upstream","api_base":"https://previous.invalid/path?sig=%s","db_model":true},{"id":"b","model_name":"public","litellm_model":"other","api_base":"http://u:%s@private.invalid","db_model":true},{"id":"c","model_name":"public","litellm_model":"other","api_base":"https://%s.invalid/v1","db_model":true}]`, canary, canary, token)
	const previousID = "94c34b90-0752-4296-bdf5-4bec81bbd538"
	_, err = fixture.pool.Exec(ctx, `INSERT INTO litellm_model_observations(id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,deployments)
		VALUES($1,$2,$3,$4,'reader',$5,'',$6)`, previousID, channel, version, fixture.actor, upstream.URL, legacy)
	if err != nil {
		t.Fatal(err)
	}
	path := fixture.path("/litellm")
	observer, _ := authUser(t, fixture.server, fixture.pool, "platform_observer")
	observerSession, observerCSRF := authSession(t, fixture.server, fixture.pool, observer, "", true, true)
	refresh := func(expected string, responseCode string) {
		t.Helper()
		body := fmt.Sprintf(`{"expected_version":%q,"expected_observation":%q,"connection":"reader"}`, version, expected)
		if status, _ := fixture.call(t, "POST", path+"/refresh", body, observerSession, observerCSRF); status != 403 {
			t.Fatal("observer refreshed a management connection")
		}
		status, raw := fixture.call(t, "POST", path+"/refresh", body, fixture.session, fixture.csrf)
		if status != 200 || !strings.Contains(string(raw), `"error_code":"`+responseCode+`"`) || strings.Contains(string(raw), token) || strings.Contains(string(raw), canary) {
			t.Error("unexpected refresh response")
		}
	}
	refresh(previousID, "")
	view, err := fixture.server.Catalog.LiteLLMView(ctx, channel)
	if err != nil || view.Current == nil || view.Previous == nil || len(view.Current.Deployments) != 1 || len(view.Previous.Deployments) != 3 {
		t.Fatal("missing snapshots")
	}
	if view.Current.Deployments[0].APIBase != "https://current.invalid" || view.Previous.Deployments[0].APIBase != "https://previous.invalid" || view.Previous.Deployments[1].APIBase != "" {
		t.Error("catalog exposed unprojected API base")
	}
	refresh(view.ObservationID, "incomplete")
	for _, session := range []string{fixture.session, observerSession} {
		for _, suffix := range []string{"/litellm", "/admin-connector"} {
			status, raw := fixture.call(t, "GET", fixture.path(suffix), "", session, "")
			if status != 200 || strings.Contains(strings.ToLower(string(raw)), strings.ToLower(token)) || strings.Contains(string(raw), canary) || strings.Contains(string(raw), "private.invalid") || !strings.Contains(string(raw), `"error_code":"incomplete"`) {
				t.Error("unexpected management response or unsafe historical data")
			}
			for _, origin := range []string{"https://current.invalid", "https://previous.invalid"} {
				count := 1
				if suffix == "/admin-connector" {
					count = 2
				} // resource and change plan
				if strings.Count(string(raw), `"`+origin+`"`) != count {
					t.Error("origin missing from snapshot or change plan")
				}
			}
		}
	}
	if calls.Load() != 2 {
		t.Error("read or denied refresh contacted upstream")
	}
	var safe bool
	err = fixture.pool.QueryRow(ctx, `SELECT count(*)=2 AND count(*) FILTER (WHERE error_code='incomplete' AND deployments IS NULL)=1
		AND bool_and(strpos(o::text,$2)=0 AND strpos(o::text,$3)=0)
		AND (SELECT count(*)=2 AND bool_and(strpos(a::text,$2)=0 AND strpos(a::text,$3)=0) FROM audit_events a WHERE action LIKE 'channel.litellm.%')
		FROM litellm_model_observations o WHERE channel_id=$1 AND id<>$4`, channel, token, canary, previousID).Scan(&safe)
	if err != nil || !safe {
		t.Error("snapshot or audit storage mismatch", err)
	}

	_, err = fixture.pool.Exec(ctx, `INSERT INTO litellm_model_observations(id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,deployments)
		VALUES('44a82609-e02e-4944-81d5-747a8dec2fda',$1,$2,$3,'reader',$4,'',$5)`, channel, version, fixture.actor, upstream.URL,
		fmt.Sprintf(`[{"id":"a","model_name":"old-%s","litellm_model":"upstream","api_base":"","db_model":true}]`, token))
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/litellm", "/admin-connector"} {
		status, raw := fixture.call(t, "GET", fixture.path(suffix), "", observerSession, "")
		if status != 200 || strings.Contains(string(raw), token) || !strings.Contains(string(raw), `"current":null`) || !strings.Contains(string(raw), `"previous":null`) {
			t.Error("unsafe stored metadata must not become a snapshot or change plan")
		}
	}
}
