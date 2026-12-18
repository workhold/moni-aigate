package server

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/adminconnector"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

// newAPIConnector adapts the existing New API management read to the generic
// read-only contract. It reuses the production pagination, redaction and
// network policy instead of introducing a second HTTP path.
type newAPIConnector struct {
	connectionsFile func() string
	client          func() *provider.Client
}

func (connector newAPIConnector) Kind() string { return "new_api" }

func (connector newAPIConnector) Capabilities(ctx context.Context, target adminconnector.Target) (adminconnector.Capabilities, error) {
	capabilities := adminconnector.Capabilities{
		Kind:            connector.Kind(),
		ReadSnapshot:    true,
		BuildChangePlan: true,
		Write:           false,
	}
	if !target.Enabled {
		capabilities.BlockedReason = "channel_disabled"
		return capabilities, nil
	}
	connections, valid := loadNewAPIConnections(connector.connectionsFile(), target.ServiceURL, target.CIDRs)
	if !valid {
		capabilities.BlockedReason = "config_invalid"
		return capabilities, nil
	}
	if len(connections) == 0 {
		capabilities.BlockedReason = "no_connection"
		return capabilities, nil
	}
	names := make([]string, 0, len(connections))
	for _, connection := range connections {
		names = append(names, connection.Name)
	}
	sort.Strings(names)
	capabilities.Connections = names
	return capabilities, nil
}

func (connector newAPIConnector) ReadSnapshot(ctx context.Context, target adminconnector.Target, connection adminconnector.Connection) (adminconnector.Snapshot, error) {
	snapshot := adminconnector.Snapshot{Kind: connector.Kind(), Connection: connection.Name, AdminURL: connection.AdminURL, Resources: []adminconnector.Resource{}}
	endpoint, ok := connection.Endpoint.(provider.Endpoint)
	if !ok {
		return snapshot, errors.New("new api connector: invalid endpoint")
	}
	channels, err := connector.client().ReadNewAPIChannels(ctx, endpoint)
	if err != nil {
		return adminconnector.Snapshot{}, err
	}
	for _, channel := range channels {
		snapshot.Resources = append(snapshot.Resources, adminconnector.Resource{
			ID:     channel.ID,
			Name:   channel.Name,
			Models: append([]string{}, channel.Models...),
			Fields: []adminconnector.Field{
				{Name: "status", Value: newAPIStatus(channel.Status)},
				{Name: "priority", Value: channel.Priority},
				{Name: "weight", Value: channel.Weight},
				{Name: "mapping", Value: newAPIMapping(channel.Mapping)},
			},
		})
	}
	sort.Slice(snapshot.Resources, func(i, j int) bool { return snapshot.Resources[i].ID < snapshot.Resources[j].ID })
	snapshot.ObservedAt = time.Now().UTC()
	return snapshot, nil
}

func adminconnectorTarget(target catalog.ChannelAdminTarget) adminconnector.Target {
	return adminconnector.Target{ChannelID: target.ChannelID, VersionID: target.VersionID, Enabled: target.Enabled, ServiceURL: target.ServiceURL, CIDRs: target.CIDRs}
}

func newAPIStatus(status int) string {
	switch status {
	case 1:
		return "enabled"
	case 2:
		return "manually_disabled"
	default:
		return "auto_disabled"
	}
}

func newAPIMapping(mapping map[string]string) string {
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+mapping[key])
	}
	return strings.Join(pairs, ";")
}

// adminConnectorView is the generic read surface. It reuses each adapter's
// persisted observations and never issues a downstream request.
func (server *Server) adminConnectorView(ctx *gin.Context) {
	if !server.observer(ctx) {
		return
	}
	if _, valid := channelHistoryQuery(ctx, 0); !valid {
		server.fail(ctx, http.StatusBadRequest, "invalid_request", "请选择有效的渠道")
		return
	}
	target, err := server.Catalog.ChannelAdminTarget(ctx.Request.Context(), ctx.Param("id"))
	if errors.Is(err, catalog.ErrChannelAdminTarget) {
		server.fail(ctx, http.StatusNotFound, "channel_admin_target_not_found", "没有找到该外部渠道或渠道版本")
		return
	}
	if err != nil {
		server.error(ctx, err)
		return
	}
	connector, err := server.AdminConnectors.Lookup(target.Kind)
	if errors.Is(err, adminconnector.ErrUnsupportedKind) {
		server.fail(ctx, http.StatusUnprocessableEntity, "unsupported_kind", "该渠道类型没有管理连接器")
		return
	}
	if err != nil {
		server.error(ctx, err)
		return
	}
	capabilities, err := connector.Capabilities(ctx.Request.Context(), adminconnectorTarget(target))
	if err != nil {
		server.error(ctx, err)
		return
	}
	view := adminConnectorResponse{Capabilities: capabilities}
	if target.Kind == "new_api" {
		newAPI, err := server.Catalog.NewAPIView(ctx.Request.Context(), ctx.Param("id"))
		if server.channelRequestHistoryError(ctx, err) {
			return
		}
		view.ObservedAt = newAPI.LastAttempt
		view.ErrorCode = newAPI.ErrorCode
		if newAPI.Current != nil {
			current := newAPISnapshotToGeneric(*newAPI.Current)
			view.Current = &current
			if newAPI.Previous != nil {
				previous := newAPISnapshotToGeneric(*newAPI.Previous)
				view.Previous = &previous
				plan, planErr := adminconnector.BuildChangePlan(previous, current)
				if planErr != nil {
					server.error(ctx, planErr)
					return
				}
				view.ChangePlan = &plan
			}
		}
	}
	server.ok(ctx, view)
}

type adminConnectorResponse struct {
	Capabilities adminconnector.Capabilities `json:"capabilities"`
	ObservedAt   *time.Time                  `json:"observed_at"`
	ErrorCode    string                      `json:"error_code"`
	Current      *adminconnector.Snapshot    `json:"current"`
	Previous     *adminconnector.Snapshot    `json:"previous"`
	ChangePlan   *adminconnector.ChangePlan  `json:"change_plan"`
}

func newAPISnapshotToGeneric(snapshot catalog.NewAPISnapshot) adminconnector.Snapshot {
	generic := adminconnector.Snapshot{
		Kind: "new_api", ObservedAt: snapshot.ObservedAt, Connection: snapshot.Connection,
		AdminURL: snapshot.AdminURL, Resources: []adminconnector.Resource{},
	}
	for _, channel := range snapshot.Channels {
		generic.Resources = append(generic.Resources, adminconnector.Resource{
			ID: channel.ID, Name: channel.Name, Models: append([]string{}, channel.Models...),
			Fields: []adminconnector.Field{
				{Name: "status", Value: newAPIStatus(channel.Status)},
				{Name: "priority", Value: channel.Priority},
				{Name: "weight", Value: channel.Weight},
				{Name: "mapping", Value: newAPIMapping(channel.Mapping)},
			},
		})
	}
	sort.Slice(generic.Resources, func(i, j int) bool { return generic.Resources[i].ID < generic.Resources[j].ID })
	return generic
}
