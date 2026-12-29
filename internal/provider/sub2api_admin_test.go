package provider

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadSub2APIAdminSnapshotProjectsSafeResources(t *testing.T) {
	token := "adm_sc_" + strings.Repeat("0", 24) + "_" + strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("x-api-key") != token {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/admin/accounts":
			if r.URL.Query().Get("page") != "1" || r.URL.Query().Get("page_size") != "100" {
				t.Fatalf("missing bounded pagination: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"items": []any{map[string]any{
					"id": 7, "name": "oauth-account", "platform": "openai", "type": "oauth", "status": "active",
					"schedulable": true, "priority": 2, "rate_multiplier": 1, "proxy_id": 9,
					"credentials_status": map[string]any{"access_token": true, "refresh_token": true},
					"credentials":        map[string]any{"access_token": "must-not-leak"},
					"extra":              map[string]any{"session_token": "must-not-leak"},
				}}, "total": 1, "page": 1, "page_size": 100, "pages": 1,
			}})
		case "/api/v1/admin/groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"items": []any{map[string]any{"id": 4, "name": "openai-oauth", "platform": "openai", "status": "active", "rate_multiplier": 1, "model_allowlist": map[string]any{"enabled": true, "models": []any{"gpt-5"}}}},
				"total": 1, "page": 1, "page_size": 100, "pages": 1,
			}})
		case "/api/v1/admin/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"items": []any{map[string]any{"id": 9, "name": "egress", "protocol": "http", "host": "proxy.internal", "port": 8080, "status": "active", "username": "proxy-user", "password": "must-not-leak"}},
				"total": 1, "page": 1, "page_size": 100, "pages": 1,
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
	rows, err := NewClient(ClientOptions{}).ReadSub2APIAdminSnapshot(t.Context(), Endpoint{
		URL: server.URL, APIKey: token, ChannelKind: "sub2api",
		Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}},
	})
	if err != nil || len(rows.Resources) != 3 {
		t.Fatalf("snapshot failed: %+v %v", rows, err)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "must-not-leak") || strings.Contains(string(raw), "proxy-user") {
		t.Fatalf("sensitive downstream fields leaked: %s", raw)
	}
	if rows.Resources[0].Type != "account" || rows.Resources[0].Fields[0].Name != "platform" {
		t.Fatalf("unexpected normalized account: %+v", rows.Resources[0])
	}
	for _, field := range rows.Resources[0].Fields {
		if field.Name == "oauth_status" && field.Value != "not_readable" {
			t.Fatalf("OAuth status must remain an explicit unreadable state: %+v", rows.Resources[0].Fields)
		}
	}
}

func TestReadSub2APIAdminSnapshotRejectsForbidden(t *testing.T) {
	token := "adm_sc_" + strings.Repeat("0", 24) + "_" + strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer server.Close()
	port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
	_, err := NewClient(ClientOptions{}).ReadSub2APIAdminSnapshot(t.Context(), Endpoint{
		URL: server.URL, APIKey: token, ChannelKind: "sub2api",
		Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}},
	})
	if !errors.Is(err, ErrSub2APIAccess) {
		t.Fatalf("forbidden was not classified: %v", err)
	}
}

func TestReadSub2APIAdminSnapshotRejectsDuplicateAndInconsistentPages(t *testing.T) {
	token := "adm_sc_" + strings.Repeat("0", 24) + "_" + strings.Repeat("a", 64)
	tests := []struct {
		name string
		body func() map[string]any
	}{
		{
			name: "duplicate id",
			body: func() map[string]any {
				return map[string]any{"code": 0, "data": map[string]any{
					"items": []any{map[string]any{"id": 7, "name": "one", "platform": "openai", "type": "oauth", "status": "active"}, map[string]any{"id": 7, "name": "two", "platform": "openai", "type": "oauth", "status": "active"}},
					"total": 2, "page": 1, "page_size": 100,
				}}
			},
		},
		{
			name: "total does not match page",
			body: func() map[string]any {
				return map[string]any{"code": 0, "data": map[string]any{
					"items": []any{map[string]any{"id": 7, "name": "one", "platform": "openai", "type": "oauth", "status": "active"}},
					"total": 2, "page": 1, "page_size": 100,
				}}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/admin/accounts" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(tc.body())
			}))
			defer server.Close()
			port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
			_, err := NewClient(ClientOptions{}).ReadSub2APIAdminSnapshot(t.Context(), Endpoint{
				URL: server.URL, APIKey: token, ChannelKind: "sub2api",
				Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}},
			})
			if !errors.Is(err, ErrSub2APIIncomplete) {
				t.Fatalf("malformed page must fail closed, got %v", err)
			}
		})
	}
}

func TestReadSub2APIAdminSnapshotRejectsUnscopedKeyBeforeNetwork(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer server.Close()
	port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
	_, err := NewClient(ClientOptions{}).ReadSub2APIAdminSnapshot(t.Context(), Endpoint{
		URL: server.URL, APIKey: "admin-full-access", ChannelKind: "sub2api",
		Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}},
	})
	if !errors.Is(err, ErrSub2APIIncomplete) || called {
		t.Fatalf("unscoped key must be rejected before any downstream request: err=%v called=%v", err, called)
	}
}
