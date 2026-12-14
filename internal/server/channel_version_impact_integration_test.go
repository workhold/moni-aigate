package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func readChannelImpact(t *testing.T, fixture *discoveryFixture, query string) (catalog.ChannelVersionImpact, string) {
	t.Helper()
	status, raw := fixture.call(t, http.MethodGet, fixture.path("/version-impact"+query), "", fixture.session, "")
	var page struct {
		Data       catalog.ChannelVersionImpact `json:"data"`
		RequestID  string                       `json:"request_id"`
		NextCursor string                       `json:"next_cursor"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&page); err != nil || status != 200 || page.RequestID == "" || page.Data.Current.ChannelID != fixture.channel || !page.Data.Current.IsCurrent || page.Data.Changes == nil || page.Data.Bindings == nil {
		t.Fatalf("invalid impact response, HTTP %d, error %v", status, err)
	}
	for _, forbidden := range []string{"directory-secret", "rotation-secret", "private-path", "credential_id", "secret_ciphertext", "private label"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("version comparison exposed protected metadata")
		}
	}
	return page.Data, page.NextCursor
}

func TestChannelVersionImpactActiveBindings(t *testing.T) {
	ctx := t.Context()
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	store := fixture.server.Catalog
	initial, _ := readChannelImpact(t, fixture, "")
	if initial.Current.ID != fixture.version || initial.Previous != nil || len(initial.Changes) != 0 || initial.PublishedBindings != 1 || initial.OlderVersionBindings != 0 {
		t.Fatalf("single version impact: %+v", initial)
	}
	_, second, err := store.SaveChannelWithVersion(ctx, fixture.actor, fixture.channel, catalog.ChannelInput{Region: "global"})
	if err != nil {
		t.Fatal(err)
	}
	same, _ := readChannelImpact(t, fixture, "")
	if same.Previous == nil || same.Previous.ID != fixture.version || len(same.Changes) != 0 || same.OlderVersionBindings != 1 {
		t.Fatalf("same configuration must retain the original binding: %+v", same)
	}
	bindings := make([]catalog.BindingInput, catalog.ChannelHistoryPageSize+1)
	for index := range bindings {
		bindings[index] = catalog.BindingInput{ChannelID: fixture.channel, UpstreamModel: fmt.Sprintf("mapped-%02d", index), Weight: 1, MaxInflight: 2}
	}
	model, err := store.CreateModel(ctx, fixture.actor, catalog.ModelInput{PublicName: "paused-model", InputUpperBound: 100, ContextLimit: 120, OutputLimit: 20, DefaultOutputLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(ctx, fixture.actor, model, 0, bindings); err != nil {
		t.Fatal(err)
	}
	if err = store.SetModelEnabled(ctx, fixture.actor, model, false); err != nil {
		t.Fatal(err)
	}
	_, current, err := store.SaveChannelWithVersion(ctx, fixture.actor, fixture.channel, catalog.ChannelInput{BaseURL: "https://example.org/private-path/v1", Region: "cn", Secret: "rotation-secret"})
	if err != nil {
		t.Fatal(err)
	}
	first, next := readChannelImpact(t, fixture, "")
	if first.Previous == nil || first.Previous.ID != second || first.Current.ID != current || first.OlderVersionBindings != 52 || len(first.Bindings) != 50 || next == "" {
		t.Fatalf("missing first page or wrong default version: %+v", first)
	}
	fields := []string{}
	for _, change := range first.Changes {
		fields = append(fields, change.Field)
	}
	if !slices.Equal(fields, []string{"address", "path", "region", "credentials"}) {
		t.Fatalf("unexpected changes %v", fields)
	}
	last, end := readChannelImpact(t, fixture, "?current_version_id="+current+"&version_id="+second+"&cursor="+next)
	if len(last.Bindings) != 2 || end != "" {
		t.Fatalf("wrong tail page: %+v", last)
	}
	byVersion := map[string]int{}
	priorID := ""
	for _, binding := range append(first.Bindings, last.Bindings...) {
		if binding.ID <= priorID {
			t.Fatal("duplicate or out-of-order binding")
		}
		priorID = binding.ID
		byVersion[binding.ChannelVersionID]++
		if binding.ChannelVersionID == second && (binding.ModelEnabled || binding.ModelName != "paused-model" || binding.RouteRevision != "1") {
			t.Fatalf("incorrect paused model: %+v", binding)
		}
	}
	if byVersion[second] != 51 || byVersion[fixture.version] != 1 {
		t.Fatalf("incorrect binding versions: %v", byVersion)
	}
	if _, err = store.Publish(ctx, fixture.actor, fixture.model, 2, []catalog.BindingInput{{ChannelID: fixture.channel, UpstreamModel: "provider-model", Weight: 1, MaxInflight: 4}}); err != nil {
		t.Fatal(err)
	}
	refreshed, _ := readChannelImpact(t, fixture, "?version_id="+fixture.version)
	if refreshed.Previous == nil || refreshed.Previous.ID != fixture.version || refreshed.PublishedBindings != 52 || refreshed.OlderVersionBindings != 51 || fixture.gets.Load() != 0 || fixture.posts.Load() != 0 {
		t.Fatalf("republish or version selection failed: %+v", refreshed)
	}
}

func TestChannelVersionImpactNewAPIRotationAndScope(t *testing.T) {
	ctx := t.Context()
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	other := fixture.version
	store := fixture.server.Catalog
	var err error
	fixture.channel, fixture.version, err = store.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: "new-api", BaseURL: "https://example.org/v1", Secret: "directory-secret", ChannelKind: "new_api",
	})
	if err != nil {
		t.Fatal(err)
	}
	rotation, err := store.UpdateCredentialPool(ctx, fixture.actor, fixture.channel, catalog.CredentialPoolInput{
		ExpectedVersion: fixture.version, Members: []catalog.CredentialPoolMemberInput{{Secret: "rotation-secret", Label: "private label", Weight: 1, MaxInflight: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	impact, _ := readChannelImpact(t, fixture, "")
	if impact.Current.ID != rotation.CurrentVersion || impact.Previous == nil || impact.Previous.ID != fixture.version || len(impact.Changes) != 1 || impact.Changes[0].Field != "credentials" {
		t.Fatalf("rotation not identified: %+v", impact)
	}
	versions := readGatewayHistoryPage[catalog.ChannelHistoryVersion](t, fixture, "/onboarding-probe-versions")
	if len(versions.Data) != 2 || versions.Data[0].ID != rotation.CurrentVersion || versions.Data[1].ID != fixture.version {
		t.Fatalf("external trial versions after rotation: %+v", versions)
	}
	var finance string
	if err = fixture.pool.QueryRow(ctx, `SELECT id FROM users WHERE platform_role='finance_operator'`).Scan(&finance); err != nil {
		t.Fatal(err)
	}
	financeSession, _ := authSession(t, fixture.server, fixture.pool, finance, "", true, true)
	for _, check := range []struct {
		query, session string
		status         int
	}{
		{"", "", 401}, {"", financeSession, 403}, {"?version_id=" + other, fixture.session, 404},
		{"?version_id=" + rotation.CurrentVersion, fixture.session, 400}, {"?current_version_id=" + fixture.version, fixture.session, 409},
		{"?version_id=" + uuid.Nil.String(), fixture.session, 400}, {"?cursor=" + other, fixture.session, 400},
		{"?version_id=" + other + "&version_id=" + other, fixture.session, 400}, {"?extra=true", fixture.session, 400},
	} {
		status, _ := fixture.call(t, http.MethodGet, fixture.path("/version-impact"+check.query), "", check.session, "")
		if status != check.status {
			t.Errorf("query %s: HTTP %d, want %d", check.query, status, check.status)
		}
	}
}
