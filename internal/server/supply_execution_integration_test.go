package server

import (
	"encoding/json"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSupplyExecutionProjectionRolesAndRedaction(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	admin, _ := probeAdmin(t, f)
	observerID := uuid.NewString()
	authExec(t, f.pool, `INSERT INTO users(id,email,password_hash,platform_role) VALUES($1,$2,'fixture','platform_observer')`, observerID, observerID+"@observer.invalid")
	observer, csrf := authSession(t, f.server, f.pool, observerID, "", true, false)
	financeID, _ := authUser(t, f.server, f.pool, "finance_operator")
	finance, financeCSRF := authSession(t, f.server, f.pool, financeID, "", true, false)
	call := func(raw, token, path string) *httptest.ResponseRecorder {
		return authHTTP(t, f.server, http.MethodGet, path, raw, token, f.server.Config.Origin, nil)
	}
	_ = admin
	list := call(observer, csrf, "/api/platform/supply-execution/channels")
	if list.Code != 200 {
		t.Fatalf("observer list: %d", list.Code)
	}
	var envelope struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(list.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Data) == 0 {
		t.Skip("fixture has no channels")
	}
	id := envelope.Data[0].ID
	detail := call(observer, csrf, "/api/platform/supply-execution/channels/"+id)
	if detail.Code != 200 {
		t.Fatalf("observer detail: %d", detail.Code)
	}
	body := detail.Body.String()
	for _, secret := range []string{"secret_ciphertext", "allowed_cidrs", "base_url", "downstream_request_id"} {
		if strings.Contains(body, secret) {
			t.Fatalf("secret field leaked: %s", secret)
		}
	}
	denied := call(finance, financeCSRF, "/api/platform/supply-execution/channels")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("finance status=%d", denied.Code)
	}
}
