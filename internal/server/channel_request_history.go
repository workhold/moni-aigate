package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

type channelRequestAttempt struct {
	ID                  string    `json:"id"`
	RequestID           string    `json:"request_id"`
	TenantID            string    `json:"tenant_id"`
	ChannelID           string    `json:"channel_id"`
	ChannelVersionID    string    `json:"channel_version_id"`
	Sequence            int       `json:"sequence"`
	ModelName           string    `json:"model_name"`
	UpstreamModel       string    `json:"upstream_model"`
	CreatedAt           time.Time `json:"created_at"`
	DeliveryState       string    `json:"delivery_state"`
	ProtocolOutcome     *string   `json:"protocol_outcome"`
	SupplierUsageStatus *string   `json:"supplier_usage_status"`
	RequestStatus       string    `json:"request_status"`
	BillingStatus       string    `json:"billing_status"`
	CostStatus          string    `json:"cost_status"`
}

func (s *Server) channelRequestVersions(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	query, ok := channelHistoryQuery(c, 1024, "cursor")
	if !ok {
		s.fail(c, http.StatusBadRequest, "invalid_request", "请选择有效的渠道")
		return
	}
	after, ok := readChannelHistoryCursor(query)
	if !ok {
		s.fail(c, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	items, err := s.Catalog.ListChannelHistoryVersions(ctx, c.Param("id"), after, false)
	if s.channelRequestHistoryError(c, err) {
		return
	}
	writeChannelHistoryPage(c, items, channelHistoryVersionCursor)
}

func validAttemptModel(model string) bool {
	return model != "" && len(model) <= 200 && utf8.ValidString(model) && !strings.ContainsFunc(model, unicode.IsControl)
}

func (s *Server) channelRequestAttempts(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	query, ok := channelHistoryQuery(c, 2048, "version_id", "from", "to", "model", "status", "cursor")
	if !ok || !channelHistoryID(query.Get("version_id")) {
		s.fail(c, http.StatusBadRequest, "invalid_request", "请选择有效的渠道版本与筛选条件")
		return
	}
	model, status := query.Get("model"), query.Get("status")
	if (query.Has("model") && !validAttemptModel(model)) ||
		(query.Has("status") && status != "failed" && status != "pending" && status != "quality_failed") {
		s.fail(c, http.StatusBadRequest, "invalid_request", "上游模型或尝试状态筛选无效")
		return
	}
	from, to, ok := channelAttemptWindow(query, time.Now().UTC())
	if !ok {
		s.fail(c, http.StatusBadRequest, "invalid_request", "请提供有效的开始与结束时间，最多查询 31 天")
		return
	}
	after, ok := readChannelHistoryCursor(query)
	if !ok || (after.ID != "" && (after.CreatedAt.Before(from) || !after.CreatedAt.Before(to))) {
		s.fail(c, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
		return
	}
	if after.ID == "" {
		after.CreatedAt = to
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var items []channelRequestAttempt
	err := s.Pool.QueryRow(ctx, channelRequestAttemptsSQL,
		c.Param("id"), query.Get("version_id"), from, to, model, status, after.CreatedAt, after.ID, catalog.ChannelHistoryPageSize+1).Scan(&items)
	if s.channelRequestHistoryError(c, err) {
		return
	}
	for index := range items {
		items[index].CreatedAt = items[index].CreatedAt.UTC()
	}
	writeChannelHistoryPage(c, items, func(item channelRequestAttempt) catalog.ChannelHistoryCursor {
		return catalog.ChannelHistoryCursor{CreatedAt: item.CreatedAt, ID: item.ID}
	})
}

func (s *Server) channelRequestHistoryError(c *gin.Context, err error) bool {
	if errors.Is(err, pgx.ErrNoRows) {
		s.fail(c, http.StatusNotFound, "channel_request_history_not_found", "没有找到该渠道或渠道版本")
	} else if err != nil {
		s.error(c, err)
	}
	return err != nil
}

var channelAttemptTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$`)

func channelAttemptWindow(query url.Values, now time.Time) (time.Time, time.Time, bool) {
	if !query.Has("from") && !query.Has("to") && !query.Has("cursor") {
		to := now.Truncate(time.Microsecond)
		return to.Add(-24 * time.Hour), to, true
	}
	from := parseChannelAttemptTime(query.Get("from"))
	to := parseChannelAttemptTime(query.Get("to"))
	if from.IsZero() || to.IsZero() || !from.Before(to) || to.Sub(from) > 31*24*time.Hour {
		return time.Time{}, time.Time{}, false
	}
	// Both bounds are compared against timestamps stored at microsecond precision.
	return ceilChannelAttemptTime(from), ceilChannelAttemptTime(to), true
}

func parseChannelAttemptTime(raw string) time.Time {
	if !channelAttemptTime.MatchString(raw) {
		return time.Time{}
	}
	instant, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || instant.Year() < 1 || instant.UTC().Year() < 1 || instant.UTC().Year() > 9999 {
		return time.Time{}
	}
	return instant.UTC()
}

func ceilChannelAttemptTime(instant time.Time) time.Time {
	micros := instant.Truncate(time.Microsecond)
	if micros.Before(instant) {
		return micros.Add(time.Microsecond)
	}
	return micros
}

// The outer row distinguishes a valid empty page from a missing channel/version.
// The attempt, request, and most recent attempt terminal use one SQL snapshot.
const channelRequestAttemptsSQL = `
SELECT coalesce(jsonb_agg(to_jsonb(page) ORDER BY page.created_at DESC,page.id COLLATE "C" DESC)
                FILTER (WHERE page.id IS NOT NULL),'[]'::jsonb)
FROM channels c
JOIN channel_versions v ON v.channel_id=c.id AND v.id=$2
LEFT JOIN LATERAL (
    SELECT a.id,a.request_id,a.tenant_id,a.channel_id,a.channel_version_id,a.sequence,
           m.public_name AS model_name,a.upstream_model,a.created_at,a.delivery_state,
           f.protocol_outcome,f.supplier_usage_state AS supplier_usage_status,
           r.status AS request_status,r.billing_status,a.cost_status
    FROM upstream_attempts a
    JOIN request_records r ON r.tenant_id=a.tenant_id AND r.id=a.request_id
    JOIN models m ON m.id=r.model_id
    ` + textAttemptLatestFinalizationJoinSQL + `
    WHERE a.channel_id=c.id AND a.channel_version_id=v.id
      AND a.created_at >= $3 AND a.created_at < $4
      AND (a.created_at,a.id COLLATE "C") < ($7,$8::text COLLATE "C")
      AND ($5='' OR a.upstream_model COLLATE "C"=$5)
      AND ($6=''
        OR ($6='failed' AND ` + attemptFailureSQL + `)
        OR ($6='quality_failed' AND ` + qualityOutcomeSQL + `='failed')
        OR ($6='pending' AND (` + attemptPendingSQL + ` OR EXISTS (
             SELECT 1 FROM (` + latestInnerCostsSQL + `) component WHERE component.basis='unknown' OR component.amount_micro IS NULL))))
    ORDER BY a.created_at DESC,a.id COLLATE "C" DESC
    LIMIT $9
) page ON true
WHERE c.id=$1
GROUP BY c.id`
