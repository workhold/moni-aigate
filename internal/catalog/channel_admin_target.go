package catalog

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ChannelAdminTarget is the adapter-neutral channel identity used by the
// read-only management plane. It never carries a downstream credential.
type ChannelAdminTarget struct {
	ChannelID  string
	VersionID  string
	Kind       string
	Enabled    bool
	ServiceURL string
	CIDRs      []string
}

var ErrChannelAdminTarget = errors.New("channel admin target unavailable")

func (store *Store) ChannelAdminTarget(ctx context.Context, channel string) (ChannelAdminTarget, error) {
	var target ChannelAdminTarget
	err := store.Pool.QueryRow(ctx, `SELECT c.id,v.id,v.channel_kind,c.enabled AND NOT c.quarantined,v.base_url,v.allowed_cidrs
        FROM channels c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id
        WHERE c.id=$1 AND v.integration_mode='external_relay'`, channel).Scan(&target.ChannelID, &target.VersionID, &target.Kind, &target.Enabled, &target.ServiceURL, &target.CIDRs)
	if errors.Is(err, pgx.ErrNoRows) {
		return target, ErrChannelAdminTarget
	}
	return target, err
}
