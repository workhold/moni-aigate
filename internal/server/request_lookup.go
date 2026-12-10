package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var errRequestIDAmbiguous = errors.New("request ID refers to multiple persisted requests")

type requestLookup struct {
	RequestID          string                 `json:"request_id"`
	Source             string                 `json:"source"`
	TenantID           string                 `json:"tenant_id"`
	TenantName         string                 `json:"tenant_name"`
	ModelID            string                 `json:"model_id"`
	ModelName          string                 `json:"model_name"`
	Protocol           *string                `json:"protocol"`
	ExecutionKind      *string                `json:"execution_kind"`
	ProfileVersion     string                 `json:"profile_version"`
	Status             string                 `json:"status"`
	BillingStatus      string                 `json:"billing_status"`
	CreatedAt          time.Time              `json:"created_at"`
	RouteRevision      *string                `json:"route_revision"`
	ProtocolOutcome    *string                `json:"protocol_outcome"`
	TransportEndReason *string                `json:"transport_end_reason"`
	DeliveryStage      *string                `json:"delivery_stage"`
	FinalizationSource *string                `json:"finalization_source"`
	Reservation        json.RawMessage        `json:"reservation"`
	Settlement         json.RawMessage        `json:"settlement"`
	Usage              json.RawMessage        `json:"usage"`
	Attempts           []requestLookupAttempt `json:"attempts"`
	RouteDecisions     []requestLookupRoute   `json:"route_decisions"`
}

type requestLookupAttempt struct {
	ID                 string          `json:"id"`
	Sequence           int32           `json:"sequence"`
	ChannelID          *string         `json:"channel_id"`
	ChannelName        *string         `json:"channel_name"`
	ChannelVersionID   *string         `json:"channel_version_id"`
	ChannelKind        *string         `json:"channel_kind"`
	IntegrationMode    *string         `json:"integration_mode"`
	PhysicalModelID    *string         `json:"physical_model_id"`
	UpstreamModel      *string         `json:"upstream_model"`
	DeliveryState      string          `json:"delivery_state"`
	CreatedAt          time.Time       `json:"created_at"`
	ProtocolOutcome    *string         `json:"protocol_outcome"`
	TransportEndReason *string         `json:"transport_end_reason"`
	DeliveryStage      *string         `json:"delivery_stage"`
	Usage              json.RawMessage `json:"usage"`
	Cost               json.RawMessage `json:"cost"`
	CostComponents     json.RawMessage `json:"cost_components"`
}

type requestLookupRoute struct {
	ID                      string                   `json:"id"`
	AttemptID               *string                  `json:"attempt_id"`
	Sequence                int                      `json:"sequence"`
	PolicyVersionID         string                   `json:"policy_version_id"`
	SelectedBindingID       *string                  `json:"selected_binding_id"`
	SelectedPhysicalModelID *string                  `json:"selected_physical_model_id"`
	Draw                    *string                  `json:"draw"`
	Sticky                  *string                  `json:"sticky"`
	Degradation             string                   `json:"degradation"`
	AlgorithmVersion        string                   `json:"algorithm_version"`
	CreatedAt               time.Time                `json:"created_at"`
	Candidates              []requestLookupCandidate `json:"candidates"`
}

// Each candidate projects only fields used for operational route diagnosis.
// Stored policy, request shape, capability, and pricing internals stay private.
type requestLookupCandidate struct {
	BindingID        string `json:"binding_id"`
	ChannelID        string `json:"channel_id"`
	ChannelVersionID string `json:"channel_version_id"`
	PhysicalModelID  string `json:"physical_model_id"`
	UpstreamModel    string `json:"upstream_model"`
	Priority         int    `json:"priority"`
	Weight           uint64 `json:"weight"`
	QualityTier      string `json:"quality_tier"`
	FilterReason     string `json:"filter_reason"`
	Reason           string `json:"reason"`
}

func (s *Server) platformRequestLookup(c *gin.Context) {
	request := c.Param("id")
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	tenant := params.Get("tenant_id")
	if err != nil || !canonicalUUID(request) || request == uuid.Nil.String() ||
		(c.Request.URL.RawQuery != "" && (len(params) != 1 || len(params["tenant_id"]) != 1 || !canonicalUUID(tenant) || tenant == uuid.Nil.String())) {
		s.fail(c, http.StatusBadRequest, "invalid_request_lookup", "请提供规范的请求 ID 和可选客户 ID")
		return
	}
	result, err := s.readPlatformRequest(c.Request.Context(), request, tenant)
	if errors.Is(err, errRequestIDAmbiguous) {
		s.fail(c, http.StatusConflict, "request_id_ambiguous", "请求 ID 指向多条记录，请指定所属客户；同一客户的重复记录需平台核对")
		return
	}
	if err != nil {
		s.error(c, err)
		return
	}
	s.ok(c, result)
}

