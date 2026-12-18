package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"golang.org/x/time/rate"
)

const gatewayOnboardingOutputTokens = 16
const gatewayOnboardingMaxEvents = 128
const gatewayOnboardingMaxDuration = 30 * time.Second

func normalizeGatewayOnboardingProbeInput(channel string, input *catalog.GatewayOnboardingProbeInput) bool {
	if input.OutputLimitField == "" {
		input.OutputLimitField = "max_tokens"
	}
	return canonicalUUID(channel) && canonicalUUID(input.ExpectedVersion) && canonicalUUID(input.DiscoveryID) &&
		provider.ValidDiscoveredModelID(input.UpstreamModel) &&
		(input.OutputLimitField == "max_tokens" || input.OutputLimitField == "max_completion_tokens")
}

func (s *Server) readGatewayOnboardingProbe(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	const invalidMessage = "请选择同一渠道版本发现的模型"
	if len(c.Request.URL.RawQuery) > 1024 {
		s.fail(c, 400, "invalid_request", invalidMessage)
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		s.fail(c, 400, "invalid_request", invalidMessage)
		return
	}
	for key, values := range query {
		if len(values) != 1 || (key != "expected_version" && key != "discovery_id" && key != "upstream_model" && key != "output_limit_field") {
			s.fail(c, 400, "invalid_request", invalidMessage)
			return
		}
	}
	input := catalog.GatewayOnboardingProbeInput{
		ExpectedVersion: query.Get("expected_version"), DiscoveryID: query.Get("discovery_id"),
		UpstreamModel: query.Get("upstream_model"), OutputLimitField: query.Get("output_limit_field"),
	}
	channel := c.Param("id")
	if !normalizeGatewayOnboardingProbeInput(channel, &input) {
		s.fail(c, 400, "invalid_request", invalidMessage)
		return
	}
	result, err := s.Catalog.ReadGatewayOnboardingProbe(c.Request.Context(), channel, input)
	if errors.Is(err, pgx.ErrNoRows) {
		s.fail(c, 404, "gateway_onboarding_probe_not_found", "没有找到该试调记录")
		return
	}
	if err != nil {
		s.error(c, err)
		return
	}
	s.ok(c, result)
}

func (s *Server) gatewayOnboardingProbe(c *gin.Context) {
	if !s.admin(c) {
		return
	}
	if !s.Config.GatewayOnboardingProbeEnabled {
		s.fail(c, 403, "gateway_onboarding_probe_disabled", "此部署未开放网关接入试调")
		return
	}
	channel := c.Param("id")
	var input catalog.GatewayOnboardingProbeInput
	if !decodeCanonicalJSON(c.Request.Body, &input, 1024, "expected_version", "discovery_id", "upstream_model", "output_limit_field") ||
		!normalizeGatewayOnboardingProbeInput(channel, &input) {
		s.fail(c, 400, "invalid_request", "请选择同一渠道版本发现的模型")
		return
	}
	ctx, cancelProbe := context.WithTimeout(c.Request.Context(), gatewayOnboardingMaxDuration)
	defer cancelProbe()
	existing, err := s.Catalog.ReadGatewayOnboardingProbe(ctx, channel, input)
	if err == nil {
		s.ok(c, existing)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		s.error(c, err)
		return
	}
	if !s.checkRate(c, "onboarding-probe:"+channel, rate.Every(time.Minute), 1) {
		return
	}
	if !s.acquireProbe() {
		s.fail(c, 429, "probe_capacity_limited", "当前平台探测或全局并发已满")
		return
	}
	defer s.releaseProbe()

	request, err := newGatewayOnboardingRequest(input)
	if err != nil {
		s.providerError(c, err)
		return
	}
	actor := sessionOf(c).User.ID
	id, endpoint, err := s.Catalog.BeginGatewayOnboardingProbe(ctx, actor, channel, input)
	if errors.Is(err, pgx.ErrNoRows) {
		result, readErr := s.Catalog.ReadGatewayOnboardingProbe(ctx, channel, input)
		if readErr != nil {
			s.error(c, readErr)
			return
		}
		s.ok(c, result)
		return
	}
	if err != nil {
		s.error(c, err)
		return
	}

	result := catalog.GatewayOnboardingProbeResult{UsageStatus: provider.UsageMissing, Consumption: string(provider.ConsumptionNotSent)}
	switch {
	case s.guardContext(ctx) != nil:
		result.ErrorCode = "instance_unavailable"
	case s.Catalog.RecheckGatewayOnboardingProbe(ctx, id) != nil:
		result.ErrorCode = "gateway_onboarding_target_changed"
	default:
		result = s.readGatewayOnboardingStream(ctx, endpoint, request)
	}
	cleanup, cancel := cleanupContext()
	defer cancel()
	if err = s.Catalog.FinishGatewayOnboardingProbe(cleanup, actor, id, result); err != nil {
		s.fail(c, 503, "gateway_onboarding_probe_pending", "试调结果待核对，请查询原试调")
		return
	}
	status := "failed"
	if result.ErrorCode == "" {
		status = "passed"
	}
	s.ok(c, catalog.GatewayOnboardingProbe{
		ID: id, Status: status, OK: status == "passed", UpstreamModel: input.UpstreamModel, CostStatus: "unknown",
		GatewayOnboardingProbeResult: result,
	})
}

