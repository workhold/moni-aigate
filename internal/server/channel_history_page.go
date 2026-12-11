package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func channelHistoryID(value string) bool {
	return canonicalUUID(value) && value != uuid.Nil.String()
}

func channelHistoryQuery(c *gin.Context, maxBytes int, fields ...string) (url.Values, bool) {
	if !channelHistoryID(c.Param("id")) || len(c.Request.URL.RawQuery) > maxBytes {
		return nil, false
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		return nil, false
	}
	for key, values := range query {
		if len(values) != 1 || !slices.Contains(fields, key) {
			return nil, false
		}
	}
	return query, true
}

func readChannelHistoryCursor(query url.Values) (catalog.ChannelHistoryCursor, bool) {
	var after catalog.ChannelHistoryCursor
	if !query.Has("cursor") {
		return after, true
	}
	raw := query.Get("cursor")
	if len(raw) > 512 {
		return after, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	valid := err == nil && base64.RawURLEncoding.EncodeToString(decoded) == raw &&
		decodeCanonicalJSON(bytes.NewReader(decoded), &after, 384, "t", "id") &&
		!after.CreatedAt.IsZero() && after.CreatedAt.Year() >= 1 && after.CreatedAt.Year() <= 9999 &&
		after.CreatedAt.Nanosecond()%int(time.Microsecond) == 0 && channelHistoryID(after.ID)
	return after, valid
}

func channelHistoryVersionCursor(item catalog.ChannelHistoryVersion) catalog.ChannelHistoryCursor {
	return catalog.ChannelHistoryCursor{CreatedAt: item.CreatedAt, ID: item.ID}
}

func writeChannelHistoryPage[Item any](c *gin.Context, items []Item, position func(Item) catalog.ChannelHistoryCursor) {
	next := ""
	if len(items) > catalog.ChannelHistoryPageSize {
		items = items[:catalog.ChannelHistoryPageSize]
		last := position(items[len(items)-1])
		raw, _ := json.Marshal(last)
		next = base64.RawURLEncoding.EncodeToString(raw)
	}
	c.JSON(http.StatusOK, gin.H{"data": items, "request_id": c.GetString("request_id"), "next_cursor": next})
}
