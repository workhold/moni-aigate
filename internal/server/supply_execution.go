package server

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type supplyChannelRow struct {
	ID, Name, Status, Kind, Version                      string
	VersionCreated                                       time.Time
	CredentialTotal, CredentialActive, CredentialRevoked int
	DiscoveryStatus, TrialStatus                         string
	LastExecution                                        *time.Time
	Pending, VersionCount                                int
}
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
	ResourceCount   int        `json:"resource_count"`
	DiffCount       int        `json:"diff_count"`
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

func safeOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
func (s *Server) supplyExecutionChannels(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	tx, err := s.Pool.BeginTx(c.Request.Context(), pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		s.error(c, err)
		return
	}
	defer tx.Rollback(c.Request.Context())
	rows, err := tx.Query(c.Request.Context(), `SELECT c.id,c.name,CASE WHEN c.quarantined THEN 'quarantined' WHEN c.enabled THEN 'active' ELSE 'disabled' END,v.channel_kind,v.id,v.created_at,(SELECT count(*) FROM channel_credentials x WHERE x.channel_id=c.id),(SELECT count(*) FROM channel_credentials x WHERE x.channel_id=c.id AND x.revoked_at IS NULL),(SELECT count(*) FROM channel_credentials x WHERE x.channel_id=c.id AND x.revoked_at IS NOT NULL),COALESCE((SELECT CASE WHEN r.status='completed' THEN 'completed' ELSE r.status END FROM channel_model_discoveries d LEFT JOIN channel_model_discovery_results r ON r.discovery_id=d.id WHERE d.channel_id=c.id ORDER BY d.created_at DESC,d.id DESC LIMIT 1),'unknown'),COALESCE((SELECT CASE WHEN r.error_code='' AND r.protocol_success THEN 'completed' ELSE CASE WHEN r.probe_id IS NULL THEN 'pending' ELSE 'failed' END END FROM gateway_onboarding_probes p JOIN channel_model_discoveries d ON d.id=p.discovery_id LEFT JOIN gateway_onboarding_probe_results r ON r.probe_id=p.id WHERE d.channel_id=c.id ORDER BY p.created_at DESC,p.id DESC LIMIT 1),'unknown'),(SELECT max(a.created_at) FROM upstream_attempts a WHERE a.channel_id=c.id),(SELECT count(*) FROM upstream_attempts a WHERE a.channel_id=c.id AND a.delivery_state IN ('prepared','sending','unknown')), (SELECT count(*) FROM channel_versions x WHERE x.channel_id=c.id) FROM channels c JOIN channel_versions v ON v.id=c.current_version ORDER BY c.name COLLATE "C",c.id COLLATE "C" LIMIT 200`)
	if err != nil {
		s.error(c, err)
		return
	}
	defer rows.Close()
	out := make([]supplyListResponse, 0)
	for rows.Next() {
		var r supplyChannelRow
		if err = rows.Scan(&r.ID, &r.Name, &r.Status, &r.Kind, &r.Version, &r.VersionCreated, &r.CredentialTotal, &r.CredentialActive, &r.CredentialRevoked, &r.DiscoveryStatus, &r.TrialStatus, &r.LastExecution, &r.Pending, &r.VersionCount); err != nil {
			s.error(c, err)
			return
		}
		pool := "empty"
		if r.CredentialActive > 0 {
			pool = "available"
		}
		out = append(out, supplyListResponse{r.ID, r.Name, r.Status, r.Kind, r.Version, r.VersionCreated, pool, r.DiscoveryStatus, r.TrialStatus, r.LastExecution, r.Pending})
	}
	if err = rows.Err(); err != nil {
		s.error(c, err)
		return
	}
	c.JSON(200, gin.H{"data": out, "request_id": c.GetString("request_id")})
}

