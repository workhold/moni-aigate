package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

func assertSupplySnapshot(t *testing.T, fixture *discoveryFixture, channel string, resources, changes int) {
	t.Helper()
	status, body := fixture.call(t, "GET", "/api/platform/supply-execution/channels/"+channel, "", fixture.session, "")
	var env struct {
		Data struct {
			Connector struct {
				Read       bool    `json:"read_snapshot"`
				Write      bool    `json:"write"`
				Resources  *int    `json:"resource_count"`
				Changes    *int    `json:"diff_count"`
				ObservedAt *string `json:"observed_at"`
			} `json:"connector"`
		} `json:"data"`
	}
	if status != 200 || json.Unmarshal(body, &env) != nil || strings.Contains(string(body), "http://") || strings.Contains(string(body), "private-key") {
		t.Fatalf("unsafe or missing supply snapshot HTTP %d", status)
	}
	c := env.Data.Connector
	if !c.Read || c.Write || c.ObservedAt == nil || c.Resources == nil || *c.Resources != resources || (changes < 0) != (c.Changes == nil) || c.Changes != nil && *c.Changes != changes {
		t.Fatalf("snapshot summary does not reflect stored resources/baseline %+v", c)
	}
}

func TestSupplyDiscoveryAndTrialStayOnCurrentVersion(t *testing.T) {
	var calls atomic.Int32
	f := newDiscoveryFixture(t, "openai", func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"data":[{"id":"chat"}]}`)
	})
	f.channel, f.version = addGatewayHistoryChannel(t, f, "supply relay")
	status, raw := f.discover(t)
	if status != 200 {
		t.Fatalf("discovery HTTP %d", status)
	}
	discovery := discoveryView(t, raw)
	ctx := t.Context()
	id, _, err := f.server.Catalog.BeginGatewayOnboardingProbe(ctx, f.actor, f.channel, catalog.GatewayOnboardingProbeInput{ExpectedVersion: f.version, DiscoveryID: discovery.ID, UpstreamModel: "chat", OutputLimitField: "max_tokens"})
	if err != nil {
		t.Fatal(err)
	}
	read := func() supplyDetail {
		t.Helper()
		status, raw := f.call(t, "GET", supplyPath+"/"+f.channel, "", f.session, "")
		var env struct {
			Data supplyDetail `json:"data"`
		}
		if status != 200 || json.Unmarshal(raw, &env) != nil || calls.Load() != 1 || strings.Contains(string(raw), "directory-secret") {
			t.Fatalf("unexpected read: status=%d calls=%d", status, calls.Load())
		}
		return env.Data
	}
	d := read()
	if d.Discovery == nil || d.Discovery.Status != "completed" || d.Discovery.ModelCount != 1 || d.Discovery.UsageStatus != "unknown" || d.Trial == nil || d.Trial.Status != "pending" {
		t.Fatalf("discovery/trial mismatch: %+v %+v", d.Discovery, d.Trial)
	}
	if err := f.server.Catalog.FinishGatewayOnboardingProbe(ctx, f.actor, id, catalog.GatewayOnboardingProbeResult{ProtocolSuccess: true, UsageStatus: provider.UsageConfirmed, Consumption: "confirmed"}); err != nil {
		t.Fatal(err)
	}
	if d = read(); d.Trial == nil || d.Trial.Status != "completed" || d.Trial.UsageStatus != string(provider.UsageConfirmed) || d.Execution24h.Attempts != 0 {
		t.Fatalf("trial != traffic: %+v", d.Trial)
	}
	if _, _, err := f.server.Catalog.SaveChannelWithVersion(ctx, f.actor, f.channel, catalog.ChannelInput{Status: "quarantined"}); err != nil {
		t.Fatal(err)
	}
	if d = read(); d.Trial != nil || d.Discovery != nil || d.Status != "quarantined" {
		t.Fatal("new channel version inherited old trial")
	}
}
