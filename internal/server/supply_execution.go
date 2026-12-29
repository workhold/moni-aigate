package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/adminconnector"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

type supplyListResponse struct {
	ID                    string     `json:"id"`
	Name                  string     `json:"name"`
	Status                string     `json:"status"`
	ChannelType           string     `json:"channel_type"`
	CurrentVersion        string     `json:"current_version"`
	VersionCreatedAt      time.Time  `json:"version_created_at"`
	CredentialPool        string     `json:"credential_pool"`
	DiscoveryStatus       string     `json:"discovery_status"`
	TrialStatus           string     `json:"trial_status"`
	LastExecutionAt       *time.Time `json:"last_execution_at"`
	PendingReconciliation int        `json:"pending_reconciliation"`
}

type supplyVersion struct {
	ID        string    `json:"id"`
	Current   bool      `json:"current"`
	Status    string    `json:"status"`
	Protocol  string    `json:"protocol"`
	Region    string    `json:"region"`
	CreatedAt time.Time `json:"created_at"`
}

type supplyDiscovery struct {
	Status      string     `json:"status"`
	CreatedAt   *time.Time `json:"created_at"`
	ModelCount  int        `json:"model_count"`
	UsageStatus string     `json:"usage_status"`
	ErrorCode   string     `json:"error_code"`
}

type supplyConnector struct {
	Kind            string     `json:"kind"`
	ReadSnapshot    bool       `json:"read_snapshot"`
	BuildChangePlan bool       `json:"build_change_plan"`
	Write           bool       `json:"write"`
	BlockedReason   string     `json:"blocked_reason"`
	ObservedAt      *time.Time `json:"observed_at"`
	ResourceCount   *int       `json:"resource_count"`
	DiffCount       *int       `json:"diff_count"`
}

type supplyAttempt struct {
	RequestID            string    `json:"request_id"`
	TenantID             string    `json:"tenant_id"`
	ChannelVersion       string    `json:"channel_version"`
	Sequence             int       `json:"sequence"`
	UpstreamModel        string    `json:"upstream_model"`
	CreatedAt            time.Time `json:"created_at"`
	DeliveryState        string    `json:"delivery_state"`
	ProtocolOutcome      string    `json:"protocol_outcome"`
	UsageStatus          string    `json:"usage_status"`
	CostStatus           string    `json:"cost_status"`
	EvidencePhases       int       `json:"evidence_phase_count"`
	Conflict             bool      `json:"conflict"`
	DownstreamIDRecorded bool      `json:"downstream_request_id_recorded"`
	DrilldownURL         string    `json:"drilldown_url"`
}

type supplyExecutionCounts struct {
	Attempts  int `json:"attempts"`
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
	Pending   int `json:"pending"`
	Unknown   int `json:"unknown"`
	Conflicts int `json:"conflicts"`
}

type supplyDetail struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Status         string          `json:"status"`
	ChannelType    string          `json:"channel_type"`
	Versions       []supplyVersion `json:"versions"`
	CredentialPool struct {
		Total   int `json:"total"`
		Active  int `json:"active"`
		Revoked int `json:"revoked"`
	} `json:"credential_pool"`
	Discovery      *supplyDiscovery      `json:"discovery"`
	Trial          *supplyDiscovery      `json:"trial"`
	Connector      supplyConnector       `json:"connector"`
	Execution24h   supplyExecutionCounts `json:"execution_24h"`
	RecentAttempts []supplyAttempt       `json:"recent_attempts"`
}

const supplyPageSize = 200

// Existing channel labels may contain controls. Keep the display safe for the
// strict browser contract without changing any stored identity or route.
func supplyLabel(raw string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
}

const supplyStatusSQL = `CASE WHEN c.quarantined THEN 'quarantined'
 WHEN c.enabled THEN 'active' ELSE 'disabled' END`

// Only current-version observations apply to the selected configuration.
// A discovery is a directory read and never proves inference usage.
const supplyDiscoverySQL = `SELECT COALESCE(r.status,'pending') AS status, d.created_at,
 COALESCE(jsonb_array_length(r.model_ids),0) AS models, COALESCE(r.error_code,'') AS error_code
 FROM channel_model_discoveries d
 LEFT JOIN channel_model_discovery_results r ON r.discovery_id=d.id
 WHERE d.channel_version_id=v.id
 ORDER BY d.created_at DESC,d.id DESC LIMIT 1`

