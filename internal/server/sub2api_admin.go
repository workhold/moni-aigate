package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/adminconnector"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"golang.org/x/time/rate"
)

type sub2APIConnection struct {
	Name     string `json:"name"`
	AdminURL string `json:"admin_url"`
	endpoint provider.Endpoint
}

var sub2APIScopedKey = regexp.MustCompile(`^adm_sc_[0-9a-f]{24}_[0-9a-f]{64}$`)

func (server *Server) sub2APIConnections(target catalog.Sub2APITarget) ([]sub2APIConnection, bool) {
	return loadSub2APIConnections(server.Config.Sub2APIAdminConnectionsFile, target.ServiceURL, target.CIDRs)
}

func loadSub2APIConnections(path, serviceURL string, cidrs []string) ([]sub2APIConnection, bool) {
	connections := []sub2APIConnection{}
	config := readAdminConnectionFile(path)
	if !config.valid {
		return connections, false
	}
	seen := map[string]bool{}
	for _, entry := range config.entries {
		fields, _ := entry.(map[string]any)
		service, _ := fields["service_url"].(string)
		if service == "" || len(fields) != 4 {
			return []sub2APIConnection{}, false
		}
		if strings.TrimRight(service, "/") != serviceURL {
			continue
		}
		name, _ := fields["name"].(string)
		address, _ := fields["admin_url"].(string)
		token, _ := fields["token"].(string)
		address = strings.TrimSuffix(address, "/")
		parsed, err := url.Parse(address)
		if err != nil || parsed.Path != "" || parsed.ForceQuery || strings.ContainsAny(address, "?#") ||
			seen[name] || !provider.SafeAdminText(name, 80, config.tokens...) || !provider.SafeAdminText(address, 512, config.tokens...) ||
			!sub2APIScopedKey.MatchString(token) {
			return []sub2APIConnection{}, false
		}
		endpoint := provider.Endpoint{URL: address, APIKey: token, ChannelKind: "sub2api", Network: catalog.NetworkPolicy(address, cidrs)}
		if provider.ValidateEndpointConfig(endpoint) != nil {
			return []sub2APIConnection{}, false
		}
		connections = append(connections, sub2APIConnection{Name: name, AdminURL: address, endpoint: endpoint})
		seen[name] = true
	}
	return connections, true
}

func (server *Server) sub2APIView(ctx *gin.Context) {
	if !server.observer(ctx) {
		return
	}
	if _, valid := channelHistoryQuery(ctx, 0); !valid {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请选择有效的 Sub2API 渠道")
		return
	}
	readCtx, cancel := context.WithTimeout(ctx.Request.Context(), 5*time.Second)
	defer cancel()
	view, err := server.Catalog.Sub2APIView(readCtx, ctx.Param("id"))
	if server.channelRequestHistoryError(ctx, err) {
		return
	}
	connections, valid := server.sub2APIConnections(view.Sub2APITarget)
	server.ok(ctx, struct {
		catalog.Sub2APIView
		Connections []sub2APIConnection `json:"connections"`
		ConfigValid bool                `json:"config_valid"`
	}{view, connections, valid})
}

func (server *Server) refreshSub2API(ctx *gin.Context) {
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
	target, err := server.Catalog.Sub2APITarget(ctx.Request.Context(), ctx.Param("id"))
	if server.channelRequestHistoryError(ctx, err) {
		return
	}
	if !target.Enabled || target.VersionID != input.Version || target.ObservationID != *input.Observation {
		server.fail(ctx, http.StatusConflict, "observation_changed", "渠道或快照已变化，请重新读取")
		return
	}
	connections, _ := server.sub2APIConnections(target)
	var selected sub2APIConnection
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
	if !server.checkRate(ctx, "sub2api:"+target.ChannelID, rate.Every(10*time.Second), 4) {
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
	snapshot, err := server.Provider.ReadSub2APIAdminSnapshot(ctx.Request.Context(), selected.endpoint)
	code := ""
	switch {
	case errors.Is(err, provider.ErrSub2APIAccess):
		code = "access_denied"
	case errors.Is(err, provider.ErrSub2APIIncomplete):
		code = "incomplete"
	case err != nil:
		code = "read_failed"
	}
	finishCtx, cancel := cleanupContext()
	defer cancel()
	err = server.Catalog.RecordSub2APIObservation(finishCtx, target, sessionOf(ctx).User.ID, selected.Name, selected.AdminURL, code, snapshot)
	if err != nil {
		server.error(ctx, err)
		return
	}
	server.ok(ctx, gin.H{"error_code": code})
}

type sub2APIConnector struct {
	connectionsFile func() string
	client          func() *provider.Client
}

func (connector sub2APIConnector) Kind() string { return "sub2api" }

func (connector sub2APIConnector) Capabilities(ctx context.Context, target adminconnector.Target) (adminconnector.Capabilities, error) {
	caps := adminconnector.Capabilities{Kind: connector.Kind(), ReadSnapshot: true, BuildChangePlan: true, Write: false, Connections: []string{}}
	if !target.Enabled {
		caps.BlockedReason = "channel_disabled"
		return caps, nil
	}
	connections, valid := loadSub2APIConnections(connector.connectionsFile(), target.ServiceURL, target.CIDRs)
	if !valid {
		caps.BlockedReason = "config_invalid"
		return caps, nil
	}
	if len(connections) == 0 {
		caps.BlockedReason = "no_connection"
		return caps, nil
	}
	for _, connection := range connections {
		caps.Connections = append(caps.Connections, connection.Name)
	}
	return caps, nil
}

func (connector sub2APIConnector) ReadSnapshot(ctx context.Context, target adminconnector.Target, connection adminconnector.Connection) (adminconnector.Snapshot, error) {
	endpoint, ok := connection.Endpoint.(provider.Endpoint)
	if !ok {
		return adminconnector.Snapshot{}, errors.New("sub2api connector: invalid endpoint")
	}
	snapshot, err := connector.client().ReadSub2APIAdminSnapshot(ctx, endpoint)
	if err != nil {
		return adminconnector.Snapshot{}, err
	}
	return sub2APIResourcesToGeneric(snapshot.Resources, connection.Name, connection.AdminURL, time.Now().UTC()), nil
}

func sub2APISnapshotToGeneric(snapshot catalog.Sub2APISnapshot, connection, adminURL string) adminconnector.Snapshot {
	return sub2APIResourcesToGeneric(snapshot.Resources, connection, adminURL, snapshot.ObservedAt)
}

func sub2APIResourcesToGeneric(source []provider.Sub2APIAdminResource, connection, adminURL string, observedAt time.Time) adminconnector.Snapshot {
	resources := make([]adminconnector.Resource, 0, len(source))
	for _, resource := range source {
		fields := make([]adminconnector.Field, 0, len(resource.Fields))
		for _, field := range resource.Fields {
			fields = append(fields, adminconnector.Field{Name: field.Name, Value: field.Value})
		}
		resources = append(resources, adminconnector.Resource{Type: resource.Type, ID: resource.Type + ":" + resource.ID, Name: resource.Name, Fields: fields, Models: resource.Models})
	}
	return adminconnector.Snapshot{Kind: "sub2api", ObservedAt: observedAt, Connection: connection, AdminURL: adminURL, Resources: resources}
}
