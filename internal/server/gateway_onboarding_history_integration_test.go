package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type gatewayHistoryPage[T any] struct {
	Data       []T    `json:"data"`
	RequestID  string `json:"request_id"`
	NextCursor string `json:"next_cursor"`
}

func readGatewayHistoryPage[T any](t *testing.T, fixture *discoveryFixture, path string) gatewayHistoryPage[T] {
	t.Helper()
	status, raw := fixture.call(t, http.MethodGet, fixture.path(path), "", fixture.session, "")
	var page gatewayHistoryPage[T]
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if status != http.StatusOK || decoder.Decode(&page) != nil || page.Data == nil || page.RequestID == "" {
		t.Fatalf("history page %s: %d %s", path, status, raw)
	}
	var wire gatewayHistoryPage[struct {
		CreatedAt   string  `json:"created_at"`
		CompletedAt *string `json:"completed_at"`
	}]
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	assertUTC := func(value string) {
		t.Helper()
		instant, err := time.Parse(time.RFC3339Nano, value)
		if err != nil || !strings.HasSuffix(value, "Z") || instant.Nanosecond()%int(time.Microsecond) != 0 {
			t.Fatalf("history timestamp requires UTC Z and microsecond precision: %q", value)
		}
	}
	for _, row := range wire.Data {
		assertUTC(row.CreatedAt)
		if row.CompletedAt != nil {
			assertUTC(*row.CompletedAt)
		}
	}
	return page
}

func addGatewayHistoryChannel(t *testing.T, fixture *discoveryFixture, name string) (string, string) {
	t.Helper()
	ctx := context.Background()
	var baseURL string
	if err := fixture.pool.QueryRow(ctx, `SELECT v.base_url FROM channels c JOIN channel_versions v ON v.id=c.current_version WHERE c.id=$1`, fixture.channel).Scan(&baseURL); err != nil {
		t.Fatal(err)
	}
	channel, version, err := fixture.server.Catalog.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: name, BaseURL: baseURL, Secret: "directory-secret", AllowedCIDRs: []string{"127.0.0.0/8"}, ChannelKind: "openai_compatible_gateway",
	})
	if err != nil {
		t.Fatal(err)
	}
	return channel, version
}