func (s *Server) readPlatformRequest(ctx context.Context, id, tenant string) (requestLookup, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return requestLookup{}, err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = tx.Rollback(cleanup)
	}()
	if _, err = tx.Exec(ctx, `SELECT pg_catalog.set_config('lock_timeout','3s',true),pg_catalog.set_config('statement_timeout','5s',true)`); err != nil {
		return requestLookup{}, err
	}
	type requestMatch struct{ Source, Tenant string }
	rows, err := tx.Query(ctx, `SELECT source,tenant_id FROM (
		SELECT 'text' AS source,tenant_id FROM request_records WHERE id=$1 AND ($2='' OR tenant_id=$2)
		UNION ALL
		SELECT 'media' AS source,tenant_id FROM media_requests WHERE id=$1 AND ($2='' OR tenant_id=$2)
	) matches LIMIT 2`, id, tenant)
	if err != nil {
		return requestLookup{}, err
	}
	matches, err := pgx.CollectRows(rows, pgx.RowToStructByPos[requestMatch])
	if err != nil {
		return requestLookup{}, err
	}
	if len(matches) == 0 {
		return requestLookup{}, pgx.ErrNoRows
	}
	if len(matches) != 1 {
		return requestLookup{}, errRequestIDAmbiguous
	}
	match := matches[0]
	result := requestLookup{RequestID: id, Source: match.Source, TenantID: match.Tenant, Attempts: []requestLookupAttempt{}, RouteDecisions: []requestLookupRoute{}}
	history, attempts := textRequestLookupSQL, textRequestAttemptsSQL
	if match.Source == "media" {
		history, attempts = mediaRequestLookupSQL, mediaRequestAttemptsSQL
	}
	err = tx.QueryRow(ctx, history, id, match.Tenant).Scan(&result.TenantName, &result.ModelID, &result.ModelName,
		&result.Protocol, &result.ExecutionKind, &result.ProfileVersion, &result.Status, &result.BillingStatus, &result.CreatedAt,
		&result.RouteRevision, &result.ProtocolOutcome, &result.TransportEndReason, &result.DeliveryStage, &result.FinalizationSource,
		&result.Reservation, &result.Settlement, &result.Usage)
	if err != nil {
		return requestLookup{}, err
	}
	result.CreatedAt = result.CreatedAt.UTC()
	rows, err = tx.Query(ctx, attempts, id, match.Tenant)
	if err != nil {
		return requestLookup{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var attempt requestLookupAttempt
		if err = rows.Scan(&attempt.ID, &attempt.Sequence, &attempt.ChannelID, &attempt.ChannelName, &attempt.ChannelVersionID,
			&attempt.ChannelKind, &attempt.IntegrationMode, &attempt.PhysicalModelID, &attempt.UpstreamModel, &attempt.DeliveryState,
			&attempt.CreatedAt, &attempt.ProtocolOutcome, &attempt.TransportEndReason, &attempt.DeliveryStage, &attempt.Usage, &attempt.Cost, &attempt.CostComponents); err != nil {
			return requestLookup{}, err
		}
		attempt.CreatedAt = attempt.CreatedAt.UTC()
		result.Attempts = append(result.Attempts, attempt)
	}
	if err = rows.Err(); err != nil {
		return requestLookup{}, err
	}
	if match.Source == "text" {
		result.RouteDecisions, err = readLookupRouteDecisions(ctx, tx, id, match.Tenant)
		if err != nil {
			return requestLookup{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return requestLookup{}, err
	}
	return result, nil
}

func readLookupRouteDecisions(ctx context.Context, tx pgx.Tx, id, tenant string) ([]requestLookupRoute, error) {
	rows, err := tx.Query(ctx, `SELECT id,attempt_id,sequence,policy_version_id,selected_binding_id,selected_physical_model_id,
		draw::text,sticky,degradation,algorithm_version,created_at,candidates FROM route_decisions
		WHERE request_id=$1 AND tenant_id=$2 ORDER BY sequence`, id, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []requestLookupRoute{}
	for rows.Next() {
		var route requestLookupRoute
		route.Candidates = []requestLookupCandidate{}
		if err = rows.Scan(&route.ID, &route.AttemptID, &route.Sequence, &route.PolicyVersionID, &route.SelectedBindingID,
			&route.SelectedPhysicalModelID, &route.Draw, &route.Sticky, &route.Degradation, &route.AlgorithmVersion, &route.CreatedAt, &route.Candidates); err != nil {
			return nil, err
		}
		route.CreatedAt = route.CreatedAt.UTC()
		result = append(result, route)
	}
	return result, rows.Err()
}
