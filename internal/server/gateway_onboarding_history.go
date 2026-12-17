package server

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func (s *Server) gatewayOnboardingVersions(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	channel, _, after, ok := s.gatewayOnboardingHistoryQuery(c, false)
	if !ok {
		return
	}
	items, err := s.Catalog.ListChannelHistoryVersions(c.Request.Context(), channel, after, true)
	if s.gatewayOnboardingHistoryError(c, err) {
		return
	}
	writeChannelHistoryPage(c, items, channelHistoryVersionCursor)
}

func (s *Server) gatewayOnboardingProbes(c *gin.Context) {
	if !s.observer(c) {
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
	writeChannelHistoryPage(c, items, func(item catalog.GatewayOnboardingHistoryEntry) catalog.ChannelHistoryCursor {
		return catalog.ChannelHistoryCursor{CreatedAt: item.CreatedAt, ID: item.ID}
	})
}

func (s *Server) gatewayOnboardingHistoryQuery(c *gin.Context, needsVersion bool) (channel, version string, after catalog.ChannelHistoryCursor, ok bool) {
	channel = c.Param("id")
	const invalidMessage = "请选择有效的外部网关及渠道版本"
	fields := []string{"cursor"}
	if needsVersion {
		fields = append(fields, "version_id")
	}
	query, valid := channelHistoryQuery(c, 1024, fields...)
	if !valid {
		s.fail(c, http.StatusBadRequest, "invalid_request", invalidMessage)
		return
	}
	version = query.Get("version_id")
	if needsVersion && !channelHistoryID(version) {
		s.fail(c, http.StatusBadRequest, "invalid_request", invalidMessage)
		return
	}
	after, ok = readChannelHistoryCursor(query)
	if !ok {
		s.fail(c, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
	}
	return
}

func (s *Server) gatewayOnboardingHistoryError(c *gin.Context, err error) bool {
	if errors.Is(err, pgx.ErrNoRows) {
		s.fail(c, http.StatusNotFound, "gateway_onboarding_history_not_found", "没有找到该外部网关或渠道版本")
	} else if err != nil {
		s.error(c, err)
	}
	return err != nil
}
