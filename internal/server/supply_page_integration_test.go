package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func TestSupplyPageListPaginationAndVersionProjection(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	ctx := t.Context()
	admin, _ := authUser(t, f.server, f.pool, "admin")
	session, _ := authSession(t, f.server, f.pool, admin, "", true, true)
	for i := 0; i < supplyPageSize; i++ {
		name := fmt.Sprintf("supply-page-%03d", i)
		if _, err := f.server.Catalog.SaveChannel(ctx, admin, "", catalog.ChannelInput{Name: name, BaseURL: "https://example.invalid/v1", Provider: "openai", Region: "global", Secret: "{{SECRET_32cf3lhc}}"}); err != nil {
			t.Fatal(err)
		}
	}
	type page struct {
		Data []supplyListResponse `json:"data"`
		Next string               `json:"next_cursor"`
	}
	get := func(suffix string) page {
		t.Helper()
		r := authHTTP(t, f.server, http.MethodGet, supplyPath+suffix, session, "", "", nil)
		requireAuthStatus(t, r, 200)
		var p page
		if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := get("")
	if len(first.Data) != supplyPageSize || first.Next != first.Data[supplyPageSize-1].ID {
		t.Fatal("invalid first page")
	}
	// Renaming the cursor between requests must not move the page boundary.
	if _, err := f.server.Catalog.SaveChannel(ctx, admin, first.Next, catalog.ChannelInput{Name: "zzz-after-last-page"}); err != nil {
		t.Fatal(err)
	}
	second := get("?cursor=" + first.Next)
	if len(second.Data) != 1 || second.Next != "" {
		t.Fatal("rename moved the cursor or invalid terminal page")
	}
	var lastID string
	for _, row := range append(first.Data, second.Data...) {
		if row.ID <= lastID {
			t.Fatal("unstable ID order or duplicate channel")
		}
		lastID = row.ID
	}
	ch := second.Data[0]
	_, updated, err := f.server.Catalog.SaveChannelWithVersion(ctx, admin, ch.ID, catalog.ChannelInput{Name: "A\tB", Region: "us\nwest", Secret: "{{SECRET_5w85r7zw}}"})
	if err != nil {
		t.Fatal(err)
	}
	d := readSupplyDetail(t, f, session, ch.ID)
	if d.Name != "A B" || get("?cursor=" + first.Next).Data[0].Name != d.Name {
		t.Fatal("legacy channel control character reached the display")
	}
	if len(d.Versions) != 2 || d.Versions[0].Region != "us west" || !d.Versions[0].Current || d.Versions[0].ID != updated || d.Versions[1].Current || d.Versions[1].ID != ch.CurrentVersion ||
		d.CredentialPool.Total != 1 || d.CredentialPool.Active != 1 {
		t.Fatal("version order or credentials included obsolete members")
	}
}
