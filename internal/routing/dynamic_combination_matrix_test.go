package routing

import (
	"context"
	"errors"
	"testing"
	"time"
)

// startDynamicWithEngine is deliberately kept local to the matrix tests. The
// matrix needs to place the engine in capacity, breaker, and credential
// cooldown states without changing the production admission seam.
func startDynamicWithEngine(t *testing.T, engine *Engine, candidates []Candidate, policy DynamicPolicy, request RequestShape) (*Plan, *Attempt) {
	t.Helper()
	plan, err := NewDynamicPlan(candidates, 2, policy, request)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := plan.Start(context.Background(), engine, func(context.Context, Candidate, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return plan, attempt
}

func TestDynamicCombinedFilterMatrixKeepsTheFirstStableReason(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*Candidate, *Candidate, *DynamicPolicy, *RequestShape, *Engine)
		want      string
	}{
		{
			name: "permission_precedes_capability",
			configure: func(blocked, fallback *Candidate, _ *DynamicPolicy, request *RequestShape, _ *Engine) {
				request.Preference.Only = []string{fallback.PhysicalModelID}
				request.InputUpperBound = 150
				fallback.Physical.InputUpperBound = 200
				blocked.Physical.ContextLimit = 100
			},
			want: "not_authorized",
		},
		{
			name: "task_scope_precedes_quality_evidence",
			configure: func(blocked, fallback *Candidate, _ *DynamicPolicy, request *RequestShape, _ *Engine) {
				request.TaskCandidates = []string{fallback.PhysicalModelID}
				blocked.Quality.ExclusionReason = "quality_evidence_expired"
			},
			want: "task_not_allowed",
		},
		{
			name: "region_precedes_disabled",
			configure: func(blocked, _ *Candidate, _ *DynamicPolicy, _ *RequestShape, _ *Engine) {
				blocked.Enabled = false
				blocked.ExclusionReason = "region_forbidden"
			},
			want: "region_forbidden",
		},
		{
			name: "quality_evidence_precedes_disabled",
			configure: func(blocked, _ *Candidate, _ *DynamicPolicy, _ *RequestShape, _ *Engine) {
				blocked.Enabled = false
				blocked.Quality.ExclusionReason = "quality_evidence_withdrawn"
			},
			want: "quality_evidence_withdrawn",
		},
		{
			name: "capacity_precedes_cost",
			configure: func(blocked, _ *Candidate, _ *DynamicPolicy, _ *RequestShape, engine *Engine) {
				blocked.CostQuote = testCostQuote("blocked", blocked.Model, "", "unknown", 0, 0)
				engine.inflight[blocked.ChannelID] = blocked.MaxInflight
			},
			want: "capacity_full",
		},
		{
			name: "breaker_precedes_cost",
			configure: func(blocked, _ *Candidate, _ *DynamicPolicy, _ *RequestShape, engine *Engine) {
				blocked.CostQuote = testCostQuote("blocked", blocked.Model, "", "unknown", 0, 0)
				blocked.HealthKey = "matrix-health"
				engine.health[blocked.HealthKey] = &health{state: Open, until: time.Unix(200, 0)}
			},
			want: "circuit_open",
		},
		{
			name: "credential_cooldown_precedes_cost",
			configure: func(blocked, _ *Candidate, _ *DynamicPolicy, _ *RequestShape, engine *Engine) {
				blocked.CostQuote = testCostQuote("blocked", blocked.Model, "", "unknown", 0, 0)
				engine.credentialCooldown[cooldownKey{channelID: blocked.ChannelID, model: blocked.Model, credentialID: blocked.CredentialID}] = time.Unix(200, 0)
			},
			want: "credential_cooldown",
		},
		{
			name: "procurement_precedes_cost",
			configure: func(blocked, _ *Candidate, _ *DynamicPolicy, _ *RequestShape, _ *Engine) {
				blocked.ProcurementManaged = true
				blocked.ProcurementState = "paused"
				blocked.CostQuote = testCostQuote("blocked", blocked.Model, "", "unknown", 0, 0)
			},
			want: "procurement_paused",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocked := dynamicCandidate("blocked", "standard")
			blocked.Priority = 100
			fallback := dynamicCandidate("fallback", "standard")
			engine := NewEngine(Config{Now: func() time.Time { return time.Unix(100, 0) }, RandN: func(uint64) uint64 { return 0 }})
			policy := DefaultDynamicPolicy()
			request := dynamicRequest()
			tc.configure(&blocked, &fallback, &policy, &request, engine)
			plan, attempt := startDynamicWithEngine(t, engine, []Candidate{blocked, fallback}, policy, request)
			defer attempt.Finish(Neutral)
			if attempt.Candidate.BindingID != fallback.BindingID {
				t.Fatalf("selected=%s want=%s", attempt.Candidate.BindingID, fallback.BindingID)
			}
			if got := decisionReason(t, plan, blocked.BindingID); got != tc.want {
				t.Fatalf("reason=%s want=%s", got, tc.want)
			}
		})
	}
}

