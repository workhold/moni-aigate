package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/billing"
	"github.com/moni-ai/moni-aigate/internal/economics"
	"github.com/moni-ai/moni-aigate/internal/execution"
	"github.com/moni-ai/moni-aigate/internal/identity"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/routing"
	"github.com/moni-ai/moni-aigate/internal/telemetry"
	"golang.org/x/time/rate"
)

const inferenceModelsSQL = `SELECT name AS id,'model' AS object,'moni-aigate' AS owned_by,0 AS created FROM (
	SELECT m.public_name AS name,m.id
	FROM models m
	JOIN tenant_model_grants g ON g.model_id=m.id AND g.tenant_id=$1
	JOIN memberships mb ON mb.tenant_id=$1 AND mb.user_id=$2
	JOIN api_keys k ON k.id=$3
	WHERE m.enabled AND (m.id=ANY(k.scopes) OR '*'=ANY(k.scopes))
	  AND (mb.allow_all_models OR EXISTS(SELECT 1 FROM member_model_grants mg WHERE mg.tenant_id=$1 AND mg.user_id=$2 AND mg.model_id=m.id))
	UNION ALL
	SELECT a.alias AS name,a.model_id AS id
	FROM model_aliases a
	JOIN models m ON m.id=a.model_id
	JOIN tenant_model_grants g ON g.model_id=m.id AND g.tenant_id=$1
	JOIN memberships mb ON mb.tenant_id=$1 AND mb.user_id=$2
	JOIN api_keys k ON k.id=$3
	WHERE a.state='active' AND m.enabled
	  AND (m.id=ANY(k.scopes) OR '*'=ANY(k.scopes))
	  AND (mb.allow_all_models OR EXISTS(SELECT 1 FROM member_model_grants mg WHERE mg.tenant_id=$1 AND mg.user_id=$2 AND mg.model_id=m.id))
) names ORDER BY name COLLATE "C"`

func (s *Server) inferenceModels(c *gin.Context) {
	p := c.MustGet("principal").(identity.Principal)
	v, e := s.query(c.Request.Context(), inferenceModelsSQL, p.TenantID, p.UserID, p.KeyID)
	if e != nil {
		s.error(c, e)
		return
	}
	c.JSON(200, gin.H{"object": "list", "data": v})
}
func (s *Server) releasePermit(p identity.Principal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	<-s.global
	s.tenantPermits[p.TenantID]--
	s.keyPermits[p.KeyID]--
	if s.tenantPermits[p.TenantID] == 0 {
		delete(s.tenantPermits, p.TenantID)
	}
	if s.keyPermits[p.KeyID] == 0 {
		delete(s.keyPermits, p.KeyID)
	}
}
func (s *Server) chat(c *gin.Context) {
	s.inference(c, provider.ProtocolChat)
}

func (s *Server) inference(c *gin.Context, protocol string) {
	s.inferenceNamed(c, protocol, "", false)
}

func (s *Server) gemini(c *gin.Context) {
	parts := strings.Split(strings.TrimPrefix(c.Param("action"), "/"), ":")
	if len(parts) != 2 || !provider.ValidGeminiModel(parts[0]) || c.Request.URL.EscapedPath() != c.Request.URL.Path {
		s.fail(c, 400, "invalid_request", "Gemini模型路径无效")
		return
	}
	stream := parts[1] == "streamGenerateContent"
	if parts[1] != "generateContent" && !stream || stream && c.Request.URL.RawQuery != "alt=sse" || !stream && c.Request.URL.RawQuery != "" {
		s.fail(c, 400, "unsupported_parameter", "请选择generateContent或streamGenerateContent?alt=sse")
		return
	}
	s.inferenceNamed(c, provider.ProtocolGemini, parts[0], stream)
}

