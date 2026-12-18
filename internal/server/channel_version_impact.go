package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func (server *Server) channelVersionImpact(ctx *gin.Context) {
	if !server.observer(ctx) {
		return
	}
	query, valid := channelHistoryQuery(ctx, 1024, "version_id", "current_version_id", "cursor")
	for field := range query {
		if !channelHistoryID(query.Get(field)) {
			valid = false
		}
	}
	if !valid || query.Has("cursor") && !query.Has("current_version_id") {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请选择有效的渠道版本和分页位置")
		return
	}
	readCtx, cancel := context.WithTimeout(ctx.Request.Context(), 5*time.Second)
	defer cancel()
	impact, err := server.Catalog.ChannelVersionImpact(readCtx, ctx.Param("id"), query.Get("version_id"), query.Get("current_version_id"), query.Get("cursor"))
	if errors.Is(err, catalog.ErrConflict) {
		server.fail(ctx, http.StatusConflict, "channel_version_changed", "渠道当前版本已变化，请刷新对比")
		return
	}
	if errors.Is(err, catalog.ErrInvalid) {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请选择该渠道的历史版本")
		return
	}
	if server.channelRequestHistoryError(ctx, err) {
		return
	}
	next := ""
	if len(impact.Bindings) > catalog.ChannelHistoryPageSize {
		impact.Bindings = impact.Bindings[:catalog.ChannelHistoryPageSize]
		next = impact.Bindings[len(impact.Bindings)-1].ID
	}
	ctx.JSON(http.StatusOK, gin.H{"data": impact, "request_id": ctx.GetString("request_id"), "next_cursor": next})
}
