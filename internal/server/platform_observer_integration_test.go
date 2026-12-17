package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestPlatformObserverRoleMatrix(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	fixture.server.Config.OperationsAlertsEnabled = true
	if err := fixture.server.InitializeAlerts(); err != nil {
		t.Fatal(err)
	}
	observer := uuid.NewString()
	authExec(t, fixture.pool, `INSERT INTO users(id,email,password_hash,platform_role) VALUES($1,$2,'fixture','platform_observer')`, observer, observer+"@observer.invalid")
	observerRaw, observerCSRF := authSession(t, fixture.server, fixture.pool, observer, "", true, false)
	admin, adminCSRF := probeAdmin(t, fixture)
	finance, _ := authUser(t, fixture.server, fixture.pool, "finance_operator")
	financeRaw, financeCSRF := authSession(t, fixture.server, fixture.pool, finance, "", true, false)

	call := func(raw, csrf, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		fixture.server.alertAdmission = alertAdmission{}
		return authHTTP(t, fixture.server, method, path, raw, csrf, fixture.server.Config.Origin, body)
	}
	response := fixture.request(t, t.Context(), false, false)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("seed request HTTP %d", response.StatusCode)
	}
	requestID := response.Header.Get("X-Request-ID")
	var channel string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT id FROM channels LIMIT 1`).Scan(&channel); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/api/platform/gateway-monitor/requests?window=15m",
		"/api/platform/gateway-monitor/upstream?window=15m",
		"/api/platform/channels",
		"/api/platform/channels/" + channel + "/request-versions",
		"/api/platform/alerts/capabilities",
		"/api/platform/alert-rules",
		"/api/platform/requests/" + requestID + "?tenant_id=" + fixture.tenant + "&source=text",
	} {
		requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodGet, path, nil), http.StatusOK)
	}
	for _, path := range []string{
		"/api/platform/channels", "/api/platform/alert-rules", "/api/platform/users",
		"/api/platform/procurement-accounts", "/api/platform/credits",
	} {
		requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodPost, path, map[string]any{}), http.StatusForbidden)
	}
	requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodGet, "/api/platform/procurement-accounts", nil), http.StatusOK)
	requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodPost, "/api/platform/credits", map[string]any{
		"operation_id": uuid.NewString(), "tenant_id": fixture.tenant, "amount": "1", "currency": "COIN", "basis_kind": "paid",
	}), http.StatusForbidden)
	requireAuthStatus(t, call(financeRaw, financeCSRF, http.MethodGet, "/api/platform/gateway-monitor/requests?window=15m", nil), http.StatusForbidden)
	requireAuthStatus(t, call(admin, adminCSRF, http.MethodGet, "/api/platform/gateway-monitor/requests?window=15m", nil), http.StatusOK)
}
