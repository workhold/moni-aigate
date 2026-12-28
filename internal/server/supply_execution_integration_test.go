package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSupplyExecutionProjectionRolesAndRedaction(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	var channel string
	if err := f.pool.QueryRow(t.Context(), "SELECT id FROM channels").Scan(&channel); err != nil {
		t.Fatal(err)
	}
	session := func(role string) string {
		id, _ := authUser(t, f.server, f.pool, role)
		raw, _ := authSession(t, f.server, f.pool, id, "", true, false)
		return raw
	}
	admin, _ := probeAdmin(t, f)
	observer := session("platform_observer")
	finance, customer := session("finance_operator"), session("none")
	procurementMeterApplication(t, f)
	get := func(raw, suffix string, expected int) []byte {
		t.Helper()
		r := authHTTP(t, f.server, http.MethodGet, supplyPath+suffix, raw, "", "", nil)
		requireAuthStatus(t, r, expected)
		return r.Body.Bytes()
	}
	for _, suffix := range []string{"", "/" + channel} {
		get("", suffix, 401)
		get(finance, suffix, 403)
		get(customer, suffix, 403)
		get(admin, suffix, 200)
	}
	for _, bad := range []string{"?key=value", "?cursor=", "?cursor=bad", "?cursor=" + channel + "&cursor=" + channel, "?cursor=" + uuid.NewString(), "/bad", "/" + channel + "?expand=secret"} {
		get(observer, bad, 400)
	}
	get(observer, "/"+uuid.NewString(), 404)
	list := get(observer, "", 200)
	var page struct {
		Data []supplyListResponse `json:"data"`
	}
	if err := json.Unmarshal(list, &page); err != nil || len(page.Data) != 1 || page.Data[0].ID != channel || page.Data[0].LastExecutionAt != nil ||
		strings.Contains(string(list), "local-fixture-secret") || strings.Contains(string(list), "127.0.0.1") {
		t.Fatalf("list scope or redaction: %v", err)
	}
	d := readSupplyDetail(t, f, observer, channel)
	if d.Discovery != nil || d.Trial != nil || d.RecentAttempts == nil || len(d.RecentAttempts) != 0 || d.Execution24h != (supplyExecutionCounts{}) || d.CredentialPool.Active != 1 {
		t.Fatal("empty history must stay empty")
	}
	c := d.Connector
	if c.ReadSnapshot || c.BuildChangePlan || c.Write || c.ResourceCount != nil || c.DiffCount != nil || f.posts.Load() != 0 {
		t.Fatal("direct channel reported a snapshot or sent requests")
	}
}