func (s *Server) supplyExecutionChannel(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	ctx := c.Request.Context()
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		s.error(c, err)
		return
	}
	defer tx.Rollback(ctx)
	id := c.Param("id")
	var d supplyDetail
	var kind string
	var enabled, quarantined bool
	if err = tx.QueryRow(ctx, `SELECT c.id,c.name,c.enabled,c.quarantined,v.channel_kind FROM channels c JOIN channel_versions v ON v.id=c.current_version WHERE c.id=$1`, id).Scan(&d.ID, &d.Name, &enabled, &quarantined, &kind); errors.Is(err, pgx.ErrNoRows) {
		s.fail(c, 404, "not_found", "渠道不存在")
		return
	} else if err != nil {
		s.error(c, err)
		return
	}
	d.ChannelType = kind
	d.Status = "disabled"
	if enabled {
		d.Status = "active"
	}
	if quarantined {
		d.Status = "quarantined"
	}
	d.Versions = []supplyVersion{}
	rows, err := tx.Query(ctx, `SELECT v.id,v.id=c.current_version,CASE WHEN c.quarantined THEN 'quarantined' WHEN c.enabled THEN 'active' ELSE 'disabled' END,v.provider,v.region,v.created_at FROM channel_versions v JOIN channels c ON c.id=v.channel_id WHERE v.channel_id=$1 ORDER BY v.created_at DESC,v.id COLLATE "C" DESC LIMIT 20`, id)
	if err != nil {
		s.error(c, err)
		return
	}
	for rows.Next() {
		var v supplyVersion
		if err = rows.Scan(&v.ID, &v.Current, &v.Status, &v.Protocol, &v.Region, &v.CreatedAt); err != nil {
			s.error(c, err)
			return
		}
		v.CreatedAt = v.CreatedAt.UTC()
		d.Versions = append(d.Versions, v)
	}
	rows.Close()
	var total, active, revoked int
	if err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE revoked_at IS NULL),count(*) FILTER(WHERE revoked_at IS NOT NULL) FROM channel_credentials WHERE channel_id=$1`, id).Scan(&total, &active, &revoked); err != nil {
		s.error(c, err)
		return
	}
	d.CredentialPool.Total, d.CredentialPool.Active, d.CredentialPool.Revoked = total, active, revoked
	var discovery supplyDiscovery
	if err := tx.QueryRow(ctx, `SELECT CASE WHEN r.discovery_id IS NULL THEN 'pending' ELSE r.status END,d.created_at,jsonb_array_length(COALESCE(r.model_ids,'[]')),CASE WHEN r.status='completed' THEN 'confirmed_final' ELSE 'missing' END,COALESCE(r.error_code,'') FROM channel_model_discoveries d LEFT JOIN channel_model_discovery_results r ON r.discovery_id=d.id WHERE d.channel_id=$1 ORDER BY d.created_at DESC,d.id DESC LIMIT 1`, id).Scan(&discovery.Status, &discovery.CreatedAt, &discovery.ModelCount, &discovery.UsageStatus, &discovery.ErrorCode); err == nil {
		d.Discovery = &discovery
	}
	var trial supplyDiscovery
	if err := tx.QueryRow(ctx, `SELECT CASE WHEN r.probe_id IS NULL THEN 'pending' WHEN r.error_code='' THEN 'completed' ELSE 'failed' END,p.created_at,0,COALESCE(r.usage_status,'missing'),COALESCE(NULLIF(r.error_code,''),'') FROM gateway_onboarding_probes p JOIN channel_model_discoveries d ON d.id=p.discovery_id LEFT JOIN gateway_onboarding_probe_results r ON r.probe_id=p.id WHERE d.channel_id=$1 ORDER BY p.created_at DESC,p.id DESC LIMIT 1`, id).Scan(&trial.Status, &trial.CreatedAt, &trial.ModelCount, &trial.UsageStatus, &trial.ErrorCode); err == nil {
		d.Trial = &trial
	}
	d.Connector = supplyConnector{Kind: kind, Write: false, BlockedReason: "unsupported_kind"}
	if s.AdminConnectors != nil {
		if _, lookupErr := s.AdminConnectors.Lookup(kind); lookupErr == nil {
			d.Connector.ReadSnapshot = true
			d.Connector.BuildChangePlan = true
			d.Connector.BlockedReason = ""
		}
	}
	_ = tx.QueryRow(ctx, `SELECT o.observed_at,COALESCE(jsonb_array_length(o.channels),0),0 FROM new_api_observations o WHERE o.channel_id=$1 AND o.error_code='' ORDER BY o.observed_at DESC,o.id DESC LIMIT 1`, id).Scan(&d.Connector.ObservedAt, &d.Connector.ResourceCount)
	if d.Connector.ObservedAt != nil {
		_ = tx.QueryRow(ctx, `SELECT CASE WHEN count(*)=2 AND min(payload::text)<>max(payload::text) THEN 1 ELSE 0 END FROM (SELECT o.channels AS payload FROM new_api_observations o WHERE o.channel_id=$1 AND o.error_code='' ORDER BY o.observed_at DESC,o.id DESC LIMIT 2) q`, id).Scan(&d.Connector.DiffCount)
	}
	if d.Connector.ObservedAt == nil {
		_ = tx.QueryRow(ctx, `SELECT o.observed_at,COALESCE(jsonb_array_length(o.deployments),0),0 FROM litellm_model_observations o WHERE o.channel_id=$1 AND o.error_code='' ORDER BY o.observed_at DESC,o.id DESC LIMIT 1`, id).Scan(&d.Connector.ObservedAt, &d.Connector.ResourceCount)
		if d.Connector.ObservedAt != nil {
			_ = tx.QueryRow(ctx, `SELECT CASE WHEN count(*)=2 AND min(payload::text)<>max(payload::text) THEN 1 ELSE 0 END FROM (SELECT o.deployments AS payload FROM litellm_model_observations o WHERE o.channel_id=$1 AND o.error_code='' ORDER BY o.observed_at DESC,o.id DESC LIMIT 2) q`, id).Scan(&d.Connector.DiffCount)
		}
	}
	_ = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE a.delivery_state='completed'),count(*) FILTER(WHERE a.delivery_state='failed'),count(*) FILTER(WHERE a.delivery_state IN ('prepared','sending')),count(*) FILTER(WHERE a.delivery_state='unknown'),count(*) FILTER(WHERE EXISTS(SELECT 1 FROM execution_evidence e JOIN execution_evidence_conflicts x ON x.evidence_id=e.id WHERE e.outer_attempt_id=a.id)) FROM upstream_attempts a WHERE a.channel_id=$1 AND a.created_at >= CURRENT_TIMESTAMP - interval '24 hours'`, id).Scan(&d.Execution24h.Attempts, &d.Execution24h.Completed, &d.Execution24h.Failed, &d.Execution24h.Pending, &d.Execution24h.Unknown, &d.Execution24h.Conflicts)
	d.RecentAttempts = []supplyAttempt{}
	rows, err = tx.Query(ctx, `SELECT a.request_id,a.tenant_id,a.channel_version_id,a.sequence,a.upstream_model,a.created_at,a.delivery_state,COALESCE(f.protocol_outcome,'unknown'),COALESCE(f.supplier_usage_state,'unknown'),a.cost_status,(SELECT count(*) FROM execution_evidence e WHERE e.outer_attempt_id=a.id),(EXISTS(SELECT 1 FROM execution_evidence e JOIN execution_evidence_conflicts x ON x.evidence_id=e.id WHERE e.outer_attempt_id=a.id)),COALESCE((SELECT bool_or(jsonb_typeof(e.evidence->'downstream_request_id')='string' AND e.evidence->>'downstream_request_id' NOT IN ('','missing','unknown')) FROM execution_evidence e WHERE e.outer_attempt_id=a.id),false) FROM upstream_attempts a LEFT JOIN LATERAL (SELECT f.protocol_outcome,f.supplier_usage_state FROM finalization_records f WHERE f.tenant_id=a.tenant_id AND f.request_id=a.request_id AND f.attempt_id=a.id ORDER BY f.created_at DESC,f.id COLLATE "C" DESC LIMIT 1) f ON true WHERE a.channel_id=$1 ORDER BY a.created_at DESC,a.id COLLATE "C" DESC LIMIT 50`, id)
	if err != nil {
		s.error(c, err)
		return
	}
	for rows.Next() {
		var a supplyAttempt
		if err = rows.Scan(&a.RequestID, &a.TenantID, &a.ChannelVersion, &a.Sequence, &a.UpstreamModel, &a.CreatedAt, &a.DeliveryState, &a.ProtocolOutcome, &a.UsageStatus, &a.CostStatus, &a.EvidencePhases, &a.Conflict, &a.DownstreamIDRecorded); err != nil {
			s.error(c, err)
			return
		}
		a.DrilldownURL = "/platform/request-profit?request_id=" + url.QueryEscape(a.RequestID) + "&tenant_id=" + url.QueryEscape(a.TenantID)
		d.RecentAttempts = append(d.RecentAttempts, a)
	}
	rows.Close()
	c.JSON(200, gin.H{"data": d, "request_id": c.GetString("request_id")})
}

var _ = strings.TrimSpace
