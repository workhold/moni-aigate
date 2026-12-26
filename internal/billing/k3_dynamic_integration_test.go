package billing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/economics"
	"github.com/moni-ai/moni-aigate/internal/routing"
	"github.com/moni-ai/moni-aigate/internal/testsupport/meterquote"
)

// k3DynamicFixture mirrors the 041-P1 product: logical k3-dynamic, two direct
// mock candidates, cheaper DeepSeek primary, same-scenario evidence for both.
type k3DynamicFixture struct {
	revision                  int64
	offerID                   string
	disclosureID              string
	policyID                  string
	bindingA, bindingB        string
	physicalA, physicalB      string
	evidenceA, evidenceB      string
	channelB, versionB, credB string
}

const (
	k3UpstreamA = "deepseek-chat"
	k3UpstreamB = "glm-4.7-air"
)

func publishK3DynamicOffer(t *testing.T, f *fixture) k3DynamicFixture {
	t.Helper()
	ctx := f.ctx
	// A second direct channel for the alternative candidate.
	channelB, versionB, credB := uuid.NewString(), uuid.NewString(), uuid.NewString()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO channels(id,name,current_version) VALUES($1,'mock-glm',$2)`, []any{channelB, versionB}},
		{`INSERT INTO channel_credentials(id,channel_id,secret_ciphertext) VALUES($1,$2,'fixture-secret')`, []any{credB, channelB}},
		{`INSERT INTO channel_versions(id,channel_id,base_url,credential_id) VALUES($1,$2,'https://mock-b.invalid',$3)`, []any{versionB, channelB, credB}},
		{`INSERT INTO channel_version_credentials(channel_version_id,channel_id,credential_id,position,label,weight,max_inflight) VALUES($1,$2,$3,1,'primary',1,1000)`, []any{versionB, channelB, credB}},
	} {
		if _, err := tx.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// Revision 1 creates the shared physical models with customer exposure.
	expose := true
	baseRevision, err := catalog.New(f.pool, nil).PublishDynamic(ctx, f.admin, f.model, fixtureRouteRevision, []catalog.BindingInput{
		{ChannelID: f.channel, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 10, ExposeToCustomer: &expose},
		{ChannelID: channelB, UpstreamModel: k3UpstreamB, Priority: 2, Weight: 1, MaxInflight: 10, ExposeToCustomer: &expose},
	}, routing.DefaultDynamicPolicy(), catalog.ReleaseTestOnly)
	if err != nil {
		t.Fatal(err)
	}
	var priceID string
	if err := f.pool.QueryRow(ctx, `SELECT id FROM price_versions WHERE model_id=$1 ORDER BY effective_at DESC,created_at DESC,id DESC LIMIT 1`, f.model).Scan(&priceID); err != nil {
		t.Fatal(err)
	}
	var physicalA, physicalB string
	if err := f.pool.QueryRow(ctx, `SELECT id FROM physical_models WHERE logical_model_id=$1 AND upstream_model=$2`, f.model, k3UpstreamA).Scan(&physicalA); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT id FROM physical_models WHERE logical_model_id=$1 AND upstream_model=$2`, f.model, k3UpstreamB).Scan(&physicalB); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, name := range []string{"fx", "task", "quality", "execution", "economics", "transparency"} {
		ids[name] = uuid.NewString()
	}
	disclosureID, evidenceA, evidenceB := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)
	disclosure := map[string]any{
		"format": "k3_dynamic_rules_v1",
		// The shared billing fixture publishes the logical model under its
		// fixture public name; the disclosure product must match it exactly.
		"product":   "model",
		"statement": "多模型动态服务：并非固定 K3；请求由下列已公布候选实际承载。",
		"scenario":  "coding_non_reasoning",
		"candidates": []map[string]any{
			{"upstream_model": k3UpstreamA, "label": "DeepSeek Chat", "note": "首选", "primary": true},
			{"upstream_model": k3UpstreamB, "label": "GLM 4.7 Air", "note": "备选", "primary": false},
		},
		"rules": []map[string]any{
			{"when": "任务是「编码（非推理）」", "target": k3UpstreamA},
			{"when": "首选候选熔断或不可用", "target": k3UpstreamB},
		},
		"quality_floor":      map[string]any{"suite_version": "suite-v1", "metric": "answer_score", "direction": "higher_is_better", "threshold_micro": 800000},
		"settlement":         "fixed_full_reservation",
		"cache":              "disabled",
		"max_outer_attempts": 1,
		"degradation":        "none",
		"reasoning":          "rejected",
	}
	sortedModels := []string{physicalA, physicalB}
	sort.Strings(sortedModels)
	raw, err := json.Marshal(disclosure)
	if err != nil {
		t.Fatal(err)
	}
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO fx_policy_versions(id,valuation_currency,source,quoted_at,valid_until,created_by) VALUES($1,'CNY','fixture:conservative',$2,$3,$4)`, []any{ids["fx"], now.Add(-time.Hour), now.Add(24 * time.Hour), f.admin}},
		{`INSERT INTO task_policy_versions(id,logical_model_id,taxonomy_version,default_task_class,allowed_hints,class_candidates,unknown_action,created_by) VALUES($1,$2,'task-v1','coding_non_reasoning','{}',$3,'deny',$4)`, []any{ids["task"], f.model, map[string][]string{"coding_non_reasoning": sortedModels, "unknown": {}}, f.admin}},
		{`INSERT INTO quality_policy_versions(id,logical_model_id,suite_version,metric,direction,threshold_micro,min_sample_count,min_confidence_lower_bound_micro,max_age_seconds,created_by) VALUES($1,$2,'suite-v1','answer_score','higher_is_better',800000,10,800000,86400,$3)`, []any{ids["quality"], f.model, f.admin}},
		{`INSERT INTO execution_policy_versions(id,created_by) VALUES($1,$2)`, []any{ids["execution"], f.admin}},
		{`INSERT INTO economics_policy_versions(id,valuation_currency,fx_policy_version_id,min_margin_rate,created_by) VALUES($1,'CNY',$2,0,$3)`, []any{ids["economics"], ids["fx"], f.admin}},
		{`INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES($1,'disclosure',$2::jsonb,$3)`, []any{disclosureID, string(raw), f.admin}},
		{`INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES($1,'transparency','{"actual_model":"disclosed-candidates"}',$2)`, []any{ids["transparency"], f.admin}},
		{`INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
		  SELECT $1,$2,$3,$4,$5,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',900000,0,900000,100,$6,$7,'evidence:k3-a',$8,$6`, []any{evidenceA, physicalA, f.channel, f.version, fixtureProfileVersion, now.Add(-time.Minute), now.Add(time.Hour), f.admin}},
		{`INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
		  SELECT $1,$2,$3,$4,$5,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',850000,0,850000,100,$6,$7,'evidence:k3-b',$8,$6`, []any{evidenceB, physicalB, channelB, versionB, fixtureProfileVersion, now.Add(-time.Minute), now.Add(time.Hour), f.admin}},
	}
	for _, statement := range statements {
		if _, err := f.pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	input := catalog.ServiceOfferInput{Kind: "branded_dynamic", PriceVersionID: priceID, DisclosureVersionID: disclosureID, TaskPolicyVersionID: ids["task"], QualityPolicyVersionID: ids["quality"], EconomicsVersionID: ids["economics"], TransparencyPolicyVersionID: ids["transparency"], ExecutionPolicyVersionID: ids["execution"], ApprovalEvidenceID: "approval:k3-p1"}
	policy := routing.DefaultDynamicPolicy()
	policy.CostPolicy.Mode = "cost_first"
	policy.CostPolicy.UnknownCostPolicy = "deny"
	policy.Stickiness = &routing.StickinessPolicy{Enabled: true, MaxAgeS: 900, BreakOn: []string{"quality", "cost", "health"}}
	revision, offerID, err := catalog.New(f.pool, nil).PublishServiceOffer(ctx, f.admin, f.model, baseRevision, []catalog.BindingInput{
		{ChannelID: f.channel, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 10, QualityEvidenceID: evidenceA},
		{ChannelID: channelB, UpstreamModel: k3UpstreamB, Priority: 2, Weight: 1, MaxInflight: 10, QualityEvidenceID: evidenceB},
	}, policy, routing.DefaultBreakerConfig(), input)
	if err != nil {
		t.Fatal(err)
	}
	result := k3DynamicFixture{revision: revision, offerID: offerID, disclosureID: disclosureID, evidenceA: evidenceA, evidenceB: evidenceB, physicalA: physicalA, physicalB: physicalB, channelB: channelB, versionB: versionB, credB: credB}
	if err = f.pool.QueryRow(ctx, `SELECT p.id,b.id FROM service_offer_versions o JOIN route_policy_versions p ON p.id=o.route_policy_version_id JOIN model_bindings b ON b.route_policy_version_id=p.id AND b.upstream_model=$1 WHERE o.id=$2`, k3UpstreamA, offerID).Scan(&result.policyID, &result.bindingA); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT b.id FROM service_offer_versions o JOIN model_bindings b ON b.route_policy_version_id=o.route_policy_version_id WHERE o.id=$1 AND b.upstream_model=$2`, offerID, k3UpstreamB).Scan(&result.bindingB); err != nil {
		t.Fatal(err)
	}
	// Known CNY contract costs: DeepSeek is the cheaper primary. Both stay
	// inside the fixture reservation's 120 micro-CNY payment basis so the
	// frozen admission gate admits either candidate.
	low, high := int64(200000), int64(900000)
	meterquote.PublishCost(t, ctx, f.pool, meterquote.CostPrice{ChannelID: f.channel, UpstreamModel: k3UpstreamA, ModelID: f.model, Actor: f.admin, Basis: "contract", Currency: "CNY", InputRate: &low, OutputRate: &low})
	meterquote.PublishCost(t, ctx, f.pool, meterquote.CostPrice{ChannelID: channelB, UpstreamModel: k3UpstreamB, ModelID: f.model, Actor: f.admin, Basis: "contract", Currency: "CNY", InputRate: &high, OutputRate: &high})
	return result
}

func k3AttemptInput(t *testing.T, f *fixture, reservation Reservation, offer k3DynamicFixture, upstream string) AttemptInput {
	t.Helper()
	channel, version, binding, physical, credential := f.channel, f.version, offer.bindingA, offer.physicalA, f.credential
	if upstream == k3UpstreamB {
		channel, version, binding, physical, credential = offer.channelB, offer.versionB, offer.bindingB, offer.physicalB, offer.credB
	}
	cost, err := scanCostQuote(f.pool.QueryRow(f.ctx, currentAttemptCostSQL, channel, upstream, reservation.RequestID), channel, upstream)
	if err != nil {
		t.Fatal(err)
	}
	candidate := routing.CandidateDecision{BindingID: binding, ChannelID: channel, ChannelVersionID: version, PhysicalModelID: physical, UpstreamModel: upstream, Weight: 1, Reason: "selected", CostSnapshot: routing.CostSnapshot{VersionID: cost.VersionID(), Basis: cost.Basis(), Currency: cost.Currency(), Rates: []routing.CostRateSnapshot{}}}
	if cost.Known() {
		expected, err := conservativeCostVector(cost, 100, 20)
		if err != nil {
			t.Fatal(err)
		}
		upper := expected[economics.Currency(cost.Currency())].String()
		candidate.CostSnapshot.UpperAmount = &upper
	}
	raw, _ := json.Marshal([]routing.CandidateDecision{candidate})
	digest := sha256.Sum256(raw)
	decision := &routing.RouteDecision{ID: uuid.NewString(), TenantID: f.tenant, RequestID: reservation.RequestID, Sequence: 1, PolicyVersionID: offer.policyID, SelectedBindingID: binding, SelectedPhysicalModelID: physical, Degradation: "none", AlgorithmVersion: routing.DynamicAlgorithmVersion, Candidates: []routing.CandidateDecision{candidate}, CandidatesDigest: hex.EncodeToString(digest[:])}
	return AttemptInput{TenantID: f.tenant, RequestID: reservation.RequestID, ChannelID: channel, ChannelVersionID: version, CredentialID: credential, UpstreamModel: upstream, BindingID: binding, PhysicalModelID: physical, PolicyVersionID: offer.policyID, Sequence: 1, RouteDecision: decision, CostQuote: &cost}
}

func TestK3DynamicStrictReasoningRejectedBeforeFacts(t *testing.T) {
	f := integration(t)
	offer := publishK3DynamicOffer(t, f)
	in := f.input()
	in.RouteRevision = offer.revision
	in.ReasoningRequired = true
	if _, err := f.store.Reserve(f.ctx, in); err == nil || !strings.Contains(err.Error(), "reasoning_not_supported") {
		t.Fatalf("reasoning request was admitted: %v", err)
	}
	var requests, reservations, snapshots int
	if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM request_records WHERE tenant_id=$1),(SELECT count(*) FROM reservations WHERE tenant_id=$1),(SELECT count(*) FROM request_economics_snapshots WHERE tenant_id=$1)`, f.tenant).Scan(&requests, &reservations, &snapshots); err != nil || requests != 0 || reservations != 0 || snapshots != 0 {
		t.Fatalf("rejected reasoning request left facts: requests=%d reservations=%d snapshots=%d err=%v", requests, reservations, snapshots, err)
	}
	// The same shape without reasoning parameters is admitted with the fixed
	// scenario frozen into the snapshot.
	in.ReasoningRequired = false
	reservation, err := f.store.Reserve(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if reservation.Economics == nil || reservation.Economics.TaskClass() != economics.TaskCodingNonReasoning {
		t.Fatalf("task class=%v economics=%v", reservation.Economics.TaskClass(), reservation.Economics)
	}
}

