package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func TestSub2APIAdminReadOnly(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	ctx := t.Context()
	var calls atomic.Int32
	access := "adm_sc_" + strings.Repeat("0", 24) + "_" + strings.Repeat("a", 64)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.Header.Get("x-api-key") != access || request.Header.Get("Cookie") != "" {
			t.Error("unexpected Sub2API management request")
		}
		call := calls.Add(1)
		if call == 7 {
			writer.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(writer, `{"message":"private error"}`)
			return
		}
		items := map[string]any{}
		switch request.URL.Path {
		case "/api/v1/admin/accounts":
			items = map[string]any{"id": 7, "name": fmt.Sprintf("account-%d", call/3+1), "platform": "openai", "type": "oauth", "status": "active", "schedulable": true, "priority": 2,
				"credentials": map[string]any{"access_token": "must-not-leak"}, "extra": map[string]any{"session_token": "must-not-leak"}}
		case "/api/v1/admin/groups":
			items = map[string]any{"id": 4, "name": "group", "platform": "openai", "status": "active", "model_allowlist": map[string]any{"enabled": true, "models": []any{"qa-model"}}}
		case "/api/v1/admin/proxies":
			items = map[string]any{"id": 9, "name": "proxy", "protocol": "http", "host": "proxy.invalid", "port": 8080, "status": "active", "username": "proxy-user", "password": "must-not-leak"}
		default:
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"code": 0, "data": map[string]any{
			"items": []any{items}, "total": 1, "page": 1, "page_size": 100,
		}})
	}))
	t.Cleanup(upstream.Close)
	store := fixture.server.Catalog
	direct := fixture.channel
	channel, version, err := store.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: "sub2api", BaseURL: upstream.URL + "/v1", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "sub2api", Secret: "sub2api-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.channel = channel
	if _, err = store.Publish(ctx, fixture.actor, fixture.model, 2, []catalog.BindingInput{{ChannelID: channel, UpstreamModel: "qa-model", Weight: 1, MaxInflight: 1}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "connections.json")
	data := fmt.Sprintf(`[{"name":"reader","service_url":%q,"admin_url":%q,"token":%q}]`, upstream.URL+"/v1", upstream.URL, access)
	if err = os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	fixture.server.Config.Sub2APIAdminConnectionsFile = file
	path := fixture.path("/sub2api")
	check := func(method, url, body, session, csrf string, expected int) []byte {
		t.Helper()
		status, raw := fixture.call(t, method, url, body, session, csrf)
		if status != expected {
			t.Fatalf("%s %s status %d want %d: %s", method, url, status, expected, raw)
		}
		for _, hidden := range []string{access, "must-not-leak", "proxy-user", "private error"} {
			if strings.Contains(string(raw), hidden) {
				t.Fatalf("management details exposed: %s", hidden)
			}
		}
		return raw
	}
	target := func(observation string) string {
		return fmt.Sprintf(`{"expected_version":%q,"expected_observation":%q,"connection":"reader"}`, version, observation)
	}
	read := func() map[string]any {
		raw := check(http.MethodGet, path, "", fixture.session, "", http.StatusOK)
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data
	}
	var finance string
	if err = fixture.pool.QueryRow(ctx, `SELECT id FROM users WHERE platform_role='finance_operator'`).Scan(&finance); err != nil {
		t.Fatal(err)
	}
	other, otherCSRF := authSession(t, fixture.server, fixture.pool, finance, "", true, true)
	check(http.MethodGet, path, "", other, "", http.StatusForbidden)
	check(http.MethodGet, "/api/platform/channels/"+direct+"/sub2api", "", fixture.session, "", http.StatusNotFound)
	check(http.MethodPost, path+"/refresh", target(""), other, otherCSRF, http.StatusForbidden)
	check(http.MethodPost, path+"/refresh", target(""), fixture.session, "", http.StatusForbidden)
	if view := read(); view["current"] != nil || calls.Load() != 0 {
		t.Fatal("history read caused a downstream request")
	}
	check(http.MethodPost, path+"/refresh", target(""), fixture.session, fixture.csrf, http.StatusOK)
	first := read()
	if first["current"] == nil || first["previous"] != nil || first["error_code"] != "" || calls.Load() != 3 {
		t.Fatalf("incorrect initial Sub2API snapshot: %#v calls=%d", first, calls.Load())
	}
	check(http.MethodPost, path+"/refresh", target(first["observation_id"].(string)), fixture.session, fixture.csrf, http.StatusOK)
	second := read()
	if second["current"] == nil || second["previous"] == nil {
		t.Fatalf("missing snapshot diff: %#v", second)
	}
	check(http.MethodPost, path+"/refresh", target(second["observation_id"].(string)), fixture.session, fixture.csrf, http.StatusOK)
	failed := read()
	if failed["error_code"] != "access_denied" || failed["current"] == nil || failed["previous"] == nil || calls.Load() != 7 {
		t.Fatalf("failed refresh lost Sub2API history: %#v calls=%d", failed, calls.Load())
	}
	var stored bool
	if err = fixture.pool.QueryRow(ctx, `SELECT count(*)=3 AND bool_and(coalesce(resources::text,'') NOT LIKE '%must-not-leak%') FROM sub2api_admin_observations WHERE channel_id=$1`, channel).Scan(&stored); err != nil || !stored {
		t.Fatal("unexpected Sub2API observation storage", err)
	}
	// The generic connector view is read-only and must reuse the saved snapshot.
	before := calls.Load()
	raw := check(http.MethodGet, fixture.path("/admin-connector"), "", fixture.session, "", http.StatusOK)
	if calls.Load() != before || !strings.Contains(string(raw), `"kind":"sub2api"`) || !strings.Contains(string(raw), `"write":false`) {
		t.Fatal("connector view dispatched or exposed write capability")
	}
}
