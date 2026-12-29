package catalog

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type Sub2APITarget struct {
	ChannelID     string   `json:"channel_id"`
	VersionID     string   `json:"version_id"`
	Enabled       bool     `json:"enabled"`
	ServiceURL    string   `json:"-"`
	CIDRs         []string `json:"-"`
	ObservationID string   `json:"observation_id"`
}

type Sub2APISnapshot struct {
	Connection string                          `json:"connection"`
	AdminURL   string                          `json:"admin_url"`
	ObservedAt time.Time                       `json:"observed_at"`
	Resources  []provider.Sub2APIAdminResource `json:"resources"`
}

type Sub2APIView struct {
	Sub2APITarget
	LastConnection string           `json:"last_connection"`
	LastAttempt    *time.Time       `json:"last_attempt"`
	ErrorCode      string           `json:"error_code"`
	Current        *Sub2APISnapshot `json:"current"`
	Previous       *Sub2APISnapshot `json:"previous"`
}

const sub2APITargetSQL = `SELECT c.id,v.id,c.enabled AND NOT c.quarantined,v.base_url,v.allowed_cidrs,
    COALESCE(last.id,''),COALESCE(last.connection_name,''),last.observed_at,COALESCE(last.error_code,'')
    FROM channels c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id
    LEFT JOIN LATERAL (SELECT id,connection_name,observed_at,error_code FROM sub2api_admin_observations
        WHERE channel_version_id=v.id ORDER BY observed_at DESC,id DESC LIMIT 1) last ON true
    WHERE c.id=$1 AND v.channel_kind='sub2api' AND v.integration_mode='external_relay'`

func readSub2APITarget(row pgx.Row) (Sub2APIView, error) {
	var view Sub2APIView
	err := row.Scan(&view.ChannelID, &view.VersionID, &view.Enabled, &view.ServiceURL, &view.CIDRs,
		&view.ObservationID, &view.LastConnection, &view.LastAttempt, &view.ErrorCode)
	return view, err
}

func (store *Store) Sub2APITarget(ctx context.Context, channel string) (Sub2APITarget, error) {
	view, err := readSub2APITarget(store.Pool.QueryRow(ctx, sub2APITargetSQL, channel))
	return view.Sub2APITarget, err
}

func (store *Store) Sub2APIView(ctx context.Context, channel string) (Sub2APIView, error) {
	var view Sub2APIView
	err := pgx.BeginTxFunc(ctx, store.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		view, err = readSub2APITarget(tx.QueryRow(ctx, sub2APITargetSQL, channel))
		if err != nil || view.ObservationID == "" {
			return err
		}
		if !provider.SafeAdminText(view.LastConnection, 80) {
			view.LastConnection = ""
		}
		view.Current, view.Previous, err = Sub2APISnapshots(ctx, tx, view.VersionID)
		return err
	})
	return view, err
}