const supplyTrialSQL = `SELECT CASE WHEN r.probe_id IS NULL THEN 'pending'
 WHEN r.error_code='' THEN 'completed' ELSE 'failed' END AS status, p.created_at,
 COALESCE(r.usage_status,'missing') AS usage_status,COALESCE(r.error_code,'') AS error_code
 FROM gateway_onboarding_probes p JOIN channel_model_discoveries d ON d.id=p.discovery_id
 LEFT JOIN gateway_onboarding_probe_results r ON r.probe_id=p.id
 WHERE d.channel_version_id=v.id
 ORDER BY p.created_at DESC,p.id DESC LIMIT 1`

const supplyPoolSQL = `SELECT count(*) AS total,count(*) FILTER(WHERE k.revoked_at IS NULL) AS active,
 count(*) FILTER(WHERE k.revoked_at IS NOT NULL) AS revoked
 FROM channel_version_credentials member JOIN channel_credentials k ON k.id=member.credential_id
 WHERE member.channel_version_id=v.id`

const supplyWindowSQL = `a.created_at >= CURRENT_TIMESTAMP - interval '24 hours' AND a.created_at < CURRENT_TIMESTAMP`

const supplyListSQL = `WITH page AS MATERIALIZED (
 SELECT c.id,c.name,c.quarantined,c.enabled,c.current_version FROM channels c
 WHERE c.id COLLATE "C" > $1 ORDER BY c.id COLLATE "C" LIMIT $2
)
SELECT c.id,c.name,` + supplyStatusSQL + `,v.channel_kind,v.id,v.created_at,
 CASE WHEN pool.active>0 THEN 'available' ELSE 'empty' END,
 COALESCE(discovery.status,'unknown'),COALESCE(trial.status,'unknown'),
 (SELECT max(a.created_at) FROM upstream_attempts a WHERE a.channel_id=c.id),
 (SELECT count(*) FROM upstream_attempts a JOIN request_records r ON r.id=a.request_id AND r.tenant_id=a.tenant_id
   WHERE a.channel_id=c.id AND ` + supplyWindowSQL + ` AND (` + attemptPendingSQL + ` OR EXISTS (
      SELECT 1 FROM (` + latestInnerCostsSQL + `) component WHERE component.basis='unknown' OR component.amount_micro IS NULL)))
 FROM page c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id
 CROSS JOIN LATERAL (` + supplyPoolSQL + `) pool
 LEFT JOIN LATERAL (` + supplyDiscoverySQL + `) discovery ON true
 LEFT JOIN LATERAL (` + supplyTrialSQL + `) trial ON true
 ORDER BY c.id COLLATE "C"`

func (s *Server) supplyExecutionChannels(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	ctx := c.Request.Context()
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	cursor := query.Get("cursor")
	if err != nil || len(c.Request.URL.RawQuery) > 256 || len(query) > 0 && (len(query) != 1 || len(query["cursor"]) != 1 || !channelHistoryID(cursor)) {
		s.fail(c, http.StatusBadRequest, "invalid_query", "渠道游标无效")
		return
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		s.error(c, err)
		return
	}
	defer tx.Rollback(ctx)
	if cursor != "" {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM channels WHERE id=$1)", cursor).Scan(&exists); err != nil {
			s.error(c, err)
			return
		}
		if !exists {
			s.fail(c, 400, "invalid_query", "渠道游标已失效")
			return
		}
	}
	rows, err := tx.Query(ctx, supplyListSQL, cursor, supplyPageSize+1)
	if err != nil {
		s.error(c, err)
		return
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[supplyListResponse])
	if err != nil {
		s.error(c, err)
		return
	}
	for i := range out {
		out[i].Name = supplyLabel(out[i].Name)
	}
	next := ""
	if len(out) > supplyPageSize {
		out = out[:supplyPageSize]
		next = out[len(out)-1].ID
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "next_cursor": next, "request_id": c.GetString("request_id")})
}

