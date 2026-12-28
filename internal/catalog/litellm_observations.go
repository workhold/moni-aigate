package catalog

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

// LiteLLMTarget is the channel-version identity used by the LiteLLM
// management plane. It carries no downstream credential.
type LiteLLMTarget struct {
	ChannelID     string   `json:"channel_id"`
	VersionID     string   `json:"version_id"`
	Enabled       bool     `json:"enabled"`
	ServiceURL    string   `json:"-"`
	CIDRs         []string `json:"-"`
	ObservationID string   `json:"observation_id"`
}

type LiteLLMSnapshot struct {
	Connection  string                       `json:"connection"`
	AdminURL    string                       `json:"admin_url"`
	ObservedAt  time.Time                    `json:"observed_at"`
	Deployments []provider.LiteLLMDeployment `json:"deployments"`
}

type LiteLLMView struct {
	LiteLLMTarget
	LastConnection string           `json:"last_connection"`
	LastAttempt    *time.Time       `json:"last_attempt"`
	ErrorCode      string           `json:"error_code"`
	Current        *LiteLLMSnapshot `json:"current"`
	Previous       *LiteLLMSnapshot `json:"previous"`
}

const liteLLMTargetSQL = `SELECT c.id,v.id,c.enabled AND NOT c.quarantined,v.base_url,v.allowed_cidrs,
    COALESCE(last.id,''),COALESCE(last.connection_name,''),last.observed_at,COALESCE(last.error_code,'')
    FROM channels c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id
    LEFT JOIN LATERAL (SELECT id,connection_name,observed_at,error_code FROM litellm_model_observations
        WHERE channel_version_id=v.id ORDER BY observed_at DESC,id DESC LIMIT 1) last ON true
    WHERE c.id=$1 AND v.channel_kind='litellm' AND v.integration_mode='external_relay'`

func readLiteLLMTarget(row pgx.Row) (LiteLLMView, error) {
	var view LiteLLMView
	err := row.Scan(&view.ChannelID, &view.VersionID, &view.Enabled, &view.ServiceURL, &view.CIDRs,
		&view.ObservationID, &view.LastConnection, &view.LastAttempt, &view.ErrorCode)
	return view, err
}

func (store *Store) LiteLLMTarget(ctx context.Context, channel string) (LiteLLMTarget, error) {
	view, err := readLiteLLMTarget(store.Pool.QueryRow(ctx, liteLLMTargetSQL, channel))
	return view.LiteLLMTarget, err
}

func (store *Store) LiteLLMView(ctx context.Context, channel string, keys ...string) (LiteLLMView, error) {
	var view LiteLLMView
	err := pgx.BeginTxFunc(ctx, store.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		view, err = readLiteLLMTarget(tx.QueryRow(ctx, liteLLMTargetSQL, channel))
		if err != nil {
			return err
		}
		if !provider.SafeAdminText(view.LastConnection, 80, keys...) {
			view.LastConnection = ""
		}
		if view.ObservationID == "" {
			return nil
		}
		view.Current, view.Previous, err = LiteLLMSnapshots(ctx, tx, view.VersionID, keys...)
		return err
	})
	return view, err
}

func (snapshot *LiteLLMSnapshot) project(keys []string) bool {
	if !provider.SafeAdminText(snapshot.Connection, 80, keys...) || !provider.SafeAdminText(snapshot.AdminURL, 512, keys...) {
		return false
	}
	for i, d := range snapshot.Deployments {
		if !provider.SafeAdminText(d.ID, 256, keys...) || !provider.SafeAdminText(d.ModelName, 256, keys...) ||
			!provider.SafeAdminText(d.LitellmModel, 256, keys...) ||
			d.CustomLLMProvider != "" && !provider.SafeAdminText(d.CustomLLMProvider, 64, keys...) {
			return false
		}
		snapshot.Deployments[i].APIBase, _ = provider.LiteLLMOrigin(d.APIBase, keys...)
	}
	return true
}

func (store *Store) RecordLiteLLMObservation(ctx context.Context, target LiteLLMTarget, actor, connection, adminURL, code string, deployments []provider.LiteLLMDeployment) error {
	deployments = slices.Clone(deployments)
	for i, deployment := range deployments {
		origin, valid := provider.LiteLLMOrigin(deployment.APIBase)
		if !valid {
			return provider.ErrLiteLLMIncomplete
		}
		deployments[i].APIBase = origin
	}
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
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM litellm_model_observations WHERE channel_version_id=$1
            ORDER BY observed_at DESC,id DESC LIMIT 1),'')`, current).Scan(&lastID); err != nil {
			return err
		}
		if lastID != target.ObservationID {
			return ErrConflict
		}
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `INSERT INTO litellm_model_observations(id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,deployments)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, target.ChannelID, current, actor, connection, adminURL, code, deployments); err != nil {
			return err
		}
		action := "channel.litellm.observed"
		if code != "" {
			action = "channel.litellm.failed"
		}
		return audit(ctx, tx, actor, action, id)
	})
}

// LiteLLMSnapshots compares only successful observations from the same version,
// connection and site. The caller owns the read snapshot.
func LiteLLMSnapshots(ctx context.Context, tx pgx.Tx, version string, keys ...string) (current, previous *LiteLLMSnapshot, err error) {
	rows, err := tx.Query(ctx, `SELECT connection_name,admin_url,observed_at,deployments FROM litellm_model_observations
            WHERE channel_version_id=$1 AND error_code='' AND (connection_name,admin_url)=(
                SELECT connection_name,admin_url FROM litellm_model_observations WHERE channel_version_id=$1 AND error_code=''
                ORDER BY observed_at DESC,id DESC LIMIT 1)
            ORDER BY observed_at DESC,id DESC LIMIT 2`, version)
	if err != nil {
		return nil, nil, err
	}
	snapshots, err := pgx.CollectRows(rows, pgx.RowToStructByPos[LiteLLMSnapshot])
	if err != nil || len(snapshots) == 0 {
		return nil, nil, err
	}
	// Historical observations may predate origin-only projection. Never
	// mutate the append-only record or expose a malformed old address.
	for i := range snapshots {
		if !snapshots[i].project(keys) {
			break // an unsafe snapshot cannot serve as a diff baseline
		}
		if i == 0 {
			current = &snapshots[i]
		} else {
			previous = &snapshots[i]
		}
	}

	return current, previous, nil
}
