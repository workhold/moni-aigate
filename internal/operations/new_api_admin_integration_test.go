package operations

import (
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

func TestNewAPIObservationPermissions(t *testing.T) {
	fixture := operationDB(t)
	store := catalog.New(fixture.app, fixture.secrets)
	channel, _, err := store.SaveChannelWithVersion(fixture.ctx, fixture.operator, "", catalog.ChannelInput{
		Name: "readonly", ChannelKind: "new_api", BaseURL: "https://example.invalid/v1", Secret: "service-fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.NewAPITarget(fixture.ctx, channel)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RecordNewAPIObservation(fixture.ctx, target, fixture.operator, "reader", "https://example.invalid", "", []provider.NewAPIChannel{}); err != nil {
		t.Fatal(err)
	}
	view, err := store.NewAPIView(fixture.ctx, channel)
	if err != nil || view.Current == nil || view.Current.Channels == nil {
		t.Fatalf("empty directory readback failed: %v", err)
	}
	for _, query := range []string{`UPDATE new_api_observations SET channels='[]'`, `DELETE FROM new_api_observations`} {
		_, err = fixture.app.Exec(fixture.ctx, query)
		requireDiscoverySQLState(t, err, "42501")
		_, err = fixture.owner.Exec(fixture.ctx, query)
		requireDiscoverySQLState(t, err, "P0001")
	}
	_, err = fixture.projection.Exec(fixture.ctx, `SELECT * FROM new_api_observations`)
	requireDiscoverySQLState(t, err, "42501")
}