func (s *Server) inferenceNamed(c *gin.Context, protocol, pathModel string, stream bool) {
	p := c.MustGet("principal").(identity.Principal)
	observation := textObservation(c)
	if !s.checkRate(c, "platform:inference", rate.Every(10*time.Millisecond), 200) || !s.checkRate(c, "tenant:"+p.TenantID, rate.Every(200*time.Millisecond), 40) {
		return
	}

	raw, e := io.ReadAll(c.Request.Body)
	if e != nil {
		s.fail(c, 413, "request_too_large", "请求体超过上限")
		return
	}
	providerRaw := raw
	routeShape := routing.RequestShape{Preference: routing.RoutePreference{AllowFallbacks: true}, StatsWindowS: 900, StatsMinSamples: 50}
	if protocol == provider.ProtocolChat {
		providerRaw, routeShape, e = parseChatRoute(raw)
		if e != nil {
			s.fail(c, 400, "invalid_route", "路由偏好无效")
			return
		}
	}
	var head struct {
		Model string `json:"model"`
	}
	head.Model = pathModel
	if protocol != provider.ProtocolGemini && (json.Unmarshal(raw, &head) != nil || head.Model == "") {
		s.fail(c, 400, "invalid_request", "缺少有效model")
		return
	}
	model, e := s.Catalog.AuthorizedModel(c.Request.Context(), p.TenantID, p.UserID, p.KeyID, head.Model)
	if errors.Is(e, pgx.ErrNoRows) {
		s.fail(c, 403, "model_forbidden", "模型不存在或未获授权")
		return
	}
	if e != nil {
		s.error(c, e)
		return
	}
	// Provider parsing validates the public model field. Keep the logical
	// model/profile and billing identity unchanged while making the requested
	// alias the response model for SDK compatibility.
	model.Profile.Model = model.RequestedName
	var request *provider.Request
	if protocol == provider.ProtocolGemini {
		request, e = provider.ParseGemini(raw, model.Profile, stream)
	} else {
		request, e = provider.Parse(protocol, providerRaw, model.Profile)
	}
	if e != nil {
		s.providerError(c, e)
		return
	}
	available, e := s.Catalog.CandidateSnapshot(c.Request.Context(), model.ID, model.Revision)
	if e != nil {
		s.error(c, e)
		return
	}
	candidates := make([]routing.Candidate, 0, len(available))
	for _, v := range available {
		suffix, err := request.EndpointSuffixForModel(v.UpstreamModel)
		if err != nil {
			s.fail(c, 503, "invalid_route_policy", "渠道模型映射无效")
			return
		}
		reason := v.ExclusionReason
		if reason == "" && !contains(p.AllowedRegions, v.Region) {
			reason = "region_forbidden"
		}
		maxInflight := v.MaxInflight
		if v.Physical.MaxConcurrency < maxInflight {
			maxInflight = v.Physical.MaxConcurrency
		}
		candidates = append(candidates, routing.Candidate{BindingID: v.BindingID, PhysicalModelID: v.PhysicalModelID, PolicyVersionID: v.PolicyVersionID, ChannelID: v.ChannelID, VersionID: v.VersionID, CredentialID: v.CredentialID, CredentialWeight: uint64(v.CredentialWeight), CredentialMaxInflight: v.CredentialMaxInflight, Model: v.UpstreamModel, Region: v.Region, HealthKey: v.ChannelID + ":" + v.UpstreamModel, Breaker: v.Breaker, Priority: v.Priority, Weight: uint64(v.Weight), MaxInflight: maxInflight, CostPolicy: v.CostPolicy, CostQuote: v.CostQuote, CostLimits: v.CostLimits, InputUpperBound: request.InputUpperBound, OutputLimit: request.MaxOutputTokens, Physical: v.Physical, Quality: v.Quality, Stats: v.Stats, ProcurementManaged: v.ProcurementManaged, ProcurementState: v.ProcurementState, ProcurementAvailable: v.ProcurementAvailable, Enabled: reason == "", ExclusionReason: reason, Endpoint: provider.Endpoint{ChannelID: v.ChannelID, ChannelKind: v.ChannelKind, URL: v.URL + suffix, APIKey: v.Secret, Model: v.UpstreamModel, Network: networkPolicy(v.URL, v.AllowedCIDRs)}})
	}
	if len(candidates) == 0 {
		s.fail(c, 503, "no_available_channel", "没有符合条件的可用渠道")
		return
	}
	if e = validateRouteSelectors(candidates, routeShape.Preference); e != nil {
		s.fail(c, 400, "invalid_route", "路由候选选择器无效")
		return
	}
	policy := available[0].DynamicPolicy
	routeShape.InputUpperBound = request.InputUpperBound
	routeShape.OutputLimit = request.MaxOutputTokens
	routeShape.UsageSemantics = request.Profile().UsageSemantics
	if routeShape.UsageSemantics == "" {
		routeShape.UsageSemantics = "final"
	}
	routeShape.Tools, routeShape.ParallelTools = request.ToolRequirements()
	routeShape.Parameters = request.RoutingParameters()
	routeShape.Reasoning = contains(routeShape.Parameters, "reasoning") || contains(routeShape.Parameters, "reasoning_effort")
	if session := c.GetHeader("X-Moni-Session"); session != "" {
		if !routing.ValidSessionID(session) {
			s.fail(c, 400, "invalid_route_session", "路由会话标识无效")
			return
		}
		routeShape.SessionID = session
		if policy.Stickiness != nil && policy.Stickiness.Enabled {
			routeShape.Sticky, e = s.Catalog.RouteSession(c.Request.Context(), p.TenantID, session)
			if e != nil {
				s.error(c, e)
				return
			}
		}
	}
	releaseRuntime, e := s.acquireKeyRuntime(c.Request.Context(), p)
	if e != nil {
		if !s.runtimeLimitFailure(c, e) {
			s.error(c, e)
		}
		return
	}
	defer releaseRuntime()
	releaseAdmission, e := s.admission.acquire(c.Request.Context(), p.KeyID)
	if e != nil {
		s.admissionError(c, e)
		return
	}
	// A retry owns a new ticket. Capture the variable, not the first release,
	// so a panic/early return cannot strand a later admission in the queue.
	defer func() {
		if releaseAdmission != nil {
			releaseAdmission()
		}
	}()
	deadline, _ := c.Request.Context().Deadline()
	identityBody := string(raw)
	if protocol == provider.ProtocolGemini {
		identityBody = protocol + "\x00" + pathModel + "\x00" + fmt.Sprint(stream) + "\x00" + identityBody
	}
	cacheDescriptor, e := newTextCacheDescriptor(request, protocol, p.TenantID, model.ID, model.Revision, model.CacheTTLSeconds)
	if e != nil {
		releaseAdmission()
		releaseAdmission = nil
		s.error(c, e)
		return
	}
	var cacheDigest []byte
	if cacheDescriptor != nil {
		cacheDigest = cacheDescriptor.requestDigest
	}
	reservation, e := s.Billing.ReserveWithCache(c.Request.Context(), billing.ReserveInput{Principal: billing.Principal{TenantID: p.TenantID, UserID: p.UserID, KeyID: p.KeyID, ClientIP: p.ClientIP}, RequestID: c.GetString("request_id"), ModelID: model.ID, RequestedModelName: model.RequestedName, IdempotencyKey: c.GetHeader("Idempotency-Key"), RequestHMAC: s.Config.Secrets.Digest(identityBody), ProfileVersion: model.ProfileVersion, RouteRevision: model.Revision, PolicyVersion: "retail-r3", InputUpperBound: request.InputUpperBound, OutputLimit: request.MaxOutputTokens, RequestDeadline: deadline, Streaming: request.Stream, TaskHint: routeShape.TaskHint, ToolsRequired: routeShape.Tools, ReasoningRequired: routeShape.Reasoning}, cacheDigest)
	if e != nil {
		releaseAdmission()
		releaseAdmission = nil
		s.error(c, e)
		return
	}
	defer s.Billing.EndRequest(reservation.RequestID)
	routeShape.RequestID = reservation.RequestID
	if cacheDescriptor != nil {
		// Cache operations use the same short-stage admission scheduling as the
		// ordinary completion path; no provider call occurs while holding a ticket.
		releaseAdmission()
		releaseAdmission = nil
		hit, found, cacheErr := s.Billing.LookupCache(c.Request.Context(), billing.CacheLookupInput{TenantID: p.TenantID, RequestID: reservation.RequestID, Protocol: protocol, ModelID: model.ID, RouteRevision: model.Revision, RequestDigest: cacheDigest})
		if cacheErr == nil && found {
			var result billing.Settlement
			result, cacheErr = s.settleCacheHit(p.KeyID, billing.CacheFinalizationInput{TenantID: p.TenantID, RequestID: reservation.RequestID, CacheID: hit.ID, SourceEventID: "cache:" + reservation.RequestID})
			if cacheErr == nil && result.Status == "settled" {
				observation.cacheHit = true
				responseBody, bodyErr := rewriteCachedResponseModel(hit.Body, protocol, model.RequestedName)
				if bodyErr != nil {
					s.fail(c, 500, "invalid_cached_response", "缓存响应格式无效")
					return
				}
				c.Header("Content-Type", "application/json")
				n, writeErr := c.Writer.Write(responseBody)
				stage := "complete_local_write"
				if writeErr != nil || n != len(responseBody) {
					stage = "write_failed"
				}
				observation.localWrite(stage)
				s.observeDelivery(p.TenantID, reservation.RequestID, stage)
				return
			}
			if cacheErr == nil {
				s.fail(c, 503, "billing_pending", "最终用量或收费待核对")
				return
			}
		}
		if billing.IsCacheMiss(cacheErr) {
			// Expiry/cleanup between lookup and finalization is a defined miss;
			// discard the body and use the ordinary attempt path exactly once.
			cacheErr = nil
		}
		if cacheErr != nil {
			ctx, cancel := cleanupContext()
			_, _ = s.Billing.Release(ctx, billing.ReleaseInput{TenantID: p.TenantID, RequestID: reservation.RequestID, Reason: "platform_failure"})
			cancel()
			s.fail(c, 503, "cache_unavailable", "缓存响应当前不可用，请凭 request_id 查询状态")
			return
		}
	}
	routeShape.RetailAmount = int64(reservation.Amount)
	routeShape.RetailCurrency = "COIN"
	if reservation.Economics != nil {
		// A P0 service offer owns admission through its Reserve-frozen economics
		// snapshot; the gateway must not compute a second payment basis for it.
		routeShape.Economics = reservation.Economics
		routeShape.TaskClass = string(reservation.Economics.TaskClass())
		routeShape.TaskCandidates = reservation.Economics.TaskCandidates()
		routeShape.PriorCost = economics.CostBasis{Vector: economics.MoneyVector{}, Complete: true}
		execution := reservation.Economics.ExecutionPolicy()
		policy.Execution = &execution
	} else if policy.MinMarginRate != nil {
		basis, covered, basisErr := s.Billing.ReservationCNYBasis(c.Request.Context(), p.TenantID, reservation.ID, int64(reservation.Amount))
		if basisErr != nil {
			_, _ = s.Billing.Release(c.Request.Context(), billing.ReleaseInput{TenantID: p.TenantID, RequestID: reservation.RequestID, Reason: "platform_failure"})
			s.fail(c, 503, "payment_basis_unavailable", "已付法币基准当前不可用")
			return
		}
		if covered {
			routeShape.PaymentAmount = basis
			routeShape.PaymentCurrency = "CNY"
		}
	}
	for i := range candidates {
		candidates[i].RetailAmount = routeShape.RetailAmount
	}
	maxAttempts := 2
	if !routeShape.Preference.AllowFallbacks {
		maxAttempts = 1
	}
	if reservation.Economics != nil && int64(maxAttempts) > reservation.Economics.MaxOuterAttempts() {
		maxAttempts = int(reservation.Economics.MaxOuterAttempts())
	}
	plan, e := routing.NewDynamicPlan(candidates, maxAttempts, policy, routeShape)
	if e != nil {
		_, _ = s.Billing.Release(c.Request.Context(), billing.ReleaseInput{TenantID: p.TenantID, RequestID: reservation.RequestID, Reason: "platform_failure"})
		s.fail(c, 503, "invalid_route_policy", "渠道配置不可用")
		return
	}
	lastRecordedDecision := 0
	var attemptID string
	for {
		if releaseAdmission == nil {
			// Safe retries join the tail without holding a channel lease or a
			// database connection. The original request deadline still applies.
			releaseAdmission, e = s.admission.acquire(c.Request.Context(), p.KeyID)
		}
		var attempt *routing.Attempt
		var admittedAttemptID string
		if e == nil {
			attempt, e = plan.Start(c.Request.Context(), s.Routing, func(ctx context.Context, candidate routing.Candidate, sequence int) error {
				a, err := s.Billing.RecordAttempt(ctx, billing.AttemptInput{TenantID: p.TenantID, RequestID: reservation.RequestID, ChannelID: candidate.ChannelID, ChannelVersionID: candidate.VersionID, CredentialID: candidate.CredentialID, UpstreamModel: candidate.Model, BindingID: candidate.BindingID, PhysicalModelID: candidate.PhysicalModelID, PolicyVersionID: candidate.PolicyVersionID, Sequence: sequence, RouteDecision: candidate.RouteDecision, CostQuote: &candidate.CostQuote})
				if err != nil {
					return err
				}
				attemptID = a.ID
				observation.attempt = true
				admittedAttemptID = a.ID
				lastRecordedDecision = sequence
				if err = s.Billing.PrepareDispatch(ctx, billing.DispatchInput{TenantID: p.TenantID, AttemptID: a.ID}); err != nil {
					return err
				}
				return s.guardContext(ctx)
			})
		}
		// Admission scheduling never owns the upstream stream lifecycle.
		// Release before any provider I/O, failure cleanup or Retry-After wait.
		if releaseAdmission != nil {
			releaseAdmission()
			releaseAdmission = nil
		}
		if e != nil {
			ctx, cancel := cleanupContext()
			// This admission never reached Provider.Do. Preserve explicit
			// non-consumption evidence for a prepared (or sending-authorized)
			// attempt instead of leaving its supplier cost unknown forever.
			if admittedAttemptID != "" {
				_, _ = s.Billing.RecordFinalization(ctx, billing.FinalizationInput{TenantID: p.TenantID, RequestID: reservation.RequestID, AttemptID: admittedAttemptID, Source: "gateway", SourceEventID: admittedAttemptID + ":admission-not-sent", Usage: billing.Usage{Status: "missing"}, ProtocolOutcome: "failed", TransportEndReason: "not_sent", DeliveryStage: "none"})
			}
			reason := "authorization_revoked"
			if errors.Is(e, routing.ErrUnavailable) || errors.Is(e, routing.ErrAttemptBudget) || errors.Is(e, errAdmissionQueueFull) {
				reason = "no_capacity"
			} else if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
				reason = "no_delivery"
			} else if !s.ready.Load() {
				reason = "platform_failure"
			}
			release := billing.ReleaseInput{TenantID: p.TenantID, RequestID: reservation.RequestID, Reason: reason}
			if decision := plan.LastDecision(); decision != nil && decision.Sequence > lastRecordedDecision {
				release.RouteDecision = decision
			}
			_, _ = s.Billing.Release(ctx, release)
			cancel()
			if errors.Is(e, routing.ErrUnavailable) || errors.Is(e, routing.ErrAttemptBudget) {
				s.fail(c, 503, "no_available_channel", "当前没有可用渠道")
			} else {
				s.admissionError(c, e)
			}
			return
		}
		if attempt.Frozen != nil {
			attempt.Frozen.OuterAttemptID = attemptID
		}
		observation.calls++
		response, executionEvidence, err := s.Execution.Do(c.Request.Context(), attempt.Frozen, attempt.Candidate.Endpoint, request)
		s.recordExecutionEvidence(executionEvidence, attemptID)
		var callError *provider.Error
		if errors.As(err, &callError) && callError.Consumption == provider.ConsumptionNotSent {
			observation.notSent++
		}
		var firstEvent *provider.Event
		if err == nil && request.Stream {
			var event *provider.Event
			event, err = response.ReadEvent()
			if err == nil {
				firstEvent = event
			}
		}
		if err != nil {
			if response != nil {
				_ = response.Close()
			}
			s.applyProviderHealth(attempt.Candidate, err)
			reason := transportReason(c.Request.Context(), err)
			f := billing.FinalizationInput{ID: uuid.NewString(), TenantID: p.TenantID, RequestID: reservation.RequestID, AttemptID: attemptID, Source: "adapter", SourceEventID: attemptID + ":final", Usage: billing.Usage{Status: "missing"}, ProtocolOutcome: "failed", TransportEndReason: reason, DeliveryStage: "none"}
			_, persistErr := s.finalize(p.KeyID, f, false)
			attempt.FinishWithFailure(outcome(c.Request.Context(), err), failureDetail(err))
			if persistErr == nil && plan.CanRetry(c.Request.Context(), err) {
				attempt.NoteNoSupplierConsumption()
				var pe *provider.Error
				if errors.As(err, &pe) && pe.RetryAfter > 0 {
					wait := pe.RetryAfter
					if wait > 2*time.Second {
						wait = 2 * time.Second
					}
					timer := time.NewTimer(wait)
					select {
					case <-timer.C:
					case <-c.Request.Context().Done():
						timer.Stop()
					}
				}
				if c.Request.Context().Err() == nil {
					continue
				}
			}
			_, _ = s.settle(p.KeyID, p.TenantID, reservation.RequestID)
			s.providerError(c, err)
			return
		}
		healthOverride := routing.Outcome("")
		if request.Stream {
			s.Streams.Add(1)
			healthOverride = s.stream(c, p, reservation.RequestID, attemptID, request, response, plan, firstEvent)
			s.Streams.Add(-1)
		} else {
			s.nonStream(c, p, reservation.RequestID, attemptID, response, cacheDescriptor)
		}
		_ = response.Close()
		if healthOverride != "" {
			attempt.Finish(healthOverride)
		} else if response.ProtocolOutcome == "completed" && response.Usage.Status == provider.UsageConfirmed {
			attempt.Finish(routing.Success)
		} else if c.Request.Context().Err() != nil {
			attempt.Finish(routing.Neutral)
		} else {
			attempt.Finish(routing.Failure)
		}
		return
	}
}

