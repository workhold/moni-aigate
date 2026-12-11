package catalog

import (
	"context"
	"time"

	"github.com/moni-ai/moni-aigate/internal/provider"
)

const ChannelHistoryPageSize = 50

type ChannelHistoryCursor struct {
	CreatedAt time.Time `json:"t"`
	ID        string    `json:"id"`
}

type ChannelHistoryVersion struct {
	ID        string    `json:"id"`
	ChannelID string    `json:"channel_id"`
	CreatedAt time.Time `json:"created_at"`
	IsCurrent bool      `json:"is_current"`
}

type GatewayOnboardingHistoryEntry struct {
	ID               string                `json:"id"`
	ChannelID        string                `json:"channel_id"`
	ChannelVersionID string                `json:"channel_version_id"`
	UpstreamModel    string                `json:"upstream_model"`
	CreatedAt        time.Time             `json:"created_at"`
	CompletedAt      *time.Time            `json:"completed_at"`
	Status           string                `json:"status"`
	ProtocolSuccess  *bool                 `json:"protocol_success"`
	UsageStatus      *provider.UsageStatus `json:"usage_status"`
	LatencyMS        *int64                `json:"latency_ms"`
	ErrorCode        *string               `json:"error_code"`
	CostStatus       string                `json:"cost_status"`
}

// An owned, eligible channel returns one aggregate row even after the last page.
// Trial history restricts the current and historical versions to external relays.
func (s *Store) ListChannelHistoryVersions(ctx context.Context, channel string, after ChannelHistoryCursor, externalOnly bool) ([]ChannelHistoryVersion, error) {
	var result []ChannelHistoryVersion
	err := s.Pool.QueryRow(ctx, `
SELECT coalesce(jsonb_agg(to_jsonb(page) ORDER BY page.created_at DESC,page.id COLLATE "C" DESC)
                FILTER (WHERE page.id IS NOT NULL),'[]'::jsonb)
FROM channels c
JOIN channel_versions current ON current.id=c.current_version AND current.channel_id=c.id
LEFT JOIN LATERAL (
    SELECT v.id,v.channel_id,v.created_at,v.id=c.current_version AS is_current
    FROM channel_versions v
    WHERE v.channel_id=c.id AND (NOT $5::boolean OR (v.channel_kind<>'direct' AND v.integration_mode='external_relay'))
      AND ($2::text='' OR (v.created_at,v.id COLLATE "C")<($3::timestamptz,$2::text COLLATE "C"))
    ORDER BY v.created_at DESC,v.id COLLATE "C" DESC
    LIMIT $4
) page ON true
WHERE c.id=$1 AND (NOT $5::boolean OR (current.channel_kind<>'direct' AND current.integration_mode='external_relay'))
GROUP BY c.id`, channel, after.ID, after.CreatedAt, ChannelHistoryPageSize+1, externalOnly).Scan(&result)
	for index := range result {
		result[index].CreatedAt = result[index].CreatedAt.UTC()
	}
	return result, err
}

// The version and its discoveries are scoped to the same channel. Joining the
// immutable intent and its optional receipt uses one statement snapshot.
func (s *Store) ListGatewayOnboardingProbes(ctx context.Context, channel, version string, after ChannelHistoryCursor) ([]GatewayOnboardingHistoryEntry, error) {
	var result []GatewayOnboardingHistoryEntry
	err := s.Pool.QueryRow(ctx, `
SELECT coalesce(jsonb_agg(to_jsonb(page) ORDER BY page.created_at DESC,page.id COLLATE "C" DESC)
                FILTER (WHERE page.id IS NOT NULL),'[]'::jsonb)
FROM channels c
JOIN channel_versions current ON current.id=c.current_version AND current.channel_id=c.id
JOIN channel_versions v ON v.id=$2 AND v.channel_id=c.id
LEFT JOIN LATERAL (
    SELECT p.id,d.channel_id,d.channel_version_id,p.upstream_model,p.created_at,r.completed_at,
           CASE WHEN r.probe_id IS NULL THEN 'pending' WHEN r.error_code='' THEN 'passed' ELSE 'failed' END AS status,
           r.protocol_success,r.usage_status,r.latency_ms,nullif(r.error_code,'') AS error_code,'unknown' AS cost_status
    FROM channel_model_discoveries d
    JOIN gateway_onboarding_probes p ON p.discovery_id=d.id
    LEFT JOIN gateway_onboarding_probe_results r ON r.probe_id=p.id
    WHERE d.channel_id=c.id AND d.channel_version_id=v.id
      AND ($3::text='' OR (p.created_at,p.id COLLATE "C")<($4::timestamptz,$3::text COLLATE "C"))
    ORDER BY p.created_at DESC,p.id COLLATE "C" DESC
    LIMIT $5
) page ON true
WHERE c.id=$1 AND current.channel_kind<>'direct' AND current.integration_mode='external_relay'
  AND v.channel_kind<>'direct' AND v.integration_mode='external_relay'
GROUP BY c.id`, channel, version, after.ID, after.CreatedAt, ChannelHistoryPageSize+1).Scan(&result)
	for index := range result {
		entry := &result[index]
		entry.CreatedAt = entry.CreatedAt.UTC()
		if entry.CompletedAt != nil {
			completedAt := entry.CompletedAt.UTC()
			entry.CompletedAt = &completedAt
		}
	}
	return result, err
}
