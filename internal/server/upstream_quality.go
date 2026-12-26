package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
)

type qualityFilter struct {
	window  string
	minutes int64
	end     *time.Time
	channel string
	version string
	kind    string
	model   string
}

func parseQualityFilter(raw string) (qualityFilter, bool) {
	filter := qualityFilter{window: "24h"}
	if len(raw) > 2048 {
		return filter, false
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return filter, false
	}
	for key, parameters := range values {
		if len(parameters) != 1 || parameters[0] == "" {
			return filter, false
		}
		value := parameters[0]
		switch key {
		case "window":
			filter.window = value
		case "to":
			end := parseChannelAttemptTime(value)
			if end.IsZero() || end.Nanosecond()%int(time.Microsecond) != 0 || end.Year() < 2 {
				return filter, false
			}
			filter.end = &end
		case "channel_id":
			if !channelHistoryID(value) {
				return filter, false
			}
			filter.channel = value
		case "version_id":
			if !channelHistoryID(value) {
				return filter, false
			}
			filter.version = value
		case "channel_kind":
			switch value {
			case "direct", "new_api", "sub2api", "openai_compatible_gateway", "litellm":
				filter.kind = value
			default:
				return filter, false
			}
		case "model":
			if !validAttemptModel(value) {
				return filter, false
			}
			filter.model = value
		default:
			return filter, false
		}
	}
	// Alert windows are available only for persisted upstream attempts.
	switch filter.window {
	case "5m":
		filter.minutes = 5
	case "10m":
		filter.minutes = 10
	default:
		filter.minutes = impactWindows[filter.window].minutes
	}
	return filter, filter.minutes > 0
}

type qualityReading struct {
	Window     string            `json:"window"`
	ObservedAt time.Time         `json:"observed_at"`
	From       time.Time         `json:"from"`
	To         time.Time         `json:"to"`
	Summary    json.RawMessage   `json:"summary"`
	Channels   []json.RawMessage `json:"channels"`
	Models     []json.RawMessage `json:"models"`
}

const qualityRankLimit = 1000

func (s *Server) gatewayUpstreamQuality(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	filter, ok := parseQualityFilter(c.Request.URL.RawQuery)
	if !ok {
		s.fail(c, http.StatusBadRequest, "invalid_request", "请检查上游质量筛选条件")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	reading := qualityReading{Window: filter.window}
	err := s.Pool.QueryRow(ctx, upstreamQualitySQL, filter.end, filter.minutes,
		filter.channel, filter.kind, filter.model, filter.version, qualityRankLimit+1).
		Scan(&reading.ObservedAt, &reading.To, &reading.Summary, &reading.Channels, &reading.Models)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			s.fail(c, http.StatusServiceUnavailable, "quality_timeout", "上游质量读取超时，请缩短时间窗口")
		} else {
			s.error(c, err)
		}
		return
	}
	if len(reading.Channels) > qualityRankLimit || len(reading.Models) > qualityRankLimit {
		s.fail(c, http.StatusUnprocessableEntity, "quality_scope_too_large", "排行超过 1000 行，请选择渠道、模型或缩短时间窗口")
		return
	}
	reading.ObservedAt = reading.ObservedAt.UTC()
	reading.To = reading.To.UTC()
	reading.From = reading.To.Add(-time.Duration(filter.minutes) * time.Minute)
	s.ok(c, reading)
}
