package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

func (s *Server) offerRoutingSearch(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	q := strings.TrimSpace(params.Get("q"))
	if err != nil || len(params) > 0 && (len(params) != 1 || len(params["q"]) != 1) || !utf8.ValidString(q) || len(q) > 100 || strings.IndexFunc(params.Get("q"), unicode.IsControl) != -1 {
		s.fail(c, http.StatusBadRequest, "invalid_offer_search", "请使用模型名称或完整模型 ID 搜索")
		return
	}
	items, err := s.query(c.Request.Context(), `SELECT id, public_name FROM models
  WHERE $1='' OR id=$1 OR strpos(lower(public_name),lower($1))>0
  ORDER BY (id=$1) DESC,(public_name=$1) DESC,public_name COLLATE "C",id COLLATE "C" LIMIT 51`, q)
	if err != nil {
		s.error(c, err)
		return
	}
	s.ok(c, gin.H{"items": items[:min(50, len(items))], "more": len(items) > 50})
}

func (s *Server) offerRoutingView(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	model := c.Param("id")
	if !canonicalRequestLookupID(model) || c.Request.URL.RawQuery != "" {
		s.fail(c, http.StatusBadRequest, "invalid_offer_routing", "请提供完整模型 ID")
		return
	}
	view, err := s.Catalog.OfferRouting(c.Request.Context(), model)
	if err != nil {
		s.error(c, err)
		return
	}
	s.ok(c, view)
}

type offerReplayStep struct {
	Sequence    int                      `json:"sequence"`
	Algorithm   string                   `json:"algorithm"`
	Verdict     string                   `json:"verdict"`
	Selected    string                   `json:"selected_binding_id"`
	Sticky      string                   `json:"sticky"`
	Degradation string                   `json:"degradation"`
	Candidates  []requestLookupCandidate `json:"candidates"`
}

// ReplayRoute needs internal snapshots. Only return its verdict and the same
// bounded candidate metadata as request lookup, never the snapshots themselves.
func offerReplayVerdict(raw []byte) string {
	var decision routing.RouteDecision
	if err := json.Unmarshal(raw, &decision); err != nil {
		return "insufficient"
	}
	if decision.AlgorithmVersion == "legacy-v1" {
		return "recorded"
	}
	_, err := routing.ReplayRoute(&decision)
	if errors.Is(err, routing.ErrReplayMismatch) {
		return "mismatch"
	}
	if err != nil {
		return "insufficient"
	}
	return "matched"
}

func (s *Server) offerRoutingReplay(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	model, id, tenant := c.Param("id"), c.Param("requestID"), params.Get("tenant_id")
	revision, parseErr := strconv.ParseInt(params.Get("revision"), 10, 64)
	if err != nil || len(params) != 2 || len(params["tenant_id"]) != 1 || len(params["revision"]) != 1 ||
		!canonicalRequestLookupID(model) || !canonicalRequestLookupID(id) || !canonicalRequestLookupID(tenant) ||
		parseErr != nil || revision < 1 || strconv.FormatInt(revision, 10) != params.Get("revision") {
		s.fail(c, http.StatusBadRequest, "invalid_offer_replay", "请指定模型、客户、请求和原路由版本")
		return
	}
	rows, err := s.Pool.Query(c.Request.Context(), `SELECT d.sequence,d.algorithm_version,coalesce(d.selected_binding_id,''),
  coalesce(d.sticky,''),d.degradation,d.candidates,
  to_jsonb(d)||jsonb_build_object('draw',d.draw::text,'candidates_digest',encode(d.candidates_digest,'hex'))
  FROM request_records r LEFT JOIN route_decisions d ON d.tenant_id=r.tenant_id AND d.request_id=r.id
  WHERE r.model_id=$1 AND r.tenant_id=$2 AND r.id=$3 AND r.route_revision=$4 ORDER BY d.sequence`, model, tenant, id, revision)
	if err != nil {
		s.error(c, err)
		return
	}
	defer rows.Close()
	found := false
	steps := []offerReplayStep{}
	for rows.Next() {
		found = true
		var seq *int
		var algorithm, degradation *string
		var raw, candidates []byte
		var step offerReplayStep
		if err = rows.Scan(&seq, &algorithm, &step.Selected, &step.Sticky, &degradation, &candidates, &raw); err != nil {
			s.error(c, err)
			return
		}
		if seq == nil {
			continue
		}
		if err = json.Unmarshal(candidates, &step.Candidates); err != nil {
			s.error(c, err)
			return
		}
		step.Sequence, step.Algorithm, step.Degradation, step.Verdict = *seq, *algorithm, *degradation, offerReplayVerdict(raw)
		steps = append(steps, step)
	}
	if err = rows.Err(); err != nil {
		s.error(c, err)
		return
	}
	if !found {
		s.error(c, pgx.ErrNoRows)
		return
	}
	s.ok(c, gin.H{"id": id, "tenant_id": tenant, "model_id": model, "revision": revision, "steps": steps})
}
