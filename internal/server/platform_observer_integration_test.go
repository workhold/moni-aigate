package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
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
	var adminID string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT id FROM users WHERE platform_role='admin' LIMIT 1`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	newAPIChannel, newAPIVersion, err := fixture.server.Catalog.SaveChannelWithVersion(t.Context(), adminID, "", catalog.ChannelInput{
		Name: "observer-new-api", BaseURL: "https://new-api.invalid/v1", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "new_api", Secret: "observer-fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	liteLLMChannel, _, err := fixture.server.Catalog.SaveChannelWithVersion(t.Context(), adminID, "", catalog.ChannelInput{
		Name: "observer-litellm", BaseURL: "https://litellm.invalid/v1", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "litellm", Secret: "{{SECRET_bzmpl0za}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/api/platform/gateway-monitor/requests?window=15m",
		"/api/platform/gateway-monitor/upstream?window=15m",
		"/api/platform/tenants",
		"/api/platform/users",
		"/api/platform/channels",
		"/api/platform/models",
		"/api/platform/cost-versions",
		"/api/platform/procurement-accounts",
		"/api/platform/reports/summary",
		"/api/platform/reports/operations?from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z",
		"/api/platform/costs",
		"/api/platform/probes",
		"/api/platform/audit",
		"/api/platform/alerts",
		"/api/platform/alert-rules",
		"/api/platform/channels/" + channel + "/request-versions",
		"/api/platform/channels/" + channel + "/version-impact",
		"/api/platform/channels/" + newAPIChannel + "/new-api",
		"/api/platform/channels/" + liteLLMChannel + "/litellm",
		"/api/platform/channels/" + newAPIChannel + "/admin-connector",
		"/api/platform/channels/" + liteLLMChannel + "/admin-connector",
		"/api/platform/channels/" + channel + "/model-discoveries",
		"/api/platform/channels/" + newAPIChannel + "/onboarding-probe-versions",
		"/api/platform/channels/" + newAPIChannel + "/onboarding-probes?version_id=" + newAPIVersion,
		"/api/platform/alerts/capabilities",
		"/api/platform/requests/" + requestID + "?tenant_id=" + fixture.tenant + "&source=text",
	} {
		response := call(observerRaw, observerCSRF, http.MethodGet, path, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("observer read %s: HTTP=%d %s", path, response.Code, response.Body.String())
		}
	}
	for _, path := range []string{
		"/api/platform/credits",
		"/api/platform/refunds",
		"/api/platform/cash-refunds",
		"/api/platform/reconciliations",
		"/api/platform/wallet-requests",
		"/api/platform/wallet-sources?tenant_id=" + fixture.tenant,
		"/api/platform/periodic-budget-operations/00000000-0000-0000-0000-000000000001",
		"/api/platform/commerce-capabilities",
		"/api/platform/voucher-batches",
		"/api/platform/payment-policy",
		"/api/platform/payment-capabilities",
		"/api/platform/payment-skus",
		"/api/platform/payment-orders",
		"/api/platform/price-groups",
		"/api/platform/release-evidence",
		"/api/platform/channels/" + channel + "/credential-pool",
	} {
		requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodGet, path, nil), http.StatusForbidden)
	}
	for _, path := range []string{
		"/api/platform/channels", "/api/platform/alert-rules", "/api/platform/users",
		"/api/platform/procurement-accounts", "/api/platform/credits", "/api/platform/tenants",
		"/api/platform/channels/" + channel + "/new-api/refresh",
		"/api/platform/channels/" + liteLLMChannel + "/litellm/refresh",
	} {
		requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodPost, path, map[string]any{}), http.StatusForbidden)
	}
	requireAuthStatus(t, call(observerRaw, observerCSRF, http.MethodPost, "/api/platform/credits", map[string]any{
		"operation_id": uuid.NewString(), "tenant_id": fixture.tenant, "amount": "1", "currency": "COIN", "basis_kind": "paid",
	}), http.StatusForbidden)
	// The admin can grant the role over HTTP, which is how the console does it.
	observerUserID, parseErr := uuid.Parse(observer)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	roleChange := call(admin, adminCSRF, http.MethodPatch, "/api/platform/users/"+observerUserID.String()+"/role", map[string]any{
		"expected_platform_role": "platform_observer", "platform_role": "none",
	})
	requireAuthStatus(t, roleChange, http.StatusOK)
	requireAuthStatus(t, call(financeRaw, financeCSRF, http.MethodGet, "/api/platform/gateway-monitor/requests?window=15m", nil), http.StatusForbidden)
	requireAuthStatus(t, call(admin, adminCSRF, http.MethodGet, "/api/platform/gateway-monitor/requests?window=15m", nil), http.StatusOK)
}