func TestGatewayOnboardingHistoryExactRead(t *testing.T) {
	ctx := context.Background()
	fixture := newDiscoveryFixture(t, "openai", func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"data":[{"id":"passed-model"},{"id":"failed-model"},{"id":"pending-model"}]}`)
	})
	historyDBConfig := fixture.pool.Config()
	historyDBConfig.ConnConfig.RuntimeParams["timezone"] = "Asia/Shanghai"
	historyPool, err := pgxpool.NewWithConfig(ctx, historyDBConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(historyPool.Close)
	fixture.server.Catalog.Pool = historyPool
	directChannel, directVersion := fixture.channel, fixture.version
	otherChannel, otherVersion := addGatewayHistoryChannel(t, fixture, "other relay")
	fixture.channel, fixture.version = addGatewayHistoryChannel(t, fixture, "relay with history")
	status, raw := fixture.discover(t)
	if status != http.StatusOK {
		t.Fatalf("history discovery: %d %s", status, raw)
	}
	discovery := discoveryView(t, raw)
	begin := func(model string) string {
		t.Helper()
		id, _, err := fixture.server.Catalog.BeginGatewayOnboardingProbe(ctx, fixture.actor, fixture.channel, catalog.GatewayOnboardingProbeInput{
			ExpectedVersion: fixture.version, DiscoveryID: discovery.ID, UpstreamModel: model, OutputLimitField: "max_tokens",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	finish := func(id string, result catalog.GatewayOnboardingProbeResult) {
		t.Helper()
		if err := fixture.server.Catalog.FinishGatewayOnboardingProbe(ctx, fixture.actor, id, result); err != nil {
			t.Fatal(err)
		}
	}
	passedID, failedID, pendingID := begin("passed-model"), begin("failed-model"), begin("pending-model")
	passed := catalog.GatewayOnboardingProbeResult{ProtocolSuccess: true, UsageStatus: provider.UsageConfirmed, Consumption: "confirmed", LatencyMS: 0}
	finish(passedID, passed)
	finish(failedID, catalog.GatewayOnboardingProbeResult{UsageStatus: provider.UsageMissing, Consumption: "unknown", ErrorCode: "upstream_incomplete", LatencyMS: 31})
	_, currentVersion, err := fixture.server.Catalog.SaveChannelWithVersion(ctx, fixture.actor, fixture.channel, catalog.ChannelInput{Status: "quarantined"})
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.server.Catalog.RevokeCredential(ctx, fixture.actor, fixture.channel, discovery.CredentialID); err != nil {
		t.Fatal(err)
	}
	if fixture.server.Config.GatewayOnboardingProbeEnabled {
		t.Fatal("history test requires disabled probing")
	}
	observations := func() [4]int {
		t.Helper()
		var counts [4]int
		if err := fixture.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM gateway_onboarding_probes),
            (SELECT count(*) FROM gateway_onboarding_probe_results),
            (SELECT count(*) FROM channel_model_discoveries),(SELECT count(*) FROM audit_events)`).Scan(&counts[0], &counts[1], &counts[2], &counts[3]); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	before := observations()
	versions := readGatewayHistoryPage[catalog.GatewayOnboardingVersion](t, fixture, "/onboarding-probe-versions")
	if len(versions.Data) != 2 || versions.NextCursor != "" || versions.Data[0].ID != currentVersion || !versions.Data[0].IsCurrent || versions.Data[1].ID != fixture.version || versions.Data[1].IsCurrent {
		t.Fatalf("bad versions: %+v", versions)
	}
	for _, version := range versions.Data {
		if version.ChannelID != fixture.channel || version.CreatedAt.IsZero() {
			t.Fatalf("bad version scope: %+v", version)
		}
	}
	probesPath := "/onboarding-probes?version_id="
	empty := readGatewayHistoryPage[catalog.GatewayOnboardingHistoryEntry](t, fixture, probesPath+currentVersion)
	if len(empty.Data) != 0 || empty.NextCursor != "" {
		t.Fatalf("new version is not empty: %+v", empty)
	}
	assertHistory := func(pending bool) {
		t.Helper()
		page := readGatewayHistoryPage[catalog.GatewayOnboardingHistoryEntry](t, fixture, probesPath+fixture.version)
		if len(page.Data) != 3 || page.NextCursor != "" {
			t.Fatalf("bad trial history: %+v", page)
		}
		for _, entry := range page.Data {
			if entry.ChannelID != fixture.channel || entry.ChannelVersionID != fixture.version || entry.CostStatus != "unknown" || entry.CreatedAt.IsZero() {
				t.Fatalf("bad trial scope: %+v", entry)
			}
		}
		checkPassed := func(entry catalog.GatewayOnboardingHistoryEntry, id, model string) {
			t.Helper()
			if entry.ID != id || entry.UpstreamModel != model || entry.Status != "passed" || entry.CompletedAt == nil || entry.CompletedAt.Before(entry.CreatedAt) || entry.ProtocolSuccess == nil || !*entry.ProtocolSuccess || entry.UsageStatus == nil || *entry.UsageStatus != provider.UsageConfirmed || entry.LatencyMS == nil || *entry.LatencyMS != 0 || entry.ErrorCode != nil {
				t.Fatalf("bad passed trial: %+v", entry)
			}
		}
		checkPassed(page.Data[2], passedID, "passed-model")
		failed := page.Data[1]
		if failed.ID != failedID || failed.UpstreamModel != "failed-model" || failed.Status != "failed" || failed.CompletedAt == nil || failed.ProtocolSuccess == nil || *failed.ProtocolSuccess || failed.UsageStatus == nil || *failed.UsageStatus != provider.UsageMissing || failed.LatencyMS == nil || *failed.LatencyMS != 31 || failed.ErrorCode == nil || *failed.ErrorCode != "upstream_incomplete" {
			t.Fatalf("bad failed trial: %+v", failed)
		}
		entry := page.Data[0]
		if pending {
			if entry.ID != pendingID || entry.UpstreamModel != "pending-model" || entry.Status != "pending" || entry.CompletedAt != nil || entry.ProtocolSuccess != nil || entry.UsageStatus != nil || entry.LatencyMS != nil || entry.ErrorCode != nil {
				t.Fatalf("bad pending trial: %+v", entry)
			}
		} else {
			checkPassed(entry, pendingID, "pending-model")
		}
	}
	assertHistory(true)
	assertHistory(true)
	if after := observations(); after != before {
		t.Fatalf("history read wrote facts: before=%v after=%v", before, after)
	}
	finish(pendingID, passed)
	before = observations()
	assertHistory(false)
	if after := observations(); after != before || fixture.gets.Load() != 1 {
		t.Fatalf("history incurred side effects: before=%v after=%v upstream calls=%d", before, after, fixture.gets.Load())
	}
	probeAssertWalletUntouched(t, fixture.gatewayFixture)

	var financeUser string
	if err = fixture.pool.QueryRow(ctx, `SELECT id FROM users WHERE platform_role='finance_operator'`).Scan(&financeUser); err != nil {
		t.Fatal(err)
	}
	financeSession, _ := authSession(t, fixture.server, fixture.pool, financeUser, "", true, true)
	for _, test := range []struct {
		path    string
		session string
		status  int
	}{
		{fixture.path("/onboarding-probe-versions"), financeSession, http.StatusForbidden},
		{fixture.path(probesPath + fixture.version), financeSession, http.StatusForbidden},
		{fixture.path("/onboarding-probe-versions?version_id=" + fixture.version), fixture.session, http.StatusBadRequest},
		{fixture.path("/onboarding-probes"), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + uuid.Nil.String()), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + strings.ToUpper(fixture.version)), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + fixture.version + "&version_id=" + fixture.version), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + fixture.version + "&cursor=invalid&cursor=invalid"), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + fixture.version + "&cursor="), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + fixture.version + "&cursor=%%%"), fixture.session, http.StatusBadRequest},
		{fixture.path(probesPath + uuid.NewString()), fixture.session, http.StatusNotFound},
		{fixture.path(probesPath + otherVersion), fixture.session, http.StatusNotFound},
		{"/api/platform/channels/" + otherChannel + probesPath + fixture.version, fixture.session, http.StatusNotFound},
		{"/api/platform/channels/" + directChannel + "/onboarding-probe-versions", fixture.session, http.StatusNotFound},
		{"/api/platform/channels/" + directChannel + probesPath + directVersion, fixture.session, http.StatusNotFound},
		{"/api/platform/channels/" + uuid.NewString() + "/onboarding-probe-versions", fixture.session, http.StatusNotFound},
		{"/api/platform/channels/" + uuid.Nil.String() + "/onboarding-probe-versions", fixture.session, http.StatusBadRequest},
	} {
		status, raw = fixture.call(t, http.MethodGet, test.path, "", test.session, "")
		if status != test.status {
			t.Errorf("GET %s: want %d got %d %s", test.path, test.status, status, raw)
		}
	}
}

