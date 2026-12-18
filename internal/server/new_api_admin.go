package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/strictjson"
	"golang.org/x/time/rate"
)

type newAPIConnection struct {
	Name     string `json:"name"`
	AdminURL string `json:"admin_url"`
	endpoint provider.Endpoint
}

var scopedNewAPIToken = regexp.MustCompile(`^nap_[A-Za-z0-9_-]{43}$`)

func (server *Server) newAPIConnections(target catalog.NewAPITarget) ([]newAPIConnection, bool) {
	return loadNewAPIConnections(server.Config.NewAPIAdminConnectionsFile, target.ServiceURL, target.CIDRs)
}

func loadNewAPIConnections(path, serviceURL string, cidrs []string) ([]newAPIConnection, bool) {
	connections := []newAPIConnection{}
	if path == "" {
		return connections, true
	}
	file, err := os.Open(path)
	if err != nil {
		return connections, false
	}
	defer file.Close()
	const maxSize = 256 << 10
	body, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return connections, false
	}
	value, err := strictjson.Parse(body, maxSize)
	entries, ok := value.([]any)
	if err != nil || !ok || len(entries) > 256 {
		return connections, false
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		fields, _ := entry.(map[string]any)
		service, _ := fields["service_url"].(string)
		if service == "" || len(fields) != 4 {
			return []newAPIConnection{}, false
		}
		if strings.TrimRight(service, "/") != serviceURL {
			continue
		}
		name, _ := fields["name"].(string)
		address, _ := fields["admin_url"].(string)
		token, _ := fields["token"].(string)
		address = strings.TrimSuffix(address, "/")
		parsed, err := url.Parse(address)
		if err != nil || parsed.Path != "" || parsed.ForceQuery || strings.ContainsAny(address, "?#") || len(address) > 512 ||
			strings.TrimSpace(name) == "" || len(name) > 80 || seen[name] || strings.ContainsFunc(name, unicode.IsControl) ||
			!scopedNewAPIToken.MatchString(token) || strings.Contains(name, token) || strings.Contains(address, token) {
			return []newAPIConnection{}, false
		}
		endpoint := provider.Endpoint{URL: address, APIKey: token, Network: catalog.NetworkPolicy(address, cidrs)}
		if provider.ValidateEndpointConfig(endpoint) != nil {
			return []newAPIConnection{}, false
		}
		connections = append(connections, newAPIConnection{name, address, endpoint})
		seen[name] = true
	}
	return connections, true
}

func (server *Server) newAPIView(ctx *gin.Context) {
	if !server.observer(ctx) {
		return
	}
	if _, valid := channelHistoryQuery(ctx, 0); !valid {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请选择有效的 New API 渠道")
		return
	}
	readCtx, cancel := context.WithTimeout(ctx.Request.Context(), 5*time.Second)
	defer cancel()
	view, err := server.Catalog.NewAPIView(readCtx, ctx.Param("id"))
	if server.channelRequestHistoryError(ctx, err) {
		return
	}
	connections, valid := server.newAPIConnections(view.NewAPITarget)
	server.ok(ctx, struct {
		catalog.NewAPIView
		Connections []newAPIConnection `json:"connections"`
		ConfigValid bool               `json:"config_valid"`
	}{view, connections, valid})
}

func (server *Server) refreshNewAPI(ctx *gin.Context) {
	if !server.admin(ctx) {
		return
	}
	var input struct {
		Version     string  `json:"expected_version"`
		Observation *string `json:"expected_observation"`
		Connection  string  `json:"connection"`
	}
	_, valid := channelHistoryQuery(ctx, 0)
	if !valid || !decodeCanonicalJSON(ctx.Request.Body, &input, 1024, "expected_version", "expected_observation", "connection") ||
		!channelHistoryID(input.Version) || input.Observation == nil || *input.Observation != "" && !channelHistoryID(*input.Observation) || input.Connection == "" {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请确认管理连接和渠道版本")
		return
	}
	target, err := server.Catalog.NewAPITarget(ctx.Request.Context(), ctx.Param("id"))
	if server.channelRequestHistoryError(ctx, err) {
		return
	}
	if !target.Enabled || target.VersionID != input.Version || target.ObservationID != *input.Observation {
		server.fail(ctx, http.StatusConflict, "observation_changed", "渠道或快照已变化，请重新读取")
		return
	}
	connections, _ := server.newAPIConnections(target)
	var selected newAPIConnection
	for _, connection := range connections {
		if connection.Name == input.Connection {
			selected = connection
			break
		}
	}
	if selected.Name == "" {
		server.fail(ctx, http.StatusConflict, "connection_unavailable", "管理连接已失效，请检查服务端配置")
		return
	}
	if !server.checkRate(ctx, "new-api:"+target.ChannelID, rate.Every(10*time.Second), 4) {
		return
	}
	if !server.acquireProbe() {
		server.fail(ctx, http.StatusTooManyRequests, "capacity_limited", "平台读取并发已满，请稍后重试")
		return
	}
	defer server.releaseProbe()
	if server.guardContext(ctx.Request.Context()) != nil {
		server.fail(ctx, http.StatusServiceUnavailable, "unavailable", "当前无法刷新管理连接")
		return
	}
	channels, err := server.Provider.ReadNewAPIChannels(ctx.Request.Context(), selected.endpoint)
	code := ""
	switch {
	case errors.Is(err, provider.ErrNewAPIAccess):
		code = "access_denied"
	case errors.Is(err, provider.ErrNewAPIIncomplete):
		code = "incomplete"
	case err != nil:
		code = "read_failed"
	}
	finishCtx, cancel := cleanupContext()
	defer cancel()
	err = server.Catalog.RecordNewAPIObservation(finishCtx, target, sessionOf(ctx).User.ID, selected.Name, selected.AdminURL, code, channels)
	if err != nil {
		server.error(ctx, err)
		return
	}
	server.ok(ctx, gin.H{"error_code": code})
}
