package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

// RecoverAdminOperations locks non-terminal downstream writes as unknown
// before the server becomes ready. A local prepared row never proves that
// nothing was sent, so recovery never treats it as not_sent.
func (server *Server) RecoverAdminOperations(ctx context.Context) error {
	if server.Pool == nil {
		return nil
	}
	_, err := server.Catalog.RecoverAdminOperations(ctx)
	return err
}

// prepareAdminOperation records downstream-write intent before any I/O. This
// slice stops at prepared: there is no dispatch endpoint yet.
func (server *Server) prepareAdminOperation(ctx *gin.Context) {
	if !server.admin(ctx) {
		return
	}
	var input struct {
		Kind           string          `json:"kind"`
		ResourceType   string          `json:"resource_type"`
		ResourceID     string          `json:"resource_id"`
		BaselineDigest string          `json:"baseline_digest"`
		Desired        json.RawMessage `json:"desired"`
		Digest         string          `json:"digest"`
	}
	if !decodeAdminOperationIntent(ctx.Request.Body, &input) {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请确认下游资源与期望配置")
		return
	}
	operation, err := server.Catalog.PrepareAdminOperation(ctx.Request.Context(), sessionOf(ctx).User.ID, catalog.PrepareAdminOperationInput{
		Kind: input.Kind, ResourceType: input.ResourceType, ResourceID: input.ResourceID,
		BaselineDigest: input.BaselineDigest, Desired: input.Desired,
	}, input.Digest)
	if errors.Is(err, catalog.ErrAdminOperationConflict) {
		server.fail(ctx, http.StatusConflict, "operation_conflict", "该资源已有未终结的操作，请先核查原操作")
		return
	}
	if errors.Is(err, catalog.ErrInvalid) {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请确认下游资源与期望配置")
		return
	}
	if err != nil {
		server.error(ctx, err)
		return
	}
	server.ok(ctx, operation)
}

// decodeAdminOperationIntent validates the envelope strictly and keeps the
// gateway-specific desired payload as raw JSON. The generic canonical decoder
// applies the top-level allowlist to nested objects too, which would reject
// every legitimate desired body. CanonicalAdminOperation remains the single
// authority over desired's shape and produces the digest the caller echoes.
func decodeAdminOperationIntent(body io.Reader, out *struct {
	Kind           string          `json:"kind"`
	ResourceType   string          `json:"resource_type"`
	ResourceID     string          `json:"resource_id"`
	BaselineDigest string          `json:"baseline_digest"`
	Desired        json.RawMessage `json:"desired"`
	Digest         string          `json:"digest"`
}) bool {
	const maxBytes = 128 << 10
	raw, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil || len(raw) > maxBytes || !utf8.Valid(raw) {
		return false
	}
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&fields) != nil || len(fields) != 6 {
		return false
	}
	for _, name := range []string{"kind", "resource_type", "resource_id", "baseline_digest", "desired", "digest"} {
		if _, exists := fields[name]; !exists {
			return false
		}
	}
	if json.Unmarshal(fields["desired"], &out.Desired) != nil || len(out.Desired) == 0 {
		return false
	}
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(out) == nil
}

func (server *Server) adminOperationDetail(ctx *gin.Context) {
	if !server.observer(ctx) {
		return
	}
	operation, events, err := server.Catalog.AdminOperation(ctx.Request.Context(), ctx.Param("operationID"))
	if errors.Is(err, catalog.ErrAdminOperationNotFound) {
		server.fail(ctx, http.StatusNotFound, "operation_not_found", "没有找到该管理操作")
		return
	}
	if err != nil {
		server.error(ctx, err)
		return
	}
	server.ok(ctx, gin.H{"operation": operation, "events": events})
}

func (server *Server) adminOperationList(ctx *gin.Context) {
	if !server.observer(ctx) {
		return
	}
	state := ctx.Query("state")
	if state != "" {
		switch catalog.AdminOperationState(state) {
		case catalog.AdminOperationPrepared, catalog.AdminOperationDispatching, catalog.AdminOperationSubmitted,
			catalog.AdminOperationApplied, catalog.AdminOperationRejected, catalog.AdminOperationPartialNeedsReview,
			catalog.AdminOperationUnknown:
		default:
			server.fail(ctx, http.StatusBadRequest, "invalid_request", "请选择有效的操作状态")
			return
		}
	}
	limit := 50
	if raw := ctx.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			server.fail(ctx, http.StatusBadRequest, "invalid_request", "分页参数无效")
			return
		}
		limit = parsed
	}
	rows, err := server.Pool.Query(ctx.Request.Context(), `SELECT id,kind,resource_type,resource_id,baseline_digest,desired,actor,state,created_at,updated_at
        FROM admin_operations WHERE ($1='' OR state=$1::text) ORDER BY created_at DESC,id DESC LIMIT $2`, state, limit)
	if err != nil {
		server.error(ctx, err)
		return
	}
	defer rows.Close()
	operations := []catalog.AdminOperation{}
	for rows.Next() {
		var operation catalog.AdminOperation
		if err = rows.Scan(&operation.ID, &operation.Kind, &operation.ResourceType, &operation.ResourceID, &operation.BaselineDigest,
			&operation.Desired, &operation.Actor, &operation.State, &operation.CreatedAt, &operation.UpdatedAt); err != nil {
			server.error(ctx, err)
			return
		}
		operations = append(operations, operation)
	}
	if err = rows.Err(); err != nil {
		server.error(ctx, err)
		return
	}
	server.ok(ctx, operations)
}

// reconcileAdminOperation records an evidence-backed resolution of unknown.
// It never re-dispatches and never allocates a new operation ID.
func (server *Server) reconcileAdminOperation(ctx *gin.Context) {
	if !server.admin(ctx) {
		return
	}
	var input struct {
		ToState        string `json:"to_state"`
		Reason         string `json:"reason"`
		ReadbackDigest string `json:"readback_digest"`
	}
	if !decodeCanonicalJSON(ctx.Request.Body, &input, 4096, "to_state", "reason", "readback_digest") || input.Reason == "" {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请确认核查结论与依据")
		return
	}
	operation, _, err := server.Catalog.AdminOperation(ctx.Request.Context(), ctx.Param("operationID"))
	if errors.Is(err, catalog.ErrAdminOperationNotFound) {
		server.fail(ctx, http.StatusNotFound, "operation_not_found", "没有找到该管理操作")
		return
	}
	if err != nil {
		server.error(ctx, err)
		return
	}
	if operation.State != catalog.AdminOperationUnknown {
		server.fail(ctx, http.StatusConflict, "operation_not_unknown", "只有结果未知的操作需要核查")
		return
	}
	resolved, err := server.Catalog.TransitionAdminOperation(ctx.Request.Context(), sessionOf(ctx).User.ID, operation.ID,
		catalog.AdminOperationUnknown, catalog.AdminOperationState(input.ToState), input.Reason, input.ReadbackDigest)
	if errors.Is(err, catalog.ErrAdminOperationTransition) {
		server.fail(ctx, http.StatusUnprocessableEntity, "transition_rejected", "该核查结论缺少必要依据")
		return
	}
	if err != nil {
		server.error(ctx, err)
		return
	}
	server.ok(ctx, resolved)
}
