package catalog

import (
	"context"
	"net/url"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type ChannelVersionImpact struct {
	Current              ChannelHistoryVersion  `json:"current"`
	Previous             *ChannelHistoryVersion `json:"previous"`
	Changes              []ChannelVersionChange `json:"changes"`
	PublishedBindings    int                    `json:"published_bindings"`
	OlderVersionBindings int                    `json:"older_version_bindings"`
	Bindings             []OlderChannelBinding  `json:"bindings"`
}

type ChannelVersionChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type OlderChannelBinding struct {
	ID               string `json:"id"`
	ModelName        string `json:"model_name"`
	ModelEnabled     bool   `json:"model_enabled"`
	UpstreamModel    string `json:"upstream_model"`
	RouteRevision    string `json:"route_revision"`
	ChannelVersionID string `json:"channel_version_id"`
}

type channelConfiguration struct {
	version ChannelHistoryVersion
	baseURL string
	region  string
	cidrs   []string
	members []CredentialPoolMember
}

func channelConfigurationChanges(previous, current channelConfiguration) []ChannelVersionChange {
	changes := []ChannelVersionChange{}
	add := func(field, before, after string) {
		changes = append(changes, ChannelVersionChange{Field: field, Before: before, After: after})
	}
	if previous.baseURL != current.baseURL {
		before, beforeErr := url.Parse(previous.baseURL)
		after, afterErr := url.Parse(current.baseURL)
		if beforeErr != nil || afterErr != nil {
			add("address", "", "")
		} else {
			if before.Scheme != after.Scheme || before.Host != after.Host {
				add("address", before.Scheme+"://"+before.Host, after.Scheme+"://"+after.Host)
			}
			if before.EscapedPath() != after.EscapedPath() {
				add("path", "", "")
			}
		}
	}
	if previous.region != current.region {
		add("region", previous.region, current.region)
	}
	slices.Sort(previous.cidrs)
	slices.Sort(current.cidrs)
	if !slices.Equal(slices.Compact(previous.cidrs), slices.Compact(current.cidrs)) {
		add("allowed_cidrs", "", "")
	}
	if len(previous.members) != len(current.members) {
		add("pool_size", strconv.Itoa(len(previous.members)), strconv.Itoa(len(current.members)))
	}
	original := make(map[string]CredentialPoolMember, len(previous.members))
	for _, member := range previous.members {
		original[member.CredentialID] = member
	}
	added, settingsChanged := false, false
	for _, member := range current.members {
		prior, found := original[member.CredentialID]
		if !found {
			added = true
			continue
		}
		delete(original, member.CredentialID)
		if prior.Position != member.Position || prior.Weight != member.Weight || prior.MaxInflight != member.MaxInflight || prior.Label != member.Label {
			settingsChanged = true
		}
	}
	if added && len(original) > 0 {
		add("credentials", "", "")
	}
	if settingsChanged {
		add("pool_settings", "", "")
	}
	return changes
}

func (store *Store) ChannelVersionImpact(ctx context.Context, channel, previous, expectedCurrent, cursor string) (ChannelVersionImpact, error) {
	impact := ChannelVersionImpact{Changes: []ChannelVersionChange{}}
	err := pgx.BeginTxFunc(ctx, store.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT v.id,v.channel_id,v.created_at,v.id=c.current_version,
            v.base_url,v.region,v.allowed_cidrs,
            (SELECT jsonb_agg(jsonb_build_object('credential_id',p.credential_id,'position',p.position,
                'weight',p.weight,'max_inflight',p.max_inflight,'label',p.label))
             FROM channel_version_credentials p WHERE p.channel_id=c.id AND p.channel_version_id=v.id)
            FROM channels c JOIN channel_versions v ON v.channel_id=c.id
            WHERE c.id=$1 AND (v.id=c.current_version OR $2='' OR v.id=$2)
            ORDER BY (v.id=c.current_version) DESC,v.created_at DESC,v.id COLLATE "C" DESC LIMIT 2`, channel, previous)
		if err != nil {
			return err
		}
		versions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (channelConfiguration, error) {
			var config channelConfiguration
			version := &config.version
			err := row.Scan(&version.ID, &version.ChannelID, &version.CreatedAt, &version.IsCurrent,
				&config.baseURL, &config.region, &config.cidrs, &config.members)
			version.CreatedAt = version.CreatedAt.UTC()
			return config, err
		})
		if err != nil {
			return err
		}
		if len(versions) == 0 || !versions[0].version.IsCurrent {
			return pgx.ErrNoRows
		}
		impact.Current = versions[0].version
		if expectedCurrent != "" && expectedCurrent != impact.Current.ID {
			return ErrConflict
		}
		if previous == impact.Current.ID {
			return ErrInvalid
		}
		if len(versions) == 2 {
			impact.Previous = &versions[1].version
			impact.Changes = channelConfigurationChanges(versions[1], versions[0])
		} else if previous != "" {
			return pgx.ErrNoRows
		}
		return tx.QueryRow(ctx, `WITH published AS (
            SELECT binding.id,model.public_name AS model_name,model.enabled AS model_enabled,
                binding.upstream_model,policy.revision::text AS route_revision,binding.channel_version_id
            FROM model_bindings binding
            JOIN route_policy_versions policy ON policy.id=binding.route_policy_version_id
            JOIN models model ON model.id=policy.model_id AND model.active_revision=policy.revision
            WHERE binding.channel_id=$1
        )
        SELECT count(*),count(*) FILTER (WHERE channel_version_id<>$2),
            (SELECT coalesce(jsonb_agg(page ORDER BY page.id COLLATE "C"),'[]'::jsonb) FROM (
                SELECT * FROM published WHERE channel_version_id<>$2 AND id COLLATE "C">$3
                ORDER BY id COLLATE "C" LIMIT $4
            ) page)
        FROM published`, channel, impact.Current.ID, cursor, ChannelHistoryPageSize+1).
			Scan(&impact.PublishedBindings, &impact.OlderVersionBindings, &impact.Bindings)
	})
	return impact, err
}
