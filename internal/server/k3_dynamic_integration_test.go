package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/routing"
	"github.com/moni-ai/moni-aigate/internal/testsupport/meterquote"
)

// publishGatewayK3Offer provisions the real k3-dynamic logical product on an
// existing gateway fixture: two direct candidates on the fixture channel, the
// rule-line disclosure, and known CNY costs.
func publishGatewayK3Offer(t *testing.T, f *gatewayFixture) int64 {
	t.Helper()
	return publishGatewayK3OfferWithStickiness(t, f, nil)
}

func publishGatewayK3OfferWithStickiness(t *testing.T, f *gatewayFixture, stickiness *routing.StickinessPolicy) int64 {
	t.Helper()
	ctx := context.Background()
	var operator, channel, version string
	if err := f.pool.QueryRow(ctx, `SELECT u.id FROM users u WHERE u.platform_role='finance_operator'`).Scan(&operator); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT id,current_version FROM channels WHERE name='upstream-0'`).Scan(&channel, &version); err != nil {
		t.Fatal(err)
	}
	// The chat protocol whitelist rejects reasoning parameter names at parse
	// time, so the strict offer gate below fires for profiles that admit them
	// (protocol-independent defense at Reserve).
	profile := &provider.Profile{Model: "k3-dynamic", Protocol: provider.ProtocolChat, InputTokenUpperBound: 100, ContextLimit: 120, OutputLimit: 20, DefaultOutputLimit: 20, UsageSemantics: "final"}
	model, err := f.server.Catalog.CreateModel(ctx, operator, catalog.ModelInput{PublicName: "k3-dynamic", Profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `INSERT INTO tenant_model_grants(tenant_id,model_id) VALUES($1,$2)`, f.tenant, model); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE api_keys SET scopes=array_append(scopes,$1) WHERE tenant_id=$2`, model, f.tenant); err != nil {
		t.Fatal(err)
	}
	meterquote.PublishDefaultPrice(t, ctx, f.pool, meterquote.DefaultPrice{ModelID: model, Actor: operator, InputRate: 1000000, OutputRate: 1000000, EffectiveAt: time.Now().Add(-time.Hour)})
	expose := true
	if _, err = f.server.Catalog.PublishDynamic(ctx, operator, model, 0, []catalog.BindingInput{
		{ChannelID: channel, UpstreamModel: "deepseek-chat", Priority: 1, Weight: 1, MaxInflight: 4, ExposeToCustomer: &expose},
		{ChannelID: channel, UpstreamModel: "glm-4.7-air", Priority: 1, Weight: 1, MaxInflight: 4, ExposeToCustomer: &expose},
	}, routing.DefaultDynamicPolicy(), catalog.ReleaseTestOnly); err != nil {
		t.Fatal(err)
	}
	var physicalA, physicalB, price, profileVersion string
	if err = f.pool.QueryRow(ctx, `SELECT profile_version FROM models WHERE id=$1`, model).Scan(&profileVersion); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT id FROM physical_models WHERE logical_model_id=$1 AND upstream_model='deepseek-chat'`, model).Scan(&physicalA); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT id FROM physical_models WHERE logical_model_id=$1 AND upstream_model='glm-4.7-air'`, model).Scan(&physicalB); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT id FROM price_versions WHERE model_id=$1 ORDER BY effective_at DESC,created_at DESC,id DESC LIMIT 1`, model).Scan(&price); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, name := range []string{"fx", "task", "quality", "execution", "economics", "transparency"} {
		ids[name] = uuid.NewString()
	}
	disclosureID, evidenceA, evidenceB := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)
	disclosure := map[string]any{
		"format":    "k3_dynamic_rules_v1",
		"product":   "k3-dynamic",
		"statement": "多模型动态服务：并非固定 K3；请求由下列已公布候选实际承载。",
		"scenario":  "coding_non_reasoning",
		"candidates": []map[string]any{
			{"upstream_model": "deepseek-chat", "label": "DeepSeek Chat", "note": "首选", "primary": true},
			{"upstream_model": "glm-4.7-air", "label": "GLM 4.7 Air", "note": "备选", "primary": false},
		},
		"rules": []map[string]any{
			{"when": "任务是「编码（非推理）」", "target": "deepseek-chat"},
			{"when": "首选候选熔断或不可用", "target": "glm-4.7-air"},
		},
		"quality_floor":      map[string]any{"suite_version": "suite-v1", "metric": "answer_score", "direction": "higher_is_better", "threshold_micro": 800000},
		"settlement":         "fixed_full_reservation",
		"cache":              "disabled",
		"max_outer_attempts": 1,
		"degradation":        "none",
		"reasoning":          "rejected",
	}
	raw, err := json.Marshal(disclosure)
	if err != nil {
		t.Fatal(err)
	}
	sorted := []string{physicalA, physicalB}
	if sorted[0] > sorted[1] {
		sorted[0], sorted[1] = sorted[1], sorted[0]
	}
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO fx_policy_versions(id,valuation_currency,source,quoted_at,valid_until,created_by) VALUES($1,'CNY','gateway-k3',$2,$3,$4)`, []any{ids["fx"], now.Add(-time.Hour), now.Add(time.Hour), operator}},
		{`INSERT INTO task_policy_versions(id,logical_model_id,taxonomy_version,default_task_class,allowed_hints,class_candidates,unknown_action,created_by) VALUES($1,$2,'task-v1','coding_non_reasoning','{}',$3,'deny',$4)`, []any{ids["task"], model, map[string][]string{"coding_non_reasoning": sorted, "unknown": {}}, operator}},
		{`INSERT INTO quality_policy_versions(id,logical_model_id,suite_version,metric,direction,threshold_micro,min_sample_count,min_confidence_lower_bound_micro,max_age_seconds,created_by) VALUES($1,$2,'suite-v1','answer_score','higher_is_better',800000,10,800000,86400,$3)`, []any{ids["quality"], model, operator}},
		{`INSERT INTO execution_policy_versions(id,created_by) VALUES($1,$2)`, []any{ids["execution"], operator}},
		{`INSERT INTO economics_policy_versions(id,valuation_currency,fx_policy_version_id,min_margin_rate,created_by) VALUES($1,'CNY',$2,0,$3)`, []any{ids["economics"], ids["fx"], operator}},
		{`INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES($1,'disclosure',$2::jsonb,$3)`, []any{disclosureID, string(raw), operator}},
		{`INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES($1,'transparency','{"actual_model":"disclosed-candidates"}',$2)`, []any{ids["transparency"], operator}},
		{`INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
		  SELECT $1,$2,$3,$4,$5,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',900000,0,900000,100,$6,$7,'evidence:k3-gw-a',$8,$6 FROM physical_models WHERE logical_model_id=$9 AND upstream_model='deepseek-chat'`, []any{evidenceA, physicalA, channel, version, profileVersion, now.Add(-time.Minute), now.Add(time.Hour), operator, model}},
		{`INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
		  SELECT $1,$2,$3,$4,$5,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',850000,0,850000,100,$6,$7,'evidence:k3-gw-b',$8,$6 FROM physical_models WHERE logical_model_id=$9 AND upstream_model='glm-4.7-air'`, []any{evidenceB, physicalB, channel, version, profileVersion, now.Add(-time.Minute), now.Add(time.Hour), operator, model}},
	}
	for _, statement := range statements {
		if _, err := f.pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	low, high := int64(200000), int64(900000)
	meterquote.PublishCost(t, ctx, f.pool, meterquote.CostPrice{ChannelID: channel, UpstreamModel: "deepseek-chat", ModelID: model, Actor: operator, Basis: "contract", Currency: "CNY", InputRate: &low, OutputRate: &low})
	meterquote.PublishCost(t, ctx, f.pool, meterquote.CostPrice{ChannelID: channel, UpstreamModel: "glm-4.7-air", ModelID: model, Actor: operator, Basis: "contract", Currency: "CNY", InputRate: &high, OutputRate: &high})
	offer := catalog.ServiceOfferInput{Kind: "branded_dynamic", PriceVersionID: price, DisclosureVersionID: disclosureID, TaskPolicyVersionID: ids["task"], QualityPolicyVersionID: ids["quality"], EconomicsVersionID: ids["economics"], TransparencyPolicyVersionID: ids["transparency"], ExecutionPolicyVersionID: ids["execution"], ApprovalEvidenceID: "approval:k3-gateway"}
	policy := routing.DefaultDynamicPolicy()
	policy.Stickiness = stickiness
	policy.CostPolicy.Mode = "cost_first"
	policy.CostPolicy.UnknownCostPolicy = "deny"
	revision, _, err := f.server.Catalog.PublishServiceOffer(ctx, operator, model, 1, []catalog.BindingInput{
		{ChannelID: channel, UpstreamModel: "deepseek-chat", Priority: 1, Weight: 1, MaxInflight: 4, QualityEvidenceID: evidenceA},
		{ChannelID: channel, UpstreamModel: "glm-4.7-air", Priority: 1, Weight: 1, MaxInflight: 4, QualityEvidenceID: evidenceB},
	}, policy, routing.DefaultBreakerConfig(), offer)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func k3GatewayPost(t *testing.T, f *gatewayFixture, session string, extra map[string]any) *http.Response {
	t.Helper()
	body := map[string]any{"model": "k3-dynamic", "messages": []map[string]string{{"role": "user", "content": "hello"}}, "max_tokens": 20, "stream": false}
	for key, value := range extra {
		body[key] = value
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequestWithContext(context.Background(), http.MethodPost, f.http.URL+"/v1/chat/completions", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+f.token)
	if session != "" {
		r.Header.Set("X-Moni-Session", session)
	}
	response, err := f.http.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

// k3GatewayUpstream answers any disclosed candidate model with the standard
// completion body; only the authorization translation is asserted.
func k3GatewayUpstream(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "Bearer local-fixture-secret" {
			t.Errorf("provider authorization was not translated: %q", a)
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("upstream JSON: %v", err)
		}
		if body.Model != "deepseek-chat" && body.Model != "glm-4.7-air" {
			t.Errorf("unexpected disclosed candidate model %q", body.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, gatewayJSON)
	}
}

func TestK3DynamicGatewayEchoAndStrictReasoning(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{k3GatewayUpstream(t)}, nil)
	publishGatewayK3Offer(t, f)
	response := k3GatewayPost(t, f, "", nil)
	if response.StatusCode != 200 {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("k3 request status=%d body=%s", response.StatusCode, body)
	}
	var completion struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(response.Body).Decode(&completion); err != nil {
		t.Fatal(err)
	}
	if completion.Model != "k3-dynamic" {
		t.Fatalf("response model=%q want k3-dynamic", completion.Model)
	}
	// cost_first ordering selected the cheaper disclosed primary.
	var upstream string
	if err := f.pool.QueryRow(context.Background(), `SELECT a.upstream_model FROM upstream_attempts a JOIN request_records r ON r.id=a.request_id JOIN models m ON m.id=r.model_id WHERE m.public_name='k3-dynamic' ORDER BY a.created_at DESC LIMIT 1`).Scan(&upstream); err != nil || upstream != "deepseek-chat" {
		t.Fatalf("cost_first selected upstream=%q err=%v", upstream, err)
	}
	// The customer-facing request row exposes the disclosed physical model and
	// the service tier; the fixed scenario never records a tier change.
	var physical, tier string
	var exposed bool
	if err := f.pool.QueryRow(context.Background(), `SELECT pm.id,pm.capability->>'quality_tier',pm.expose_to_customer FROM route_decisions d JOIN physical_models pm ON pm.id=d.selected_physical_model_id WHERE d.request_id=(SELECT r.id FROM request_records r JOIN models m ON m.id=r.model_id WHERE m.public_name='k3-dynamic' ORDER BY r.created_at DESC LIMIT 1)`).Scan(&physical, &tier, &exposed); err != nil {
		t.Fatal(err)
	}
	if !exposed || tier != "standard" {
		t.Fatalf("candidate exposure=%v tier=%s", exposed, tier)
	}
	// A reasoning parameter is refused before any admission fact exists. The
	// chat whitelist answers unsupported_parameter at parse time; the
	// offer-authoritative reasoning_not_supported gate at Reserve is covered by
	// the billing-level K3 tests.
	rejected := k3GatewayPost(t, f, "", map[string]any{"reasoning_effort": "high"})
	if rejected.StatusCode != 400 {
		body, _ := io.ReadAll(rejected.Body)
		t.Fatalf("reasoning request status=%d body=%s", rejected.StatusCode, body)
	}
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rejected.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error.Code != "unsupported_parameter" {
		t.Fatalf("rejection code=%q", envelope.Error.Code)
	}
	var facts int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM request_records WHERE model_id=(SELECT id FROM models WHERE public_name='k3-dynamic')`).Scan(&facts); err != nil || facts != 1 {
		t.Fatalf("rejected reasoning request changed k3 facts: count=%d err=%v", facts, err)
	}
	var degradation string
	if err := f.pool.QueryRow(context.Background(), `SELECT degradation FROM route_decisions ORDER BY created_at DESC LIMIT 1`).Scan(&degradation); err != nil || degradation != "none" {
		t.Fatalf("degradation=%q err=%v", degradation, err)
	}
}

func TestK3DynamicDetachedRouteUnavailable(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{func(http.ResponseWriter, *http.Request) {
		t.Error("detached offer reached the provider")
	}}, nil)
	previous := publishGatewayK3Offer(t, f) - 1
	if _, err := f.pool.Exec(t.Context(), `UPDATE models SET active_revision=$1 WHERE public_name='k3-dynamic'`, previous); err != nil {
		t.Fatal(err)
	}
	response := k3GatewayPost(t, f, "", nil)
	var result struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil || response.StatusCode != http.StatusServiceUnavailable || result.Error.Code != "offer_inactive" {
		t.Errorf("detached offer: status=%d code=%s error=%v", response.StatusCode, result.Error.Code, err)
	}
	var requests int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM request_records r JOIN models m ON m.id=r.model_id WHERE m.public_name='k3-dynamic'`).Scan(&requests); err != nil || requests != 0 {
		t.Errorf("detached offer admitted %d requests: %v", requests, err)
	}
}