func (store *Store) RecordSub2APIObservation(ctx context.Context, target Sub2APITarget, actor, connection, adminURL, code string, snapshot provider.Sub2APIAdminSnapshot) error {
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
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM sub2api_admin_observations WHERE channel_version_id=$1 ORDER BY observed_at DESC,id DESC LIMIT 1),'')`, current).Scan(&lastID); err != nil {
			return err
		}
		if lastID != target.ObservationID {
			return ErrConflict
		}
		id := uuid.NewString()
		var resources any
		if code == "" {
			resources = snapshot.Resources
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sub2api_admin_observations(id,channel_id,channel_version_id,actor,connection_name,admin_url,error_code,resources)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, target.ChannelID, current, actor, connection, adminURL, code, resources); err != nil {
			return err
		}
		action := "channel.sub2api.observed"
		if code != "" {
			action = "channel.sub2api.failed"
		}
		return audit(ctx, tx, actor, action, id)
	})
}

func Sub2APISnapshots(ctx context.Context, tx pgx.Tx, version string) (current, previous *Sub2APISnapshot, err error) {
	rows, err := tx.Query(ctx, `SELECT connection_name,admin_url,observed_at,resources FROM sub2api_admin_observations
            WHERE channel_version_id=$1 AND error_code='' AND (connection_name,admin_url)=(
                SELECT connection_name,admin_url FROM sub2api_admin_observations WHERE channel_version_id=$1 AND error_code=''
                ORDER BY observed_at DESC,id DESC LIMIT 1)
            ORDER BY observed_at DESC,id DESC LIMIT 2`, version)
	if err != nil {
		return nil, nil, err
	}
	snapshots, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Sub2APISnapshot])
	if err != nil || len(snapshots) == 0 {
		return nil, nil, err
	}
	validSnapshots := make([]Sub2APISnapshot, 0, len(snapshots))
	for i := range snapshots {
		if !provider.SafeAdminText(snapshots[i].Connection, 80) || !provider.SafeAdminText(snapshots[i].AdminURL, 512) {
			continue
		}
		valid := true
		seenResources := make(map[string]struct{}, len(snapshots[i].Resources))
		for _, resource := range snapshots[i].Resources {
			if !validSub2APIResource(resource, seenResources) {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		validSnapshots = append(validSnapshots, snapshots[i])
	}
	if len(validSnapshots) > 0 {
		current = &validSnapshots[0]
	}
	if len(validSnapshots) > 1 {
		previous = &validSnapshots[1]
	}
	return current, previous, nil
}

// validSub2APIResource is the last trust boundary before an append-only
// observation becomes a generic AdminConnector snapshot. Provider responses
// are already projected, but old rows can outlive a provider version and must
// not be allowed to smuggle arbitrary fields into a change plan.
func validSub2APIResource(resource provider.Sub2APIAdminResource, seen map[string]struct{}) bool {
	allowedFields, requiredFields, ok := sub2APIResourceFieldContract(resource.Type)
	if !ok || !provider.SafeAdminText(resource.Type, 32) || !provider.SafeAdminText(resource.ID, 64) ||
		!provider.SafeAdminText(resource.Name, 256) || !canonicalSub2APIID(resource.ID) {
		return false
	}
	// IDs are numeric in Sub2API. The type prefix is added only by the generic
	// adapter, so the persisted source ID must never contain a prefix itself.
	key := resource.Type + ":" + resource.ID
	if _, exists := seen[key]; exists {
		return false
	}
	seen[key] = struct{}{}
	if len(resource.Fields) > 32 {
		return false
	}
	seenFields := make(map[string]struct{}, len(resource.Fields))
	for _, field := range resource.Fields {
		if !provider.SafeAdminText(field.Name, 64) || !provider.SafeAdminText(field.Value, 512) {
			return false
		}
		if _, allowed := allowedFields[field.Name]; !allowed {
			return false
		}
		if _, duplicate := seenFields[field.Name]; duplicate {
			return false
		}
		seenFields[field.Name] = struct{}{}
	}
	for field := range requiredFields {
		if _, present := seenFields[field]; !present {
			return false
		}
	}
	if resource.Type != "group" && len(resource.Models) != 0 {
		return false
	}
	if len(resource.Models) > 1000 {
		return false
	}
	seenModels := make(map[string]struct{}, len(resource.Models))
	for _, model := range resource.Models {
		if !provider.SafeAdminText(model, 256) {
			return false
		}
		if _, duplicate := seenModels[model]; duplicate {
			return false
		}
		seenModels[model] = struct{}{}
	}
	return true
}

func canonicalSub2APIID(id string) bool {
	number, err := strconv.ParseInt(id, 10, 64)
	return err == nil && number > 0 && strconv.FormatInt(number, 10) == id && !strings.Contains(id, ":")
}

func sub2APIResourceFieldContract(kind string) (allowed, required map[string]struct{}, ok bool) {
	contracts := map[string]struct {
		allowed  []string
		required []string
	}{
		"account": {allowed: []string{"platform", "status", "account_type", "schedulable", "priority", "proxy_id", "oauth_status", "session_status"}, required: []string{"platform", "status"}},
		"group":   {allowed: []string{"platform", "status", "model_allowlist_enabled"}, required: []string{"platform", "status"}},
		"proxy":   {allowed: []string{"protocol", "host", "port", "status", "expires_at"}, required: []string{"protocol", "host", "port", "status"}},
	}
	contract, ok := contracts[kind]
	if !ok {
		return nil, nil, false
	}
	allowed = make(map[string]struct{}, len(contract.allowed))
	required = make(map[string]struct{}, len(contract.required))
	for _, field := range contract.allowed {
		allowed[field] = struct{}{}
	}
	for _, field := range contract.required {
		required[field] = struct{}{}
	}
	return allowed, required, true
}