const supplyChannelSQL = `SELECT c.name,` + supplyStatusSQL + `,v.id,v.channel_kind,v.integration_mode,
 v.base_url,v.allowed_cidrs,pool.total,pool.active,pool.revoked,
 CASE WHEN discovery.created_at IS NOT NULL THEN jsonb_build_object('status',discovery.status,
   'created_at',discovery.created_at,'model_count',discovery.models,'usage_status','unknown','error_code',discovery.error_code) END,
 CASE WHEN trial.created_at IS NOT NULL THEN jsonb_build_object('status',trial.status,'created_at',trial.created_at,
   'model_count',0,'usage_status',trial.usage_status,'error_code',trial.error_code) END
 FROM channels c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id
 CROSS JOIN LATERAL (` + supplyPoolSQL + `) pool
 LEFT JOIN LATERAL (` + supplyDiscoverySQL + `) discovery ON true
 LEFT JOIN LATERAL (` + supplyTrialSQL + `) trial ON true WHERE c.id=$1`

const supplyVersionsSQL = `SELECT v.id,v.id=$2,
 CASE WHEN v.id=$2 THEN 'current' ELSE 'historical' END,v.provider,v.region,v.created_at
 FROM channel_versions v WHERE v.channel_id=$1
 ORDER BY (v.id=$2) DESC,v.created_at DESC,v.id COLLATE "C" DESC LIMIT 20`

const supplyEvidenceSQL = `e.outer_attempt_id=a.id AND e.source='execution'
 AND e.source_event_id IN (a.id||':execution',a.id||':finalization')`

const supplyCountsSQL = `SELECT count(*),
 count(*) FILTER(WHERE a.delivery_state='completed'),count(*) FILTER(WHERE a.delivery_state='failed'),
 count(*) FILTER(WHERE a.delivery_state IN ('prepared','sending')),count(*) FILTER(WHERE a.delivery_state='unknown'),
 count(*) FILTER(WHERE EXISTS(SELECT 1 FROM execution_evidence e
   JOIN execution_evidence_conflicts x ON x.evidence_id=e.id WHERE ` + supplyEvidenceSQL + `))
 FROM upstream_attempts a WHERE a.channel_id=$1 AND ` + supplyWindowSQL

const supplyAttemptsSQL = `SELECT a.request_id,a.tenant_id,a.channel_version_id,a.sequence,a.upstream_model,
 a.created_at,a.delivery_state,COALESCE(f.protocol_outcome,'unknown'),COALESCE(f.supplier_usage_state,'unknown'),
 a.cost_status,evidence.phases,evidence.conflict,evidence.recorded
 FROM (SELECT id,request_id,tenant_id,channel_version_id,sequence,upstream_model,created_at,delivery_state,cost_status
       FROM upstream_attempts WHERE channel_id=$1 ORDER BY created_at DESC,id COLLATE "C" DESC LIMIT 50) a
 ` + textAttemptLatestFinalizationJoinSQL + `
 CROSS JOIN LATERAL (
    SELECT count(*) AS phases,
      COALESCE(bool_or(EXISTS(SELECT 1 FROM execution_evidence_conflicts x WHERE x.evidence_id=e.id)),false) AS conflict,
      COALESCE(bool_or(e.source_event_id=a.id||':execution' AND jsonb_typeof(e.evidence->'downstream_request_id')='string'
         AND e.evidence->>'downstream_request_id' NOT IN ('','missing','unknown')),false) AS recorded
    FROM execution_evidence e WHERE ` + supplyEvidenceSQL + `
 ) evidence
 ORDER BY a.created_at DESC,a.id COLLATE "C" DESC`

func (s *Server) supplyExecutionChannel(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	if _, ok := channelHistoryQuery(c, 0); !ok {
		s.fail(c, 400, "invalid_query", "渠道标识或参数无效")
		return
	}
	ctx := c.Request.Context()
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		s.error(c, err)
		return
	}
	defer tx.Rollback(ctx)
	d := supplyDetail{ID: c.Param("id")}
	var mode string
	target := adminconnector.Target{ChannelID: d.ID}
	err = tx.QueryRow(ctx, supplyChannelSQL, d.ID).Scan(&d.Name, &d.Status, &target.VersionID, &d.ChannelType, &mode,
		&target.ServiceURL, &target.CIDRs, &d.CredentialPool.Total, &d.CredentialPool.Active, &d.CredentialPool.Revoked, &d.Discovery, &d.Trial)
	if errors.Is(err, pgx.ErrNoRows) {
		s.fail(c, 404, "not_found", "渠道不存在")
		return
	}
	if err != nil {
		s.error(c, err)
		return
	}
	d.Name = supplyLabel(d.Name)
	target.Enabled = d.Status == "active"
	if err = s.supplyConnectorSummary(ctx, tx, &d.Connector, target, d.ChannelType, mode); err != nil {
		s.error(c, err)
		return
	}
	if err = d.readSupplyExecution(ctx, tx, target.VersionID); err != nil {
		s.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": d, "request_id": c.GetString("request_id")})
}

