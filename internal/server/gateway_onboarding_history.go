package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func (s *Server) gatewayOnboardingVersions(c *gin.Context) {
	if !s.admin(c) {
		return
	}
	channel, _, after, ok := s.gatewayOnboardingHistoryQuery(c, false)
	if !ok {
		return
	}
	items, err := s.Catalog.ListGatewayOnboardingVersions(c.Request.Context(), channel, after)
	if s.gatewayOnboardingHistoryError(c, err) {
		return
	}
	writeGatewayOnboardingHistoryPage(c, items, func(item catalog.GatewayOnboardingVersion) catalog.GatewayOnboardingHistoryCursor {
		return catalog.GatewayOnboardingHistoryCursor{CreatedAt: item.CreatedAt, ID: item.ID}
	})
}

func (s *Server) gatewayOnboardingProbes(c *gin.Context) {
	if !s.admin(c) {
		return
	}
	channel, version, after, ok := s.gatewayOnboardingHistoryQuery(c, true)
	if !ok {
		return
	}
	items, err := s.Catalog.ListGatewayOnboardingProbes(c.Request.Context(), channel, version, after)
	if s.gatewayOnboardingHistoryError(c, err) {
		return
	}
	writeGatewayOnboardingHistoryPage(c, items, func(item catalog.GatewayOnboardingHistoryEntry) catalog.GatewayOnboardingHistoryCursor {
		return catalog.GatewayOnboardingHistoryCursor{CreatedAt: item.CreatedAt, ID: item.ID}
	})
}

func (s *Server) gatewayOnboardingHistoryQuery(c *gin.Context, needsVersion bool) (channel, version string, after catalog.GatewayOnboardingHistoryCursor, ok bool) {
	channel = c.Param("id")
	const invalidMessage = "请选择有效的外部网关及渠道版本"
	if !gatewayOnboardingHistoryID(channel) || len(c.Request.URL.RawQuery) > 1024 {
		s.fail(c, http.StatusBadRequest, "invalid_request", invalidMessage)
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		s.fail(c, http.StatusBadRequest, "invalid_request", invalidMessage)
		return
	}
	for key, values := range query {
		if len(values) != 1 || (key != "cursor" && !(needsVersion && key == "version_id")) {
			s.fail(c, http.StatusBadRequest, "invalid_request", invalidMessage)
			return
		}
	}
	version = query.Get("version_id")
	if needsVersion && !gatewayOnboardingHistoryID(version) {
		s.fail(c, http.StatusBadRequest, "invalid_request", invalidMessage)
		return
	}
	if query.Has("cursor") {
		raw := query.Get("cursor")
		decoded, decodeErr := base64.RawURLEncoding.Strict().DecodeString(raw)
		if decodeErr != nil || base64.RawURLEncoding.EncodeToString(decoded) != raw ||
			!decodeCanonicalJSON(bytes.NewReader(decoded), &after, 384, "t", "id") ||
			after.CreatedAt.IsZero() || after.CreatedAt.Year() < 1 || after.CreatedAt.Year() > 9999 ||
			after.CreatedAt.Nanosecond()%int(time.Microsecond) != 0 || !gatewayOnboardingHistoryID(after.ID) {
			s.fail(c, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
			return
		}
	}
	return channel, version, after, true
}

func gatewayOnboardingHistoryID(value string) bool {
	return canonicalUUID(value) && value != uuid.Nil.String()
}

func (s *Server) gatewayOnboardingHistoryError(c *gin.Context, err error) bool {
	if errors.Is(err, pgx.ErrNoRows) {
		s.fail(c, http.StatusNotFound, "gateway_onboarding_history_not_found", "没有找到该外部网关或渠道版本")
	} else if err != nil {
		s.error(c, err)
	}
	return err != nil
}

func writeGatewayOnboardingHistoryPage[T any](c *gin.Context, items []T, position func(T) catalog.GatewayOnboardingHistoryCursor) {
	next := ""
	if len(items) > catalog.GatewayOnboardingHistoryPageSize {
		items = items[:catalog.GatewayOnboardingHistoryPageSize]
		last := position(items[len(items)-1])
		raw, _ := json.Marshal(last)
		next = base64.RawURLEncoding.EncodeToString(raw)
	}
	c.JSON(http.StatusOK, gin.H{"data": items, "request_id": c.GetString("request_id"), "next_cursor": next})
}
