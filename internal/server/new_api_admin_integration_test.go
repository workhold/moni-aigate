package server

import (
	"context"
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

func TestNewAPIAdminReadOnly(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	ctx := t.Context()
	var calls atomic.Int32
	access := "nap_" + strings.Repeat("x", 43)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.RequestURI() != "/api/channel/?p=1&page_size=50" ||
			request.Header.Get("Authorization") != "Bearer "+access || request.Header.Get("Cookie") != "" {
			t.Error("unexpected management request")
		}
		writer.Header().Set("Content-Type", "application/json")
		call := calls.Add(1)
		if call == 3 {
			writer.WriteHeader(403)
			fmt.Fprint(writer, `{"message":"private upstream error"}`)
			return
		}
		fmt.Fprintf(writer, `{"success":true,"data":{"page":1,"page_size":50,"total":1,"items":[{"id":10,"name":"local","models":"zeta,chat","status":1,"priority":2,"weight":%d,"model_mapping":"{\"chat\":\"mapped\"}","key":"private-key","header_override":"private-header"}]}}`, call)
	}))
	t.Cleanup(upstream.Close)
	store := fixture.server.Catalog
	direct := fixture.channel
	channel, version, err := store.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: "new-api", BaseURL: upstream.URL + "/v1", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "new_api", Secret: "service-fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.channel = channel
	if _, err = store.Publish(ctx, fixture.actor, fixture.model, 2, []catalog.BindingInput{{ChannelID: channel, UpstreamModel: "chat", Weight: 1, MaxInflight: 1}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "connections.json")
	data := fmt.Sprintf(`[{"name":"reader","service_url":"%s/v1","admin_url":"%s","token":"%s"}]`, upstream.URL, upstream.URL, access)
	if err = os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	fixture.server.Config.NewAPIAdminConnectionsFile = file
	path := fixture.path("/new-api")
	check := func(method, url, body, session, csrf string, expected int) []byte {
		t.Helper()
		status, raw := fixture.call(t, method, url, body, session, csrf)
		if status != expected {
			t.Fatalf("%s %s status %d want %d", method, url, status, expected)
		}
		for _, hidden := range []string{access, "service-fixture", "private-key", "private-header", "private upstream error"} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal("management details exposed")
			}
		}
		return raw
	}
	read := func() catalog.NewAPIView {
		t.Helper()
		var response struct {
			Data catalog.NewAPIView `json:"data"`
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
	check("GET", "/api/platform/channels/"+direct+"/new-api", "", fixture.session, "", 404)
	check("POST", path+"/refresh", input(""), other, otherCSRF, 403)
	check("POST", path+"/refresh", input(""), fixture.session, "", 403)
	check("POST", path+"/refresh", `{"admin_url":"https://example.org"}`, fixture.session, fixture.csrf, 400)
	if initial := read(); initial.Current != nil || calls.Load() != 0 {
		t.Fatal("history read caused a dispatch")
	}
	check("POST", path+"/refresh", input(""), fixture.session, fixture.csrf, 200)
	first := read()
	assertSupplySnapshot(t, fixture, channel, 1, -1)
	if first.Current == nil || first.Previous != nil || len(first.Current.Channels) != 1 || len(first.Bindings) != 1 || first.Bindings[0].Revision != "3" || first.Bindings[0].UpstreamModel != "chat" || first.Current.Channels[0].Mapping["chat"] != "mapped" {
		t.Fatal("incorrect initial snapshot or route")
	}
	check("POST", path+"/refresh", input(""), fixture.session, fixture.csrf, 409)
	check("POST", path+"/refresh", input(first.ObservationID), fixture.session, fixture.csrf, 200)
	second := read()
	if err = store.RecordNewAPIObservation(ctx, first.NewAPITarget, fixture.actor, "reader", upstream.URL, "read_failed", nil); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("late refresh overwrote the latest snapshot")
	}
	check("POST", path+"/refresh", input(second.ObservationID), fixture.session, fixture.csrf, 200)
	failed := read()
	assertSupplySnapshot(t, fixture, channel, len(second.Current.Channels), 1)
	if failed.ErrorCode != "access_denied" || failed.Previous == nil || failed.Current == nil || failed.Current.Channels[0].Weight != "2" || failed.Previous.Channels[0].Weight != "1" || calls.Load() != 3 {
		t.Fatal("failed refresh lost snapshot comparison or dispatched extra requests")
	}
	var safe bool
	if err = fixture.pool.QueryRow(ctx, `SELECT count(*)=3 AND bool_and(coalesce(channels::text,'') NOT LIKE '%private%') FROM new_api_observations WHERE channel_id=$1`, channel).Scan(&safe); err != nil || !safe {
		t.Fatal("unexpected data stored")
	}
	assertAdminConnectorContract(t, fixture, channel, direct, access, &calls)
	if _, err = fixture.pool.Exec(ctx, `INSERT INTO new_api_observations(id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,channels)
		VALUES('6f6d1125-4a54-4824-abc6-9710381da553',$1,$2,$3,$4,$5,'','[]'::jsonb)`, channel, version, fixture.actor, "old-"+access, upstream.URL); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/new-api", "/admin-connector"} {
		raw := check("GET", fixture.path(suffix), "", fixture.session, "", 200)
		if !strings.Contains(string(raw), `"current":null`) {
			t.Error("unsafe historical connection name was displayed")
		}
	}
}

