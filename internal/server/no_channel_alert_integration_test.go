package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/alerts"
)

func TestNoChannelAlertRuleHTTPAndWriter(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	fixture.server.Config.OperationsAlertsEnabled = true
	if err := fixture.server.InitializeAlerts(); err != nil {
		t.Fatal(err)
	}
	fixture.server.StartNoChannelWriter()
	t.Cleanup(fixture.server.CloseNoChannelWriter)
	admin, csrf := probeAdmin(t, fixture)
	apply := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		fixture.server.alertAdmission = alertAdmission{}
		response := authHTTP(t, fixture.server, method, path, admin, csrf, fixture.server.Config.Origin, body)
		requireAuthStatus(t, response, want)
		return response
	}
	parameters := map[string]any{"window_seconds": "60", "trigger_count": "1", "recovery_count": "0"}
	created := apply("POST", "/api/platform/alert-rules", map[string]any{
		"operation_id": uuid.NewString(), "kind": "no_channel_burst", "scope_type": "platform",
		"scope_id": alerts.NoChannelPlatformID, "label": "无可用渠道", "state": "enabled", "parameters": parameters,
	}, 200)
	var receipt alerts.CommandReceipt
	if err := json.Unmarshal(authData(t, created), &receipt); err != nil || receipt.Status != "applied" {
		t.Fatalf("create receipt %+v %v", receipt, err)
	}
	for _, bad := range []map[string]any{
		{"window_seconds": "120", "trigger_count": "1", "recovery_count": "0"},
		{"window_seconds": "60", "trigger_count": "0", "recovery_count": "0"},
		{"window_seconds": "60", "trigger_count": "1", "recovery_count": "1"},
	} {
		apply("POST", "/api/platform/alert-rules", map[string]any{
			"operation_id": uuid.NewString(), "kind": "no_channel_burst", "scope_type": "platform",
			"scope_id": alerts.NoChannelPlatformID, "label": "坏参数", "state": "disabled", "parameters": bad,
		}, 400)
	}
	wrongScope := apply("POST", "/api/platform/alert-rules", map[string]any{
		"operation_id": uuid.NewString(), "kind": "no_channel_burst", "scope_type": "platform",
		"scope_id": uuid.NewString(), "label": "错误作用域", "state": "disabled", "parameters": parameters,
	}, 200)
	var rejected alerts.CommandReceipt
	if err := json.Unmarshal(authData(t, wrongScope), &rejected); err != nil || rejected.Status != "rejected" || rejected.Reason != "alert_source_missing" {
		t.Fatalf("non-reserved scope must be rejected: %+v %v", rejected, err)
	}

	authExec(t, fixture.pool, `UPDATE channels SET enabled=false`)
	denied := fixture.request(t, t.Context(), false, false)
	_ = denied.Body.Close()
	authExec(t, fixture.pool, `UPDATE channels SET enabled=true`)
	if denied.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected no-channel 503, got %d", denied.StatusCode)
	}
	fixture.server.CloseNoChannelWriter()
	var count int
	if err := fixture.pool.QueryRow(t.Context(), `SELECT coalesce(sum(count),0)::int FROM gateway_no_channel_minutes`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("no-channel count must persist exactly once, got %d", count)
	}
	if fixture.posts.Load() != 0 {
		t.Fatalf("no-channel request must not dispatch upstream: %d", fixture.posts.Load())
	}
}