func TestGatewayOnboardingHistoryPagination(t *testing.T) {
	ctx := context.Background()
	fixture := newDiscoveryFixture(t, "openai", func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"data":[{"id":"seed-model"}]}`)
	})
	fixture.channel, fixture.version = addGatewayHistoryChannel(t, fixture, "paged relay")
	status, raw := fixture.discover(t)
	if status != http.StatusOK {
		t.Fatalf("history discovery: %d %s", status, raw)
	}
	discovery := discoveryView(t, raw)
	// Same timestamp across both pages exercises the UUID tie breaker.
	authExec(t, fixture.pool, `INSERT INTO gateway_onboarding_probes(id,actor,discovery_id,upstream_model,output_limit_field,created_at)
        SELECT ('10000000-0000-0000-0000-'||lpad(number::text,12,'0')),$1,$2,'model-'||number,'max_tokens',$3
        FROM generate_series(1,52) number`, fixture.actor, discovery.ID, discovery.CreatedAt)
	probesPath := "/onboarding-probes?version_id=" + fixture.version
	first := readGatewayHistoryPage[catalog.GatewayOnboardingHistoryEntry](t, fixture, probesPath)
	if len(first.Data) != 50 || first.NextCursor == "" {
		t.Fatalf("bad first page length %d cursor %q", len(first.Data), first.NextCursor)
	}
	second := readGatewayHistoryPage[catalog.GatewayOnboardingHistoryEntry](t, fixture, probesPath+"&cursor="+url.QueryEscape(first.NextCursor))
	if len(second.Data) != 2 || second.NextCursor != "" {
		t.Fatalf("bad second page: %+v", second)
	}
	for index, entry := range append(first.Data, second.Data...) {
		if entry.UpstreamModel != fmt.Sprintf("model-%d", 52-index) {
			t.Fatalf("unexpected probe at index %d: %+v", index, entry)
		}
	}
	encoded, err := json.Marshal(cursor{CreatedAt: discovery.CreatedAt, ID: second.Data[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	empty := readGatewayHistoryPage[catalog.GatewayOnboardingHistoryEntry](t, fixture, probesPath+"&cursor="+base64.RawURLEncoding.EncodeToString(encoded))
	if len(empty.Data) != 0 || empty.NextCursor != "" {
		t.Fatalf("past the end: %+v", empty)
	}

	versionIDs := []string{fixture.version}
	for range 51 {
		_, version, err := fixture.server.Catalog.SaveChannelWithVersion(ctx, fixture.actor, fixture.channel, catalog.ChannelInput{})
		if err != nil {
			t.Fatal(err)
		}
		versionIDs = append(versionIDs, version)
	}
	slices.Reverse(versionIDs)
	versionsPath := "/onboarding-probe-versions"
	firstVersions := readGatewayHistoryPage[catalog.GatewayOnboardingVersion](t, fixture, versionsPath)
	if len(firstVersions.Data) != 50 || firstVersions.NextCursor == "" {
		t.Fatalf("bad first version page length %d cursor %q", len(firstVersions.Data), firstVersions.NextCursor)
	}
	secondVersions := readGatewayHistoryPage[catalog.GatewayOnboardingVersion](t, fixture, versionsPath+"?cursor="+url.QueryEscape(firstVersions.NextCursor))
	if len(secondVersions.Data) != 2 || secondVersions.NextCursor != "" {
		t.Fatalf("bad second version page: %+v", secondVersions)
	}
	for index, entry := range append(firstVersions.Data, secondVersions.Data...) {
		if entry.ID != versionIDs[index] || entry.IsCurrent != (index == 0) {
			t.Fatalf("unexpected version at index %d: %+v", index, entry)
		}
	}
}