// assertAdminConnectorContract exercises the generic read-only management plane
// on top of the real New API adapter: capabilities, snapshot projection, change
// plan, RBAC and redaction.
func assertAdminConnectorContract(t *testing.T, fixture *discoveryFixture, channel, direct, access string, calls *atomic.Int32) {
	t.Helper()
	path := fixture.path("/admin-connector")
	var finance string
	if err := fixture.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE platform_role='finance_operator'`).Scan(&finance); err != nil {
		t.Fatal(err)
	}
	other, _ := authSession(t, fixture.server, fixture.pool, finance, "", true, false)
	check := func(session string, expected int) []byte {
		t.Helper()
		status, raw := fixture.call(t, "GET", path, "", session, "")
		if status != expected {
			t.Fatalf("admin connector status %d want %d: %s", status, expected, raw)
		}
		for _, hidden := range []string{access, "private-key", "private-header", "private upstream error"} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal("admin connector leaked management details")
			}
		}
		return raw
	}
	check(other, 403)
	status, _ := fixture.call(t, "GET", "/api/platform/channels/"+direct+"/admin-connector", "", fixture.session, "")
	if status != 404 {
		t.Fatalf("direct channel exposed a management connector: %d", status)
	}
	raw := check(fixture.session, 200)
	var response struct {
		Data struct {
			Capabilities struct {
				Kind            string   `json:"kind"`
				ReadSnapshot    bool     `json:"read_snapshot"`
				BuildChangePlan bool     `json:"build_change_plan"`
				Write           bool     `json:"write"`
				BlockedReason   string   `json:"blocked_reason"`
				Connections     []string `json:"connections"`
			} `json:"capabilities"`
			Current    *adminconnector.Snapshot   `json:"current"`
			Previous   *adminconnector.Snapshot   `json:"previous"`
			ChangePlan *adminconnector.ChangePlan `json:"change_plan"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	capabilities := response.Data.Capabilities
	if capabilities.Kind != "new_api" || !capabilities.ReadSnapshot || !capabilities.BuildChangePlan || capabilities.Write ||
		capabilities.BlockedReason != "" || len(capabilities.Connections) != 1 || capabilities.Connections[0] != "reader" {
		t.Fatalf("unexpected capabilities: %+v", capabilities)
	}
	if response.Data.Current == nil || response.Data.Previous == nil || response.Data.ChangePlan == nil {
		t.Fatalf("missing snapshot or change plan: %+v", response.Data)
	}
	if len(response.Data.Current.Resources) != 1 || response.Data.Current.Resources[0].ID != "10" {
		t.Fatalf("unexpected projected resources: %+v", response.Data.Current.Resources)
	}
	if response.Data.ChangePlan.Summary.Change != 1 || len(response.Data.ChangePlan.Changes) != 1 ||
		response.Data.ChangePlan.Changes[0].Kind != adminconnector.ChangeModify {
		t.Fatalf("weight change was not planned: %+v", response.Data.ChangePlan)
	}
	before := calls.Load()
	check(fixture.session, 200)
	if calls.Load() != before {
		t.Fatal("reading the admin connector view dispatched a downstream request")
	}
}