func (d *supplyDetail) readSupplyExecution(ctx context.Context, tx pgx.Tx, version string) error {
	rows, err := tx.Query(ctx, supplyVersionsSQL, d.ID, version)
	if err != nil {
		return err
	}
	d.Versions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[supplyVersion])
	if err != nil {
		return err
	}
	for i := range d.Versions {
		d.Versions[i].Region = supplyLabel(d.Versions[i].Region)
	}
	counts := &d.Execution24h
	if err = tx.QueryRow(ctx, supplyCountsSQL, d.ID).Scan(&counts.Attempts, &counts.Completed, &counts.Failed, &counts.Pending, &counts.Unknown, &counts.Conflicts); err != nil {
		return err
	}
	rows, err = tx.Query(ctx, supplyAttemptsSQL, d.ID)
	if err != nil {
		return err
	}
	d.RecentAttempts, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (supplyAttempt, error) {
		var a supplyAttempt
		err := row.Scan(&a.RequestID, &a.TenantID, &a.ChannelVersion, &a.Sequence, &a.UpstreamModel, &a.CreatedAt, &a.DeliveryState, &a.ProtocolOutcome, &a.UsageStatus, &a.CostStatus, &a.EvidencePhases, &a.Conflict, &a.DownstreamIDRecorded)
		a.UpstreamModel = supplyLabel(a.UpstreamModel)
		a.DrilldownURL = "/platform/request-profit?request_id=" + url.QueryEscape(a.RequestID) + "&tenant_id=" + url.QueryEscape(a.TenantID) + "&source=text"
		return a, err
	})
	return err
}

// Read the connector's declared capabilities and persisted observations only.
// Neither a live ReadSnapshot nor a write is appropriate on this read path.
func (s *Server) supplyConnectorSummary(ctx context.Context, tx pgx.Tx, out *supplyConnector, target adminconnector.Target, kind, mode string) error {
	out.Kind = kind
	out.BlockedReason = "unsupported_kind"
	if mode != "external_relay" || s.AdminConnectors == nil {
		return nil
	}
	connector, err := s.AdminConnectors.Lookup(kind)
	if errors.Is(err, adminconnector.ErrUnsupportedKind) {
		return nil
	}
	if err != nil {
		return err
	}
	caps, err := connector.Capabilities(ctx, target)
	if err != nil {
		return err
	}
	out.ReadSnapshot, out.BuildChangePlan, out.BlockedReason = caps.ReadSnapshot, caps.BuildChangePlan, caps.BlockedReason
	switch kind {
	case "new_api":
		now, previous, err := catalog.NewAPISnapshots(ctx, tx, target.VersionID)
		if err != nil {
			return err
		}
		return summarizeSupplySnapshots(out, now, previous, newAPISnapshotToGeneric)
	case "litellm":
		now, previous, err := catalog.LiteLLMSnapshots(ctx, tx, target.VersionID, readAdminConnectionFile(s.Config.LiteLLMAdminConnectionsFile).tokens...)
		if err != nil {
			return err
		}
		return summarizeSupplySnapshots(out, now, previous, liteLLMSnapshotToGeneric)
	case "sub2api":
		now, previous, err := catalog.Sub2APISnapshots(ctx, tx, target.VersionID)
		if err != nil {
			return err
		}
		return summarizeSupplySnapshots(out, now, previous, func(snapshot catalog.Sub2APISnapshot) adminconnector.Snapshot {
			return sub2APISnapshotToGeneric(snapshot, snapshot.Connection, snapshot.AdminURL)
		})
	}
	return nil
}

func summarizeSupplySnapshots[T any](out *supplyConnector, current, previous *T, convert func(T) adminconnector.Snapshot) error {
	if current == nil {
		return nil
	}
	latest := convert(*current)
	n := len(latest.Resources)
	out.ObservedAt, out.ResourceCount = &latest.ObservedAt, &n
	if previous == nil {
		return nil
	}
	plan, err := adminconnector.BuildChangePlan(convert(*previous), latest)
	if err != nil {
		return err
	}
	changes := len(plan.Changes)
	out.DiffCount = &changes
	return nil
}