func newGatewayOnboardingRequest(input catalog.GatewayOnboardingProbeInput) (*provider.Request, error) {
	body, err := json.Marshal(gin.H{
		"model": input.UpstreamModel, "stream": true, "stream_options": gin.H{"include_usage": true},
		"messages":             []gin.H{{"role": "user", "content": "Reply with exactly OK."}},
		input.OutputLimitField: gatewayOnboardingOutputTokens,
	})
	if err != nil {
		return nil, err
	}
	return provider.ParseGatewayOnboardingChat(body, provider.Profile{
		Protocol: provider.ProtocolChat, Version: "gateway-onboarding-chat-v1", Model: input.UpstreamModel,
		InputTokenUpperBound: 4096, ContextLimit: 8192, OutputLimit: gatewayOnboardingOutputTokens,
		DefaultOutputLimit: gatewayOnboardingOutputTokens, OutputLimitField: input.OutputLimitField, UsageSemantics: "final",
	})
}

func (s *Server) readGatewayOnboardingStream(ctx context.Context, endpoint provider.Endpoint, request *provider.Request) catalog.GatewayOnboardingProbeResult {
	start := time.Now()
	result := catalog.GatewayOnboardingProbeResult{UsageStatus: provider.UsageMissing, Consumption: string(provider.ConsumptionUnknown)}
	response, err := s.Provider.Do(ctx, endpoint, request)
	if err == nil {
		defer response.Close()
		for eventCount := 0; eventCount < gatewayOnboardingMaxEvents; eventCount++ {
			var event *provider.Event
			event, err = response.ReadEvent()
			if err != nil {
				break
			}
			if event.Kind == "done" {
				result.ProtocolSuccess = true
				result.UsageStatus = event.Usage.Status
				break
			}
		}
	}
	result.LatencyMS = time.Since(start).Milliseconds()
	var failure *provider.Error
	switch {
	case errors.As(err, &failure):
		result.ErrorCode = failure.Code
		result.Consumption = string(failure.Consumption)
	case err != nil:
		result.ErrorCode = "gateway_onboarding_failed"
	case !result.ProtocolSuccess:
		result.ErrorCode = "gateway_onboarding_event_limit"
	case result.UsageStatus != provider.UsageConfirmed:
		result.ErrorCode = "gateway_onboarding_usage_unconfirmed"
	default:
		result.Consumption = "confirmed"
	}
	return result
}