func (s *Server) admissionError(c *gin.Context, err error) {
	if procurementExecutionError(c, s, err) {
		return
	}
	if errors.Is(err, errAdmissionQueueFull) {
		s.fail(c, 429, "concurrency_limited", "当前并发已满，请稍后重试")
	} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		s.fail(c, 504, "request_timeout", "请求已取消或超时，请凭 request_id 查询结果")
	} else {
		s.error(c, err)
	}
}

func contains(a []string, s string) bool {
	for _, v := range a {
		if v == s || v == "*" {
			return true
		}
	}
	return false
}
func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}
func (s *Server) finalize(key string, f billing.FinalizationInput, settle bool) (billing.Settlement, error) {
	ctx, cancel := cleanupContext()
	defer cancel()
	release, err := s.admission.acquire(ctx, key)
	if err != nil {
		return billing.Settlement{}, err
	}
	defer release()
	if _, e := s.Billing.RecordFinalization(ctx, f); e != nil {
		return billing.Settlement{}, e
	}
	s.recordExecutionFinalization(f)
	if !settle {
		return billing.Settlement{}, nil
	}
	return s.Billing.Settle(ctx, billing.SettleInput{TenantID: f.TenantID, RequestID: f.RequestID, Mode: "live"})
}
func (s *Server) settle(key, tenant, request string) (billing.Settlement, error) {
	ctx, cancel := cleanupContext()
	defer cancel()
	release, err := s.admission.acquire(ctx, key)
	if err != nil {
		return billing.Settlement{}, err
	}
	defer release()
	return s.Billing.Settle(ctx, billing.SettleInput{TenantID: tenant, RequestID: request, Mode: "live"})
}
func (s *Server) settleCacheHit(key string, input billing.CacheFinalizationInput) (billing.Settlement, error) {
	ctx, cancel := cleanupContext()
	defer cancel()
	release, err := s.admission.acquire(ctx, key)
	if err != nil {
		return billing.Settlement{}, err
	}
	defer release()
	if _, err = s.Billing.RecordCacheFinalization(ctx, input); err != nil {
		return billing.Settlement{}, err
	}
	return s.Billing.Settle(ctx, billing.SettleInput{TenantID: input.TenantID, RequestID: input.RequestID, Mode: "live"})
}
func billingUsage(u provider.Usage) billing.Usage {
	return billing.Usage{Status: string(u.Status), InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, TotalTokens: u.TotalTokens, CachedTokens: u.CachedTokens, ReasoningTokens: u.ReasoningTokens}
}
func transportReason(ctx context.Context, e error) string {
	if errors.Is(ctx.Err(), context.Canceled) {
		return "client_cancelled"
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "platform_timeout"
	}
	var pe *provider.Error
	if errors.As(e, &pe) {
		if pe.Consumption == provider.ConsumptionNotSent {
			return "not_sent"
		}
		if pe.Consumption == provider.ConsumptionRejected {
			return "rejected_no_consumption"
		}
		if pe.Class == provider.ClassTimeout {
			return "platform_timeout"
		}
		if pe.Class == provider.ClassCancelled {
			return "client_cancelled"
		}
	}
	return "provider_error"
}
func outcome(ctx context.Context, e error) routing.Outcome {
	if ctx.Err() != nil {
		return routing.Neutral
	}
	var pe *provider.Error
	if errors.As(e, &pe) {
		switch pe.Class {
		case provider.ClassCaller, provider.ClassCancelled, provider.ClassConfiguration, provider.ClassRateLimit, provider.ClassModel, provider.ClassQuota, provider.ClassPolicy, provider.ClassRejected:
			return routing.Neutral
		case provider.ClassOverloaded:
			return routing.Overloaded
		}
	}
	return routing.Failure
}