func TestK3DynamicFixedFullChainOnPrimaryCandidate(t *testing.T) {
	f := integration(t)
	offer := publishK3DynamicOffer(t, f)
	vectorReserveApplication(t, f)
	var canUpdateEvidence, canDeleteEvidence, canExecuteDispatch, canExecuteWithdrawal bool
	if err := f.store.pool.QueryRow(f.ctx, `SELECT has_any_column_privilege('quality_evidence','UPDATE'),
		has_table_privilege('quality_evidence','DELETE'),has_function_privilege('profit_offer_dispatch_guard()','EXECUTE'),
		has_function_privilege('quality_evidence_withdrawal_guard()','EXECUTE')`).Scan(
		&canUpdateEvidence, &canDeleteEvidence, &canExecuteDispatch, &canExecuteWithdrawal,
	); err != nil || canUpdateEvidence || canDeleteEvidence || canExecuteDispatch || canExecuteWithdrawal {
		t.Fatalf("evidence or trigger privileges escaped: update=%v delete=%v dispatch=%v withdrawal=%v err=%v",
			canUpdateEvidence, canDeleteEvidence, canExecuteDispatch, canExecuteWithdrawal, err)
	}
	in := f.input()
	in.RouteRevision = offer.revision
	reservation, err := f.store.Reserve(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := f.store.RecordAttempt(f.ctx, k3AttemptInput(t, f, reservation, offer, k3UpstreamA))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.PrepareDispatch(f.ctx, DispatchInput{TenantID: f.tenant, AttemptID: attempt.ID}); err != nil {
		t.Fatal(err)
	}
	var exposed bool
	if err = f.pool.QueryRow(f.ctx, `SELECT expose_to_customer FROM physical_models WHERE id=$1`, offer.physicalA).Scan(&exposed); err != nil || !exposed {
		t.Fatalf("primary candidate not customer-visible: exposed=%v err=%v", exposed, err)
	}
	if _, err = f.store.RecordFinalization(f.ctx, FinalizationInput{TenantID: f.tenant, RequestID: reservation.RequestID, AttemptID: attempt.ID, Source: "gateway", SourceEventID: uuid.NewString(), Usage: Usage{Status: "confirmed_final", InputTokens: 1, OutputTokens: 1, TotalTokens: 2}, ProtocolOutcome: "completed", TransportEndReason: "done", DeliveryStage: "content", ContentWritten: true}); err != nil {
		t.Fatal(err)
	}
	settled, err := f.store.Settle(f.ctx, SettleInput{TenantID: f.tenant, RequestID: reservation.RequestID})
	if err != nil {
		t.Fatal(err)
	}
	if settled.ChargedAmount != reservation.Amount || settled.Reason != "charged_fixed_full_reservation" {
		t.Fatalf("k3 fixed full settlement=%+v reservation=%d", settled, reservation.Amount)
	}
	again, err := f.store.Settle(f.ctx, SettleInput{TenantID: f.tenant, RequestID: reservation.RequestID})
	if err != nil || again.ID != settled.ID || again.JournalID != settled.JournalID {
		t.Fatalf("repeated settlement did not return the original K3 charge: %v", err)
	}
	// A withdrawn candidate evidence blocks dispatch of a fresh attempt.
	next := f.input()
	next.RouteRevision = offer.revision
	next.RequestID = ""
	reservation2, err := f.store.Reserve(f.ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	attempt2, err := f.store.RecordAttempt(f.ctx, k3AttemptInput(t, f, reservation2, offer, k3UpstreamB))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.pool.Exec(f.ctx, `INSERT INTO quality_evidence_withdrawals(evidence_id,withdrawn_by,reason) VALUES($1,$2,'k3 withdraw test')`, offer.evidenceB, f.admin); err != nil {
		t.Fatal(err)
	}
	var databaseError *pgconn.PgError
	if err = f.store.PrepareDispatch(f.ctx, DispatchInput{TenantID: f.tenant, AttemptID: attempt2.ID}); !errors.As(err, &databaseError) || databaseError.Message != "quality evidence is not eligible" {
		t.Fatalf("withdrawn evidence did not reach the dispatch guard: %v", err)
	}
	if _, err = f.store.Release(f.ctx, ReleaseInput{TenantID: f.tenant, RequestID: reservation2.RequestID, Reason: "no_delivery"}); err != nil {
		t.Fatal(err)
	}
}

func TestK3DynamicConflictingFinalizationsKeepOriginalEvidenceAndHold(t *testing.T) {
	f := integration(t)
	offer := publishK3DynamicOffer(t, f)
	vectorReserveApplication(t, f)
	in := f.input()
	in.RouteRevision = offer.revision
	reservation, err := f.store.Reserve(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := f.store.RecordAttempt(f.ctx, k3AttemptInput(t, f, reservation, offer, k3UpstreamA))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.PrepareDispatch(f.ctx, DispatchInput{TenantID: f.tenant, AttemptID: attempt.ID}); err != nil {
		t.Fatal(err)
	}
	first := FinalizationInput{
		ID: uuid.NewString(), TenantID: f.tenant, RequestID: reservation.RequestID, AttemptID: attempt.ID,
		Source: "gateway", SourceEventID: uuid.NewString(), Usage: confirmed(), ProtocolOutcome: "completed",
		TransportEndReason: "done", DeliveryStage: "content", ContentWritten: true, FinishReason: "stop",
	}
	original, err := f.store.RecordFinalization(f.ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	var priced bool
	if err = f.pool.QueryRow(f.ctx, `SELECT cost_status='contract' AND cost_amount>0 AND latest_cost_finalization_id=$2
		FROM upstream_attempts WHERE id=$1`, attempt.ID, first.ID).Scan(&priced); err != nil || !priced {
		t.Fatalf("first finalization did not establish contract cost: priced=%v err=%v", priced, err)
	}

	// A distinct event on the same attempt disagrees before settlement. This
	// must exercise conflicting quantities, not an idempotency-key collision.
	second := first
	second.ID, second.SourceEventID = uuid.NewString(), uuid.NewString()
	second.Usage.OutputTokens++
	second.Usage.TotalTokens++
	_, err = f.store.RecordFinalization(f.ctx, second)
	assertCode(t, err, "metering_conflict")

	candidate, err := json.Marshal(second.Usage)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(candidate)
	var events, originals, conflicts int
	err = f.pool.QueryRow(f.ctx, `SELECT count(*),
		count(*) FILTER (WHERE e.id=$4 AND e.source_event_id=$5 AND c.id IS NULL
			AND meter_event_quantity(e.id,'text_input_token')=$6 AND meter_event_quantity(e.id,'text_output_token')=$7),
		count(*) FILTER (WHERE e.source_event_id=$8 AND c.candidate_canonical=$9 AND c.candidate_digest=$10
			AND meter_event_quantity(e.id,'text_input_token')=$11 AND meter_event_quantity(e.id,'text_output_token')=$12)
		FROM metering_events e LEFT JOIN metering_event_conflicts c ON c.tenant_id=e.tenant_id AND c.event_id=e.id
		WHERE e.tenant_id=$1 AND e.request_id=$2 AND e.attempt_id=$3 AND e.source='gateway'`,
		f.tenant, first.RequestID, attempt.ID, original.EventID, first.SourceEventID, first.Usage.InputTokens, first.Usage.OutputTokens,
		second.SourceEventID, candidate, digest[:], second.Usage.InputTokens, second.Usage.OutputTokens).Scan(&events, &originals, &conflicts)
	if err != nil || events != 2 || originals != 1 || conflicts != 1 {
		t.Fatalf("metering evidence: events=%d originals=%d conflicts=%d err=%v", events, originals, conflicts, err)
	}
	// Check the conflict transaction itself, before any settlement can create a case.
	var pending, unknownCost, originalKept bool
	err = f.pool.QueryRow(f.ctx, `SELECT
		r.billing_status='pending_reconciliation' AND v.status='pending_reconciliation' AND c.state='open' AND c.reason='metering_conflict',
		a.cost_status='unknown' AND a.cost_amount IS NULL AND a.latest_cost_finalization_id IS NULL AND a.latest_cost_correction_id IS NULL,
		r.latest_finalization_id=$4 AND x.event_id=$5 AND (SELECT count(*) FROM finalization_records WHERE request_id=r.id)=1
		FROM request_records r JOIN reservations v ON v.request_id=r.id JOIN reconciliation_cases c ON c.request_id=r.id
		JOIN upstream_attempts a ON a.request_id=r.id JOIN finalization_records x ON x.id=r.latest_finalization_id AND x.attempt_id=a.id
		WHERE r.tenant_id=$1 AND r.id=$2 AND a.id=$3`, f.tenant, first.RequestID, attempt.ID, first.ID, original.EventID).
		Scan(&pending, &unknownCost, &originalKept)
	if err != nil || !pending || !unknownCost || !originalKept {
		t.Fatalf("conflict state: pending=%v unknownCost=%v originalKept=%v err=%v", pending, unknownCost, originalKept, err)
	}
	for _, mode := range []string{"live", "recovery"} {
		result, err := f.store.Settle(f.ctx, SettleInput{TenantID: f.tenant, RequestID: first.RequestID, Mode: mode})
		if err != nil || result.Status != "pending_reconciliation" || result.Reason != "metering_conflict" ||
			result.ChargedAmount != 0 || result.ID != "" || result.JournalID != "" {
			t.Fatalf("%s settlement of disputed K3 usage: %+v err=%v", mode, result, err)
		}
	}
	var settlements int
	var held, spent Money
	err = f.pool.QueryRow(f.ctx, `SELECT held,spent,(SELECT count(*) FROM settlements WHERE tenant_id=$1 AND request_id=$2)
		FROM api_keys WHERE tenant_id=$1 AND id=$3`, f.tenant, first.RequestID, f.key).Scan(&held, &spent, &settlements)
	if err != nil || held <= 0 || held != reservation.Amount || spent != 0 || settlements != 0 {
		t.Fatalf("conflict funds: held=%d spent=%d settlements=%d err=%v", held, spent, settlements, err)
	}
	f.wallet(t, 1000-reservation.Amount, reservation.Amount)
	f.check(t)
}

func TestK3DynamicUnknownCostRejected(t *testing.T) {
	f := integration(t)
	offer := publishK3DynamicOffer(t, f)
	// An unknown quote effective at the database's current instant supersedes
	// the alternative candidate's known contract rates. unknown_cost_policy=deny
	// must refuse the attempt and persist nothing.
	var now time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	meterquote.PublishCost(t, f.ctx, f.pool, meterquote.CostPrice{ChannelID: offer.channelB, UpstreamModel: k3UpstreamB, ModelID: f.model, Actor: f.admin, Basis: "unknown", Currency: "CNY", EffectiveAt: now.UTC()})
	in := f.input()
	in.RouteRevision = offer.revision
	reservation, err := f.store.Reserve(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	input := k3AttemptInput(t, f, reservation, offer, k3UpstreamB)
	if _, err = f.store.RecordAttempt(f.ctx, input); err == nil || !strings.Contains(err.Error(), "cost_unknown") {
		t.Fatalf("unknown candidate cost was accepted: %v", err)
	}
	var count int
	if err = f.pool.QueryRow(f.ctx, `SELECT count(*) FROM upstream_attempts WHERE tenant_id=$1 AND request_id=$2`, f.tenant, reservation.RequestID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rejected attempt persisted: count=%d err=%v", count, err)
	}
	// The primary candidate still carries a known quote and completes the chain.
	attempt, err := f.store.RecordAttempt(f.ctx, k3AttemptInput(t, f, reservation, offer, k3UpstreamA))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.PrepareDispatch(f.ctx, DispatchInput{TenantID: f.tenant, AttemptID: attempt.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestK3DynamicLegacyPlainRevisionRejectsNewRequests(t *testing.T) {
	f := integration(t)
	offer := publishK3DynamicOffer(t, f)
	// Prior releases allowed a model to point back at its plain bootstrap
	// route. Exercise the persisted condition without invoking the new guard.
	if _, err := f.pool.Exec(f.ctx, "UPDATE models SET active_revision=$2 WHERE id=$1", f.model, offer.revision-1); err != nil {
		t.Fatal(err)
	}
	in := f.input()
	in.RouteRevision = offer.revision - 1
	if _, err := f.store.Reserve(f.ctx, in); err == nil || !strings.Contains(err.Error(), "offer_inactive") {
		t.Errorf("plain route admitted a managed request or returned wrong rejection: %v", err)
	}
	var facts int
	if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM request_records WHERE id=$1)
		+ (SELECT count(*) FROM reservations WHERE request_id=$1)
		+ (SELECT count(*) FROM request_economics_snapshots WHERE request_id=$1)
		+ (SELECT count(*) FROM upstream_attempts WHERE request_id=$1)`, in.RequestID).Scan(&facts); err != nil || facts != 0 {
		t.Fatalf("unprotected admission left %d facts: %v", facts, err)
	}
}

func TestK3DynamicWithdrawalBlocksPreparedAttemptAndNewReserve(t *testing.T) {
	f := integration(t)
	offer := publishK3DynamicOffer(t, f)
	in := f.input()
	in.RouteRevision = offer.revision
	hold, err := f.store.Reserve(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := f.store.RecordAttempt(f.ctx, k3AttemptInput(t, f, hold, offer, k3UpstreamA))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(f.ctx, `UPDATE service_offer_states SET state='withdrawn',revision=revision+1,updated_by=$1 WHERE offer_version_id=$2`, f.admin, offer.offerID); err != nil {
		t.Fatal(err)
	}
	var databaseError *pgconn.PgError
	if err = f.store.PrepareDispatch(f.ctx, DispatchInput{TenantID: f.tenant, AttemptID: attempt.ID}); !errors.As(err, &databaseError) || databaseError.Message != "service offer is not active for dispatch" {
		t.Fatalf("missing K3 withdrawal dispatch rejection: %v", err)
	}
	next := f.input()
	next.RouteRevision = offer.revision
	if _, err = f.store.Reserve(f.ctx, next); err == nil || !strings.Contains(err.Error(), "offer_inactive") {
		t.Fatalf("missing K3 withdrawal admission rejection: %v", err)
	}
	if _, err = f.store.Release(f.ctx, ReleaseInput{TenantID: f.tenant, RequestID: hold.RequestID, Reason: "no_delivery"}); err != nil {
		t.Fatal(err)
	}
}
