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
