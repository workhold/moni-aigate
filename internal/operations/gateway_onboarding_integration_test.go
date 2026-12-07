package operations

import (
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

func TestProvisionedGatewayOnboardingEvidenceIsAppendOnly(t *testing.T) {
	fixture := operationDB(t)
	store := catalog.New(fixture.app, fixture.secrets)
	channel, version, err := store.SaveChannelWithVersion(fixture.ctx, fixture.operator, "", catalog.ChannelInput{
		Name: "onboarding ACL fixture", BaseURL: "https://example.invalid/v1", Secret: "fixture-key", ChannelKind: "openai_compatible_gateway",
	})
	if err != nil {
		t.Fatal(err)
	}
	discovery, err := store.BeginModelDiscovery(fixture.ctx, fixture.operator, channel, version, provider.DiscoveryFormatOpenAI)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.FinishModelDiscovery(fixture.ctx, discovery.ID, provider.DiscoveryResult{Models: []string{"upstream"}, Pages: 1}, ""); err != nil {
		t.Fatal(err)
	}
	input := catalog.GatewayOnboardingProbeInput{
		ExpectedVersion: version, DiscoveryID: discovery.ID, UpstreamModel: "upstream", OutputLimitField: "max_tokens",
	}
	id, _, err := store.BeginGatewayOnboardingProbe(fixture.ctx, fixture.operator, channel, input)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RecheckGatewayOnboardingProbe(fixture.ctx, id); err != nil {
		t.Fatal(err)
	}
	if err = store.FinishGatewayOnboardingProbe(fixture.ctx, fixture.operator, id, catalog.GatewayOnboardingProbeResult{
		ProtocolSuccess: true, UsageStatus: provider.UsageConfirmed, Consumption: "confirmed",
	}); err != nil {
		t.Fatal(err)
	}
	read, err := store.ReadGatewayOnboardingProbe(fixture.ctx, channel, input)
	if err != nil || !read.OK || read.ID != id {
		t.Fatalf("unexpected provisioned readback: %+v %v", read, err)
	}
	for _, query := range []string{
		`UPDATE gateway_onboarding_probes SET output_limit_field='max_tokens' WHERE id=$1`,
		`DELETE FROM gateway_onboarding_probes WHERE id=$1`,
		`UPDATE gateway_onboarding_probe_results SET latency_ms=0 WHERE probe_id=$1`,
		`DELETE FROM gateway_onboarding_probe_results WHERE probe_id=$1`,
	} {
		_, err = fixture.app.Exec(fixture.ctx, query, id)
		requireDiscoverySQLState(t, err, "42501")
		_, err = fixture.owner.Exec(fixture.ctx, query, id)
		requireDiscoverySQLState(t, err, "P0001")
	}
	for _, query := range []string{
		`SELECT id FROM gateway_onboarding_probes`, `SELECT probe_id FROM gateway_onboarding_probe_results`,
	} {
		_, err = fixture.projection.Exec(fixture.ctx, query)
		requireDiscoverySQLState(t, err, "42501")
	}
}