func TestDynamicStickyBreakMatrixOnlyBreaksForConfiguredCause(t *testing.T) {
	for _, tc := range []struct {
		name      string
		breakOn   string
		configure func(*Candidate, *Candidate, *Engine, *DynamicPolicy)
		want      string
	}{
		{
			name:    "quality",
			breakOn: "quality",
			configure: func(sticky, _ *Candidate, _ *Engine, policy *DynamicPolicy) {
				policy.QualityFloor = "premium"
				sticky.Physical.QualityTier = "standard"
			},
			want: "break_quality",
		},
		{
			name:    "cost",
			breakOn: "cost",
			configure: func(sticky, fallback *Candidate, _ *Engine, policy *DynamicPolicy) {
				policy.CostPolicy = CostPolicy{Mode: "manual", UnknownCostPolicy: "deny"}
				sticky.CostPolicy = policy.CostPolicy
				fallback.CostPolicy = policy.CostPolicy
				sticky.CostQuote = testCostQuote("sticky", sticky.Model, "", "unknown", 0, 0)
			},
			want: "break_cost",
		},
		{
			name:    "health",
			breakOn: "health",
			configure: func(sticky, _ *Candidate, engine *Engine, _ *DynamicPolicy) {
				sticky.HealthKey = "sticky-health"
				engine.health[sticky.HealthKey] = &health{state: Quarantined}
			},
			want: "break_health",
		},
		{
			name:    "unconfigured_cost_does_not_break_sticky",
			breakOn: "health",
			configure: func(sticky, fallback *Candidate, _ *Engine, policy *DynamicPolicy) {
				policy.CostPolicy = CostPolicy{Mode: "manual", UnknownCostPolicy: "deny"}
				sticky.CostPolicy = policy.CostPolicy
				fallback.CostPolicy = policy.CostPolicy
				sticky.CostQuote = testCostQuote("sticky", sticky.Model, "", "unknown", 0, 0)
			},
			want: "establish",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sticky := dynamicCandidate("sticky", "standard")
			fallback := dynamicCandidate("fallback", "premium")
			fallback.Priority = 100
			engine := NewEngine(Config{Now: func() time.Time { return time.Unix(100, 0) }, RandN: func(uint64) uint64 { return 0 }})
			policy := DefaultDynamicPolicy()
			policy.Scoring = ScoringPolicy{Auto: true, AllowDegradation: true}
			policy.Stickiness = &StickinessPolicy{Enabled: true, MaxAgeS: 60, BreakOn: []string{tc.breakOn}}
			tc.configure(&sticky, &fallback, engine, &policy)
			request := dynamicRequest()
			request.SessionID = "matrix-sticky"
			request.Sticky = &StickyTarget{PhysicalModelID: sticky.PhysicalModelID, ChannelID: sticky.ChannelID}
			plan, attempt := startDynamicWithEngine(t, engine, []Candidate{sticky, fallback}, policy, request)
			defer attempt.Finish(Neutral)
			if attempt.Candidate.BindingID != fallback.BindingID {
				t.Fatalf("selected=%s want=%s", attempt.Candidate.BindingID, fallback.BindingID)
			}
			if got := plan.LastDecision().Sticky; got != tc.want {
				t.Fatalf("sticky=%s want=%s decision=%+v", got, tc.want, plan.LastDecision())
			}
		})
	}
}

func TestDynamicFallbackMatrixKeepsUnknownConsumptionClosed(t *testing.T) {
	for _, tc := range []struct {
		name          string
		allowFallback bool
		wantErr       error
	}{
		{name: "disabled", allowFallback: false, wantErr: ErrUnavailable},
		{name: "enabled", allowFallback: true, wantErr: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			premium := dynamicCandidate("premium", "premium")
			economy := dynamicCandidate("economy", "economy")
			policy := DefaultDynamicPolicy()
			policy.Scoring = ScoringPolicy{Auto: true, AllowDegradation: true}
			request := dynamicRequest()
			request.Preference.AllowFallbacks = tc.allowFallback
			plan, first := startDynamic(t, []Candidate{premium, economy}, policy, request, 0)
			if first.Candidate.BindingID != premium.BindingID {
				t.Fatalf("first=%s", first.Candidate.BindingID)
			}
			first.Finish(Failure)
			if plan.CanRetry(context.Background(), errors.New("unknown consumption")) {
				t.Fatal("unknown consumption became retryable")
			}
			if plan.CanRetry(context.Background(), errors.New("upstream timeout")) {
				t.Fatal("arbitrary error became retryable without provider classification")
			}
			_, err := plan.Start(context.Background(), NewEngine(Config{RandN: func(uint64) uint64 { return 0 }}), func(context.Context, Candidate, int) error { return nil })
			if !errors.Is(err, tc.wantErr) && !(tc.wantErr == nil && err == nil) {
				t.Fatalf("retry err=%v want=%v", err, tc.wantErr)
			}
		})
	}
}
