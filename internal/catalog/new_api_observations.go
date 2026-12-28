package catalog

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type NewAPITarget struct {
	ChannelID     string   `json:"channel_id"`
	VersionID     string   `json:"version_id"`
	Enabled       bool     `json:"enabled"`
	ServiceURL    string   `json:"-"`
	CIDRs         []string `json:"-"`
	ObservationID string   `json:"observation_id"`
}

type NewAPISnapshot struct {
	Connection string                   `json:"connection"`
	AdminURL   string                   `json:"admin_url"`
	ObservedAt time.Time                `json:"observed_at"`
	Channels   []provider.NewAPIChannel `json:"channels"`
}

type NewAPIBinding struct {
	ModelName     string `json:"model_name"`
	UpstreamModel string `json:"upstream_model"`
	VersionID     string `json:"version_id"`
	Revision      string `json:"revision"`
	Enabled       bool   `json:"enabled"`
}

type NewAPIView struct {
	NewAPITarget
	LastConnection string          `json:"last_connection"`
	LastAttempt    *time.Time      `json:"last_attempt"`
	ErrorCode      string          `json:"error_code"`
	Current        *NewAPISnapshot `json:"current"`
	Previous       *NewAPISnapshot `json:"previous"`
	Bindings       []NewAPIBinding `json:"bindings"`
	Truncated      bool            `json:"truncated"`
}

const newAPITargetSQL = `SELECT c.id,v.id,c.enabled AND NOT c.quarantined,v.base_url,v.allowed_cidrs,
    COALESCE(last.id,''),COALESCE(last.connection_name,''),last.observed_at,COALESCE(last.error_code,'')
    FROM channels c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id
    LEFT JOIN LATERAL (SELECT id,connection_name,observed_at,error_code FROM new_api_observations
        WHERE channel_version_id=v.id ORDER BY observed_at DESC,id DESC LIMIT 1) last ON true
    WHERE c.id=$1 AND v.channel_kind='new_api' AND v.integration_mode='external_relay'`

func readNewAPITarget(row pgx.Row) (NewAPIView, error) {
	var view NewAPIView
	err := row.Scan(&view.ChannelID, &view.VersionID, &view.Enabled, &view.ServiceURL, &view.CIDRs,
		&view.ObservationID, &view.LastConnection, &view.LastAttempt, &view.ErrorCode)
	return view, err
}

func (store *Store) NewAPITarget(ctx context.Context, channel string) (NewAPITarget, error) {
	view, err := readNewAPITarget(store.Pool.QueryRow(ctx, newAPITargetSQL, channel))
	return view.NewAPITarget, err
}

func (store *Store) NewAPIView(ctx context.Context, channel string) (NewAPIView, error) {
	var view NewAPIView
	err := pgx.BeginTxFunc(ctx, store.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		view, err = readNewAPITarget(tx.QueryRow(ctx, newAPITargetSQL, channel))
		if err != nil {
			return err
		}
		view.Bindings = []NewAPIBinding{}
		if !provider.SafeAdminText(view.LastConnection, 80) {
			view.LastConnection = ""
		}
		if view.ObservationID == "" {
			return nil
		}
		view.Current, view.Previous, err = NewAPISnapshots(ctx, tx, view.VersionID)
		if err != nil || view.Current == nil {
			return err
		}
		var bindings []DiscoveryBinding
		if err := tx.QueryRow(ctx, discoveryBindingsSQL, channel).Scan(&bindings); err != nil {
			return err
		}
		if len(bindings) > 1000 {
			view.Truncated = true
			bindings = bindings[:1000]
		}
		for _, binding := range bindings {
			view.Bindings = append(view.Bindings, NewAPIBinding{binding.PublicName, binding.UpstreamModel, binding.ChannelVersionID,
				strconv.FormatInt(binding.Revision, 10), binding.Enabled})
		}
		return nil
	})
	return view, err
}

func (store *Store) RecordNewAPIObservation(ctx context.Context, target NewAPITarget, actor, connection, adminURL, code string, channels []provider.NewAPIChannel) error {
	return pgx.BeginFunc(ctx, store.Pool, func(tx pgx.Tx) error {
		var current string
		var enabled bool
		if err := tx.QueryRow(ctx, `SELECT current_version,enabled AND NOT quarantined FROM channels WHERE id=$1 FOR UPDATE`, target.ChannelID).Scan(&current, &enabled); err != nil {
			return err
		}
		if !enabled || current != target.VersionID {
			return ErrConflict
		}
		var lastID string
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM new_api_observations WHERE channel_version_id=$1
            ORDER BY observed_at DESC,id DESC LIMIT 1),'')`, current).Scan(&lastID); err != nil {
			return err
		}
		if lastID != target.ObservationID {
			return ErrConflict
		}
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `INSERT INTO new_api_observations(id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,channels)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, target.ChannelID, current, actor, connection, adminURL, code, channels); err != nil {
			return err
		}
		action := "channel.new_api.observed"
		if code != "" {
			action = "channel.new_api.failed"
		}
		return audit(ctx, tx, actor, action, id)
	})
}

// NewAPISnapshots compares only successful observations from the same version,
// connection and site. The caller owns the read snapshot.
func NewAPISnapshots(ctx context.Context, tx pgx.Tx, version string) (current, previous *NewAPISnapshot, err error) {
	rows, err := tx.Query(ctx, `SELECT connection_name,admin_url,observed_at,channels FROM new_api_observations
            WHERE channel_version_id=$1 AND error_code='' AND (connection_name,admin_url)=(
                SELECT connection_name,admin_url FROM new_api_observations WHERE channel_version_id=$1 AND error_code=''
                ORDER BY observed_at DESC,id DESC LIMIT 1)
            ORDER BY observed_at DESC,id DESC LIMIT 2`, version)
	if err != nil {
		return nil, nil, err
	}
	snapshots, err := pgx.CollectRows(rows, pgx.RowToStructByPos[NewAPISnapshot])
	if err != nil || len(snapshots) == 0 {
		return nil, nil, err
	}
	// Both observations share one connection and admin URL. Old files
	// could echo another connection's scoped token in these fields.
	if !provider.SafeAdminText(snapshots[0].Connection, 80) || !provider.SafeAdminText(snapshots[0].AdminURL, 512) {
		return nil, nil, nil
	}
	current = &snapshots[0]
	if len(snapshots) == 2 {
		previous = &snapshots[1]
	}

	return current, previous, nil
}