// failureDetail exposes only the machine signals (failure class and upstream
// HTTP status) that 043 attribution compares. Error text is never carried.
func failureDetail(e error) routing.FailureDetail {
	var pe *provider.Error
	if errors.As(e, &pe) {
		return routing.FailureDetail{Class: pe.Class, UpstreamStatus: pe.UpstreamStatus}
	}
	return routing.FailureDetail{}
}
func (s *Server) providerError(c *gin.Context, e error) {
	textObservation(c).upstreamError(e)
	var pe *provider.Error
	if errors.As(e, &pe) {
		status := pe.HTTPStatus
		if status < 400 || status > 599 {
			status = 502
		}
		s.fail(c, status, pe.Code, "推理请求未能完成，请凭 request_id 查询账单状态")
		return
	}
	s.fail(c, 502, "upstream_error", "上游请求未能完成")
}
func (s *Server) nonStream(c *gin.Context, p identity.Principal, requestID, attemptID string, r *provider.Response, cache *textCacheDescriptor) {
	body, e := r.DecodeJSON()
	observation := textObservation(c)
	observation.protocolCompleted = r.ProtocolOutcome == "completed"
	reason := "done"
	if e != nil {
		reason = transportReason(c.Request.Context(), e)
	} else if c.Request.Context().Err() != nil {
		reason = transportReason(c.Request.Context(), c.Request.Context().Err())
	}
	f := billing.FinalizationInput{ID: uuid.NewString(), TenantID: p.TenantID, RequestID: requestID, AttemptID: attemptID, Source: "adapter", SourceEventID: attemptID + ":final", Usage: billingUsage(r.Usage), ProtocolOutcome: r.ProtocolOutcome, TransportEndReason: reason, DeliveryStage: "none", FinishReason: r.FinishReason}
	result, err := s.finalize(p.KeyID, f, true)
	if err != nil {
		s.fail(c, 503, "billing_pending", "用量或收费待核对，请勿自动重新生成")
		return
	}
	if e != nil {
		s.providerError(c, e)
		return
	}
	if c.Request.Context().Err() != nil {
		s.fail(c, 504, "request_timeout", "请求超时，请查询账单状态")
		return
	}
	if result.Status != "settled" {
		s.fail(c, 503, "billing_pending", "最终用量未确认，请查询账单状态")
		return
	}
	if cache != nil && cacheableResponseBody(body) {
		ctx, cancel := cleanupContext()
		_, _ = s.Billing.PutCache(ctx, billing.CachePutInput{TenantID: p.TenantID, OriginalRequestID: requestID, ResponseBody: body})
		cancel()
	}
	c.Header("Content-Type", "application/json")
	n, writeErr := c.Writer.Write(body)
	stage := "complete_local_write"
	if writeErr != nil || n != len(body) {
		stage = "write_failed"
	}
	observation.localWrite(stage)
	s.observeDelivery(p.TenantID, requestID, stage)
}
func (s *Server) stream(c *gin.Context, p identity.Principal, requestID, attemptID string, req *provider.Request, r *provider.Response, plan *routing.Plan, firstEvent *provider.Event) routing.Outcome {
	observation := textObservation(c)
	content := false
	var firstContentAt *time.Time
	downstreamFailure := false
	stage := "none"
	var streamErr error
	var terminal provider.Event
	for {
		var event *provider.Event
		if firstEvent != nil {
			event = firstEvent
			firstEvent = nil
		} else {
			var e error
			event, e = r.ReadEvent()
			if e != nil {
				streamErr = e
				break
			}
		}
		if event.Kind == "heartbeat" || event.Kind == "usage" {
			continue
		}
		if event.Kind == "done" {
			terminal = *event
			break
		}
		if event.Kind == "chunk" {
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Accel-Buffering", "no")
			n, e := writeNamedEvent(c, event.Type, event.Data)
			if c.Writer.Written() {
				plan.CommitDownstream()
				stage = "committed"
			}
			if event.Content && n > 0 && e == nil {
				if firstContentAt == nil {
					now := time.Now().UTC()
					firstContentAt = &now
				}
				content = true
				stage = "content"
			}
			if e != nil {
				downstreamFailure = true
				// A buffered chunk can reach a closed downstream before the
				// next upstream read observes cancellation. Close alone leaves
				// the protocol pending, which is not a valid finalization.
				if r.ProtocolOutcome == "pending" {
					r.ProtocolOutcome = "incomplete"
				}
				if !content {
					stage = "unknown"
				}
				streamErr = e
				_ = r.Close()
				break
			}
		}
	}
	observation.protocolCompleted = r.ProtocolOutcome == "completed"
	reason := "done"
	if streamErr != nil {
		reason = transportReason(c.Request.Context(), streamErr)
		observation.reason = impactStreamFailed
		if reason == "platform_timeout" {
			observation.reason = impactTimeout
		}
		if downstreamFailure {
			reason = "platform_error"
			observation.reason = impactWriteFailed
		}
	}
	if c.Request.Context().Err() != nil {
		reason = transportReason(c.Request.Context(), c.Request.Context().Err())
	}
	f := billing.FinalizationInput{ID: uuid.NewString(), TenantID: p.TenantID, RequestID: requestID, AttemptID: attemptID, Source: "adapter", SourceEventID: attemptID + ":final", Usage: billingUsage(r.Usage), ProtocolOutcome: r.ProtocolOutcome, TransportEndReason: reason, DeliveryStage: stage, ContentWritten: content, FinishReason: r.FinishReason, FirstContentAt: firstContentAt}
	result, e := s.finalize(p.KeyID, f, true)
	if streamErr != nil {
		if c.Writer.Written() {
			s.streamError(c, "stream_failed")
		} else {
			s.providerError(c, streamErr)
		}
		if downstreamFailure {
			return routing.Neutral
		}
		return ""
	}
	if e != nil || result.Status != "settled" {
		observation.reason = impactBillingPending
		if c.Writer.Written() {
			s.streamError(c, "billing_pending")
		} else {
			s.fail(c, 503, "billing_pending", "最终用量或收费待核对")
		}
		if downstreamFailure {
			return routing.Neutral
		}
		return ""
	}
	if c.Request.Context().Err() != nil {
		if downstreamFailure {
			return routing.Neutral
		}
		return ""
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	if req.Protocol() == provider.ProtocolChat && req.IncludeUsage {
		usage, _ := provider.UsageJSON(r.Usage)
		data, _ := json.Marshal(gin.H{"id": requestID, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": req.Model, "choices": []any{}, "usage": json.RawMessage(usage)})
		if _, e = writeEvent(c, data); e != nil {
			observation.reason = impactWriteFailed
			return routing.Neutral
		}
	}
	if req.Protocol() == provider.ProtocolChat {
		_, e = writeEvent(c, []byte("[DONE]"))
	} else {
		_, e = writeNamedEvent(c, terminal.Type, terminal.Data)
	}
	stage = "complete_local_write"
	if e != nil {
		stage = "write_failed"
	}
	observation.localWrite(stage)
	s.observeDelivery(p.TenantID, requestID, stage)
	return ""
}
func writeEvent(c *gin.Context, data []byte) (int, error) {
	return writeNamedEvent(c, "", data)
}

func writeNamedEvent(c *gin.Context, name string, data []byte) (int, error) {
	if len(name) > 100 || strings.ContainsAny(name, "\r\n") || strings.ContainsAny(string(data), "\r\n") {
		return 0, errors.New("invalid_stream_frame")
	}
	rc := http.NewResponseController(c.Writer)
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := c.Request.Context().Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if e := rc.SetWriteDeadline(deadline); e != nil && !errors.Is(e, http.ErrNotSupported) {
		return 0, e
	}
	frame := make([]byte, 0, len(name)+len(data)+20)
	if name != "" {
		frame = append(frame, "event: "...)
		frame = append(frame, name...)
		frame = append(frame, '\n')
	}
	frame = append(frame, "data: "...)
	frame = append(frame, data...)
	frame = append(frame, '\n', '\n')
	n, e := c.Writer.Write(frame)
	if e == nil && n != len(frame) {
		e = io.ErrShortWrite
	}
	if e == nil {
		// Gin's void Flush method hides a transport's FlushError. The write
		// above has already committed Gin's headers/state, so unwrap wrappers
		// until an error-aware transport can report the actual local flush.
		var writer http.ResponseWriter = c.Writer
		for {
			if _, ok := writer.(interface{ FlushError() error }); ok {
				break
			}
			unwrapper, ok := writer.(interface{ Unwrap() http.ResponseWriter })
			if !ok {
				break
			}
			writer = unwrapper.Unwrap()
		}
		e = http.NewResponseController(writer).Flush()
	}
	return n, e
}
func (s *Server) streamError(c *gin.Context, code string) {
	if c.Request.Context().Err() != nil {
		return
	}
	name := ""
	body := gin.H{"error": gin.H{"type": "gateway_error", "code": code, "message": "流已中断，请凭 request_id 查询结果"}}
	if strings.HasPrefix(c.Request.URL.Path, "/v1beta/") {
		name = "error"
		body = gin.H{"error": gin.H{"code": code, "status": 502, "message": "流已中断，请凭 request_id 查询结果"}, "request_id": c.GetString("request_id")}
	}
	switch c.Request.URL.Path {
	case "/v1/messages":
		name = "error"
		body = gin.H{"type": "error", "error": gin.H{"type": "api_error", "message": "流已中断，请凭 request_id 查询结果"}, "request_id": c.GetString("request_id")}
	case "/v1/responses":
		name = "error"
		body = gin.H{"type": "error", "code": code, "message": "流已中断，请凭 request_id 查询结果", "param": nil, "request_id": c.GetString("request_id")}
	}
	b, _ := json.Marshal(body)
	_, _ = writeNamedEvent(c, name, b)
}

func nativeErrorType(status int) string {
	switch status {
	case 400:
		return "invalid_request_error"
	case 401:
		return "authentication_error"
	case 403:
		return "permission_error"
	case 404:
		return "not_found_error"
	case 413:
		return "request_too_large"
	case 429:
		return "rate_limit_error"
	default:
		return "api_error"
	}
}

// Persist only normalized credential failures. A bare 401/403 is not enough.
func (s *Server) applyProviderHealth(candidate routing.Candidate, err error) {
	var e *provider.Error
	if !errors.As(err, &e) {
		return
	}
	if e.BindingIsolation {
		s.isolateBinding(candidate)
		return
	}
	if e.Class == provider.ClassRateLimit {
		duration := e.RetryAfter
		if duration <= 0 {
			duration = 30 * time.Second
		}
		if duration > 5*time.Minute {
			duration = 5 * time.Minute
		}
		// 043: a throttled credential cools down alone; the channel+model
		// pool stays available to its other members.
		s.Routing.CredentialCooldown(candidate.ChannelID, candidate.Model, candidate.CredentialID, duration)
		return
	}
	if e.Class != provider.ClassCredential && e.Class != provider.ClassQuota {
		return
	}
	ctx, cancel := cleanupContext()
	defer cancel()
	tx, x := s.Pool.Begin(ctx)
	if x != nil {
		return
	}
	defer tx.Rollback(ctx)
	if _, x = tx.Exec(ctx, "UPDATE channel_credentials SET revoked_at=COALESCE(revoked_at,clock_timestamp()) WHERE id=$1", candidate.CredentialID); x != nil {
		return
	}
	action := "credential.quarantined"
	if e.Class == provider.ClassQuota {
		action = "credential.quota_isolated"
	}
	if _, x = tx.Exec(ctx, "INSERT INTO audit_events(actor,action,target) VALUES('system',$1,$2)", action, candidate.CredentialID); x != nil {
		return
	}
	if x = tx.Commit(ctx); x != nil {
		return
	}
}

// Delivery observations describe local writes only; they never change a settlement.
func (s *Server) observeDelivery(tenant, request, stage string) {
	ctx, cancel := cleanupContext()
	defer cancel()
	_, _ = s.Pool.Exec(ctx, "INSERT INTO delivery_observations(tenant_id,request_id,stage) VALUES($1,$2,$3)", tenant, request, stage)
}

// recordExecutionFinalization appends the terminal observation as a separate
// evidence row. It never updates the execution row, so a late or conflicting
// finalization stays visible instead of overwriting the earlier observation.
func (s *Server) recordExecutionFinalization(f billing.FinalizationInput) {
	if s.ExecutionStore == nil || f.AttemptID == "" {
		return
	}
	evidence := execution.Evidence{
		AdapterKind: execution.AdapterKind, AdapterVersion: execution.AdapterVersion,
		OuterRequestID: f.RequestID, OuterAttemptID: f.AttemptID, ExecutionPolicyID: "policy_unbound",
		InnerPoolVersion: execution.StatusUnknown, InnerPoolDigest: execution.StatusUnknown,
		DownstreamRequestID: execution.StatusUnknown, FinalAccountAlias: execution.StatusUnknown, ActualModel: execution.StatusUnknown,
		ProtocolOutcome: f.ProtocolOutcome, TransportEndReason: f.TransportEndReason,
		FirstContentStatus: execution.StatusMissing,
		// Non-stream responses are written after finalization, so committed
		// means the protocol reached a complete terminal state here.
		Committed:   f.ContentWritten || f.ProtocolOutcome == "completed",
		UsageStatus: usageStatusOf(f.Usage.Status), CostStatus: execution.StatusUnknown,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	evidence.EvidenceDigest = execution.DigestOf(evidence)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.ExecutionStore.Record(ctx, evidence, f.AttemptID+":finalization", time.Now()); err != nil && !errors.Is(err, execution.ErrEvidenceConflict) && s.Log != nil {
			s.Log.Write(telemetry.Record{Stage: "execution_evidence", Code: "record_failed"})
		}
	}()
}

func usageStatusOf(status string) string {
	if status == "" {
		return execution.StatusUnknown
	}
	return status
}

// recordExecutionEvidence appends the adapter's observation without changing
// the request result. Evidence is never a settlement, usage or cost authority,
// so a persistence failure is logged and dropped rather than failing the call.
func (s *Server) recordExecutionEvidence(evidence execution.Evidence, attemptID string) {
	if s.ExecutionStore == nil || attemptID == "" {
		return
	}
	evidence.OuterAttemptID = attemptID
	evidence.EvidenceDigest = execution.DigestOf(evidence)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.ExecutionStore.Record(ctx, evidence, attemptID+":execution", time.Now()); err != nil && !errors.Is(err, execution.ErrEvidenceConflict) && s.Log != nil {
			s.Log.Write(telemetry.Record{Stage: "execution_evidence", Code: "record_failed"})
		}
	}()
}
