package catalog_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/routing"
	"github.com/moni-ai/moni-aigate/internal/testsupport/meterquote"
	"github.com/moni-ai/moni-aigate/migrations"
)

// k3Fixture is a dedicated two-candidate branded_dynamic topology: the logical
// product k3-dynamic with direct mock candidates deepseek-chat (cheaper
// primary) and glm-4.7-air on separate channels.
type k3Fixture struct {
	pool  *pgxpool.Pool
	ctx   context.Context
	admin string
	model string
	chA   string
	chB   string
	verA  string
	verB  string
	physA string
	physB string
	prof  string
	offer k3OfferFixture
}

type k3OfferFixture struct {
	revision             int64
	offerID              string
	priceID              string
	disclosureID         string
	evidenceA, evidenceB string
}

const k3UpstreamA = "deepseek-chat"
const k3UpstreamB = "glm-4.7-air"

func k3DB(t *testing.T) *k3Fixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required for real service-offer disclosure tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "k3_disclosure_" + uuid.NewString()[:8]
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	var pool *pgxpool.Pool
	if pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	if err = migrations.ApplyCurrent(ctx, pool); err != nil {
		t.Fatal(err)
	}
	f := &k3Fixture{pool: pool, ctx: ctx, admin: uuid.NewString(), model: uuid.NewString(), chA: uuid.NewString(), chB: uuid.NewString(), verA: uuid.NewString(), verB: uuid.NewString(), prof: uuid.NewString()}
	if _, err = pool.Exec(ctx, `INSERT INTO users(id,email,password_hash,platform_role) VALUES($1,$2,'fixture','admin')`, f.admin, f.admin+"@fixture.invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `SELECT meter_insert_text_model($1,'k3-dynamic',$2,$3)`, f.model, `{"version":"`+f.prof+`","model":"k3-dynamic","protocol":"openai_chat","input_token_upper_bound":100,"context_limit":120,"output_limit":20,"default_output_limit":20,"output_limit_field":"max_tokens"}`, f.prof); err != nil {
		t.Fatal(err)
	}
	meterquote.PublishDefaultPrice(t, ctx, pool, meterquote.DefaultPrice{ModelID: f.model, Actor: f.admin, InputRate: 1000000, OutputRate: 1000000, EffectiveAt: time.Now().UTC().Add(-time.Hour)})
	for _, channel := range []struct{ id, version, name string }{{f.chA, f.verA, "mock-deepseek"}, {f.chB, f.verB, "mock-glm"}} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO channels(id,name,current_version) VALUES($1,$2,$3)`, channel.id, channel.name, channel.version); err != nil {
			t.Fatal(err)
		}
		var credential string
		if err = tx.QueryRow(ctx, `INSERT INTO channel_credentials(id,channel_id,secret_ciphertext) VALUES($1,$2,'fixture-secret') RETURNING id`, uuid.NewString(), channel.id).Scan(&credential); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO channel_versions(id,channel_id,base_url,credential_id) VALUES($1,$2,'https://mock.invalid',$3)`, channel.version, channel.id, credential); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO channel_version_credentials(channel_version_id,channel_id,credential_id,position,label,weight,max_inflight) SELECT $1,$2,id,1,'primary',1,1000 FROM channel_credentials WHERE channel_id=$2 LIMIT 1`, channel.version, channel.id); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Revision 1 is the plain test-only route that creates the shared physical
	// models with customer-facing exposure; the offer publish then reuses them.
	expose := true
	if _, err = catalog.New(pool, nil).PublishDynamic(ctx, f.admin, f.model, 0, []catalog.BindingInput{
		{ChannelID: f.chA, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 4, ExposeToCustomer: &expose},
		{ChannelID: f.chB, UpstreamModel: k3UpstreamB, Priority: 2, Weight: 1, MaxInflight: 4, ExposeToCustomer: &expose},
	}, routing.DefaultDynamicPolicy(), catalog.ReleaseTestOnly); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT id FROM physical_models WHERE logical_model_id=$1 AND upstream_model=$2`, f.model, k3UpstreamA).Scan(&f.physA); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT id FROM physical_models WHERE logical_model_id=$1 AND upstream_model=$2`, f.model, k3UpstreamB).Scan(&f.physB); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT id FROM price_versions WHERE model_id=$1 ORDER BY effective_at DESC,created_at DESC LIMIT 1`, f.model).Scan(&f.offer.priceID); err != nil {
		t.Fatal(err)
	}
	return f
}

func k3DisclosureJSON(t *testing.T, mutate func(map[string]any)) string {
	t.Helper()
	body := map[string]any{
		"format":    "k3_dynamic_rules_v1",
		"product":   "k3-dynamic",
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
	if mutate != nil {
		mutate(body)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (f *k3Fixture) publish(t *testing.T, mutate func(map[string]any), policy routing.DynamicPolicy, bindings []catalog.BindingInput) (int64, string, error) {
	t.Helper()
	return f.publishAt(t, 1, mutate, policy, bindings)
}

func (f *k3Fixture) publishAt(t *testing.T, expected int64, mutate func(map[string]any), policy routing.DynamicPolicy, bindings []catalog.BindingInput) (int64, string, error) {
	t.Helper()
	ids := map[string]string{}
	for _, name := range []string{"fx", "task", "quality", "execution", "economics", "transparency"} {
		ids[name] = uuid.NewString()
	}
	f.offer.disclosureID, f.offer.evidenceA, f.offer.evidenceB = uuid.NewString(), uuid.NewString(), uuid.NewString()
	sortedModels := []string{f.physA, f.physB}
	sort.Strings(sortedModels)
	now := time.Now().UTC().Truncate(time.Microsecond)
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO fx_policy_versions(id,valuation_currency,source,quoted_at,valid_until,created_by) VALUES($1,'CNY','fixture:conservative',$2,$3,$4)`, []any{ids["fx"], now.Add(-time.Hour), now.Add(24 * time.Hour), f.admin}},
		{`INSERT INTO task_policy_versions(id,logical_model_id,taxonomy_version,default_task_class,allowed_hints,class_candidates,unknown_action,created_by) VALUES($1,$2,'task-v1','coding_non_reasoning','{}',$3,'deny',$4)`, []any{ids["task"], f.model, map[string][]string{"coding_non_reasoning": sortedModels, "unknown": {}}, f.admin}},
		{`INSERT INTO quality_policy_versions(id,logical_model_id,suite_version,metric,direction,threshold_micro,min_sample_count,min_confidence_lower_bound_micro,max_age_seconds,created_by) VALUES($1,$2,'suite-v1','answer_score','higher_is_better',800000,10,800000,86400,$3)`, []any{ids["quality"], f.model, f.admin}},
		{`INSERT INTO execution_policy_versions(id,created_by) VALUES($1,$2)`, []any{ids["execution"], f.admin}},
		{`INSERT INTO economics_policy_versions(id,valuation_currency,fx_policy_version_id,min_margin_rate,created_by) VALUES($1,'CNY',$2,0,$3)`, []any{ids["economics"], ids["fx"], f.admin}},
		{`INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES($1,'disclosure',$2::jsonb,$3)`, []any{f.offer.disclosureID, k3DisclosureJSON(t, mutate), f.admin}},
		{`INSERT INTO service_offer_documents(id,kind,body,created_by) VALUES($1,'transparency','{"actual_model":"disclosed-candidates"}',$2)`, []any{ids["transparency"], f.admin}},
		{`INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
		  SELECT $1,$2,$3,$4,$5,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',900000,0,900000,100,$6,$7,'evidence:k3-a',$8,$6 FROM physical_models WHERE logical_model_id=$9 AND upstream_model=$10`, []any{f.offer.evidenceA, f.physA, f.chA, f.verA, f.prof, now.Add(-time.Minute), now.Add(time.Hour), f.admin, f.model, k3UpstreamA}},
		{`INSERT INTO quality_evidence(id,physical_model_id,channel_id,channel_version_id,execution_profile_version,deployment_revision,model_revision,task_class,suite_version,rubric_version,judge_version,metric,protocol,tools_scope,language_scope,reasoning_scope,score_micro,uncertainty_micro,confidence_lower_bound_micro,sample_count,observed_at,valid_until,evidence_ref,approved_by,approved_at)
		  SELECT $1,$2,$3,$4,$5,'deployment-v1','model-v1','coding_non_reasoning','suite-v1','rubric-v1','judge-v1','answer_score','openai_chat','none','any','none',850000,0,850000,100,$6,$7,'evidence:k3-b',$8,$6 FROM physical_models WHERE logical_model_id=$9 AND upstream_model=$10`, []any{f.offer.evidenceB, f.physB, f.chB, f.verB, f.prof, now.Add(-time.Minute), now.Add(time.Hour), f.admin, f.model, k3UpstreamB}},
	}
	for _, statement := range statements {
		if _, err := f.pool.Exec(f.ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	if bindings == nil {
		bindings = []catalog.BindingInput{
			{ChannelID: f.chA, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 4, QualityEvidenceID: f.offer.evidenceA},
			{ChannelID: f.chB, UpstreamModel: k3UpstreamB, Priority: 2, Weight: 1, MaxInflight: 4, QualityEvidenceID: f.offer.evidenceB},
		}
	}
	if policy == (routing.DynamicPolicy{}) {
		policy = routing.DefaultDynamicPolicy()
		policy.CostPolicy.Mode = "cost_first"
		policy.CostPolicy.UnknownCostPolicy = "deny"
	}
	input := catalog.ServiceOfferInput{Kind: "branded_dynamic", PriceVersionID: f.offer.priceID, DisclosureVersionID: f.offer.disclosureID, TaskPolicyVersionID: ids["task"], QualityPolicyVersionID: ids["quality"], EconomicsVersionID: ids["economics"], TransparencyPolicyVersionID: ids["transparency"], ExecutionPolicyVersionID: ids["execution"], ApprovalEvidenceID: "approval:k3-p1"}
	return catalog.New(f.pool, nil).PublishServiceOffer(f.ctx, f.admin, f.model, expected, bindings, policy, routing.DefaultBreakerConfig(), input)
}

func TestK3DynamicDisclosureValidatesAgainstRoute(t *testing.T) {
	f := k3DB(t)
	revision, offerID, err := f.publish(t, nil, routing.DynamicPolicy{}, nil)
	if err != nil {
		t.Fatalf("valid k3_dynamic_rules_v1 disclosure was rejected: %v", err)
	}
	var state, kind string
	if err = f.pool.QueryRow(f.ctx, `SELECT st.state,o.kind FROM service_offer_versions o JOIN service_offer_states st ON st.offer_version_id=o.id WHERE o.id=$1`, offerID).Scan(&state, &kind); err != nil || state != "test_active" || kind != "branded_dynamic" {
		t.Fatalf("offer state=%s kind=%s err=%v", state, kind, err)
	}
	if revision != 2 {
		t.Fatalf("offer revision=%d want 2", revision)
	}
	var bindings int
	if err = f.pool.QueryRow(f.ctx, `SELECT count(*) FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id JOIN service_offer_versions o ON o.route_policy_version_id=p.id WHERE o.id=$1`, offerID).Scan(&bindings); err != nil || bindings != 2 {
		t.Fatalf("bindings=%d err=%v", bindings, err)
	}
}

func TestRouteEditorRejectsActiveServiceOffer(t *testing.T) {
	fixture := k3DB(t)
	revision, _, err := fixture.publish(t, nil, routing.DynamicPolicy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	bindings := []catalog.BindingInput{{ChannelID: fixture.chA, UpstreamModel: k3UpstreamA, Weight: 2, MaxInflight: 4}}
	if _, err = catalog.New(fixture.pool, nil).EditRouteBindings(fixture.ctx, fixture.admin, fixture.model, revision, bindings, routing.DefaultCostPolicy()); !errors.Is(err, catalog.ErrRouteEditManaged) {
		t.Fatalf("active service offer was not rejected: %v", err)
	}
	var active, latest int64
	if err = fixture.pool.QueryRow(fixture.ctx, `SELECT m.active_revision,(SELECT max(p.revision) FROM route_policy_versions p WHERE p.model_id=m.id) FROM models m WHERE m.id=$1`, fixture.model).Scan(&active, &latest); err != nil || active != revision || latest != revision {
		t.Fatalf("rejected edit changed routing: active=%d latest=%d err=%v", active, latest, err)
	}
}

func TestK3DynamicPublishRejectsDisclosureMismatch(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"format", func(b map[string]any) { b["format"] = "k3_dynamic_rules_v2" }},
		{"unknown_key", func(b map[string]any) { b["pricing"] = map[string]any{"internal": true} }},
		{"product", func(b map[string]any) { b["product"] = "k4-dynamic" }},
		{"statement_honesty", func(b map[string]any) { b["statement"] = "固定 K3 模型服务。" }},
		{"scenario", func(b map[string]any) { b["scenario"] = "general_chat" }},
		{"quality_floor", func(b map[string]any) {
			b["quality_floor"] = map[string]any{"suite_version": "suite-v1", "metric": "answer_score", "direction": "higher_is_better", "threshold_micro": 700000}
		}},
		{"settlement", func(b map[string]any) { b["settlement"] = "charged_usage" }},
		{"cache", func(b map[string]any) { b["cache"] = "enabled" }},
		{"outer_attempts", func(b map[string]any) { b["max_outer_attempts"] = 2 }},
		{"degradation", func(b map[string]any) { b["degradation"] = "tier_changed" }},
		{"reasoning", func(b map[string]any) { b["reasoning"] = "allowed" }},
		{"missing_candidate", func(b map[string]any) {
			b["candidates"] = []map[string]any{{"upstream_model": k3UpstreamA, "label": "DeepSeek Chat", "primary": true}}
		}},
		{"extra_candidate", func(b map[string]any) {
			b["candidates"] = append(b["candidates"].([]map[string]any), map[string]any{"upstream_model": "qwen3-coder", "label": "Qwen3 Coder", "primary": false})
		}},
		{"two_primaries", func(b map[string]any) { b["candidates"].([]map[string]any)[1]["primary"] = true }},
		{"no_primary", func(b map[string]any) { b["candidates"].([]map[string]any)[0]["primary"] = false }},
		{"rule_target", func(b map[string]any) { b["rules"] = []map[string]any{{"when": "任务", "target": "qwen3-coder"}} }},
		{"no_rules", func(b map[string]any) { b["rules"] = []map[string]any{} }},
		{"long_label", func(b map[string]any) { b["candidates"].([]map[string]any)[0]["label"] = strings.Repeat("长", 61) }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			f := k3DB(t)
			_, _, err := f.publish(t, testCase.mutate, routing.DynamicPolicy{}, nil)
			if !errors.Is(err, catalog.ErrInvalid) {
				t.Fatalf("mismatched disclosure was published: err=%v", err)
			}
			var count int
			if err = f.pool.QueryRow(f.ctx, `SELECT count(*) FROM service_offer_versions`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("rejected offer persisted: count=%d err=%v", count, err)
			}
			var revision int64
			if err = f.pool.QueryRow(f.ctx, `SELECT active_revision FROM models WHERE id=$1`, f.model).Scan(&revision); err != nil || revision != 1 {
				t.Fatalf("route activation moved on rejected publish: revision=%d err=%v", revision, err)
			}
		})
	}
}

func TestK3DynamicPublishRejectsDegradingShapes(t *testing.T) {
	auto := routing.DefaultDynamicPolicy()
	auto.Scoring.Auto = true
	degrading := routing.DefaultDynamicPolicy()
	degrading.Scoring.AllowDegradation = true
	t.Run("auto_scoring", func(t *testing.T) {
		f := k3DB(t)
		if _, _, err := f.publish(t, nil, auto, nil); !errors.Is(err, catalog.ErrInvalid) {
			t.Fatalf("auto branded_dynamic offer was published: %v", err)
		}
	})
	t.Run("allow_degradation", func(t *testing.T) {
		f := k3DB(t)
		if _, _, err := f.publish(t, nil, degrading, nil); !errors.Is(err, catalog.ErrInvalid) {
			t.Fatalf("degrading branded_dynamic offer was published: %v", err)
		}
	})
	t.Run("single_candidate", func(t *testing.T) {
		f := k3DB(t)
		single := []catalog.BindingInput{{ChannelID: f.chA, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 4, QualityEvidenceID: f.offer.evidenceA}}
		if _, _, err := f.publish(t, nil, routing.DynamicPolicy{}, single); !errors.Is(err, catalog.ErrInvalid) {
			t.Fatalf("single-candidate branded_dynamic offer was published: %v", err)
		}
	})
	t.Run("external_candidate", func(t *testing.T) {
		f := k3DB(t)
		relay := uuid.NewString()
		credential := uuid.NewString()
		version := uuid.NewString()
		tx, err := f.pool.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(f.ctx, `INSERT INTO channels(id,name,current_version) VALUES($1,'relay',$2)`, relay, version); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(f.ctx, `INSERT INTO channel_credentials(id,channel_id,secret_ciphertext) VALUES($1,$2,'fixture-secret')`, credential, relay); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(f.ctx, `INSERT INTO channel_versions(id,channel_id,base_url,credential_id,channel_kind,integration_mode) VALUES($1,$2,'https://relay.invalid',$3,'new_api','external_relay')`, version, relay, credential); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(f.ctx, `INSERT INTO channel_version_credentials(channel_version_id,channel_id,credential_id,position,label,weight,max_inflight) VALUES($1,$2,$3,1,'primary',1,1000)`, version, relay, credential); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(f.ctx); err != nil {
			t.Fatal(err)
		}
		external := []catalog.BindingInput{
			{ChannelID: f.chA, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 4, QualityEvidenceID: f.offer.evidenceA},
			{ChannelID: relay, UpstreamModel: k3UpstreamB, Priority: 2, Weight: 1, MaxInflight: 4, QualityEvidenceID: f.offer.evidenceB},
		}
		if _, _, err := f.publish(t, nil, routing.DynamicPolicy{}, external); !errors.Is(err, catalog.ErrInvalid) {
			t.Fatalf("external branded_dynamic candidate was published: %v", err)
		}
	})
}

func TestK3DynamicPublicDisclosureFollowsOfferState(t *testing.T) {
	f := k3DB(t)
	_, offerID, err := f.publish(t, nil, routing.DynamicPolicy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE models SET public_visible=true WHERE id=$1`, f.model); err != nil {
		t.Fatal(err)
	}
	store := catalog.New(f.pool, nil)
	page, err := store.PublicModels(f.ctx, catalog.PublicCatalogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || page.Data[0].PublicName != "k3-dynamic" {
		t.Fatalf("public page=%+v", page.Data)
	}
	offer := page.Data[0].DynamicOffer
	if offer == nil || offer.Product != "k3-dynamic" || offer.Scenario != "coding_non_reasoning" || len(offer.Candidates) != 2 || len(offer.Rules) != 2 {
		t.Fatalf("dynamic offer=%+v", offer)
	}
	if !offer.Candidates[0].Primary || offer.Candidates[0].UpstreamModel != k3UpstreamA || offer.Candidates[1].UpstreamModel != k3UpstreamB || !strings.Contains(offer.Statement, "并非固定") {
		t.Fatalf("dynamic offer candidates=%+v", offer.Candidates)
	}
	if offer.QualityFloor.Metric != "answer_score" || offer.QualityFloor.ThresholdMicro != 800000 || offer.Settlement != "fixed_full_reservation" || offer.Cache != "disabled" || offer.MaxOuterAttempts != 1 || offer.Degradation != "none" || offer.Reasoning != "rejected" {
		t.Fatalf("dynamic offer contract=%+v", offer)
	}
	if page.Data[0].Pricing.Status != "available" {
		t.Fatalf("k3 price=%+v", page.Data[0].Pricing)
	}
	// A withdrawn offer disappears from the public page; history is unchanged.
	stateUpdate, err := f.pool.Exec(f.ctx, `UPDATE service_offer_states SET state='withdrawn',revision=revision+1,updated_by=$1 WHERE offer_version_id=$2`, f.admin, offerID)
	if err != nil || stateUpdate.RowsAffected() != 1 {
		t.Fatalf("withdrawal updated %d rows err=%v", stateUpdate.RowsAffected(), err)
	}
	page, err = store.PublicModels(f.ctx, catalog.PublicCatalogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || page.Data[0].DynamicOffer != nil {
		t.Fatalf("withdrawn offer still disclosed: %+v", page.Data)
	}
}

func TestK3OrdinaryRouteGuard(t *testing.T) {
	f := k3DB(t)
	store := catalog.New(f.pool, nil)
	revision, offer, err := f.publish(t, nil, routing.DynamicPolicy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	expose := true
	bindings := []catalog.BindingInput{{ChannelID: f.chA, UpstreamModel: k3UpstreamA, Priority: 1, Weight: 1, MaxInflight: 4, ExposeToCustomer: &expose}}
	if _, err = store.ActivateRouteRevision(f.ctx, f.admin, f.model, 1, revision); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("stale activation: %v", err)
	}
	if _, err = store.Publish(f.ctx, f.admin, f.model, 1, bindings); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("stale publication: %v", err)
	}
	var audits int
	if err = f.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_events`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	check := func(current, target int64) {
		t.Helper()
		if got, err := store.ActivateRouteRevision(f.ctx, f.admin, f.model, current, current); err != nil || got != current {
			t.Errorf("idempotent activation: %d %v", got, err)
		}
		if _, err := store.ActivateRouteRevision(f.ctx, f.admin, f.model, current, target); !errors.Is(err, catalog.ErrRouteEditManaged) {
			t.Errorf("ordinary activation: %v", err)
		}
		if _, err := store.Publish(f.ctx, f.admin, f.model, current, bindings); !errors.Is(err, catalog.ErrRouteEditManaged) {
			t.Errorf("ordinary publication: %v", err)
		}
		if _, err := store.EditRouteBindings(f.ctx, f.admin, f.model, current, bindings, routing.DefaultCostPolicy()); !errors.Is(err, catalog.ErrRouteEditManaged) {
			t.Errorf("ordinary edit: %v", err)
		}
		history, _, err := store.ListRouteRevisions(f.ctx, f.model, nil)
		if err != nil || len(history) != 2 {
			t.Fatalf("immutable history: %v rows %v", len(history), err)
		}
		for _, row := range history {
			if !row.OfferManaged || row.Active != (row.Revision == current) {
				t.Errorf("unexpected managed projection for %d", row.Revision)
			}
		}
		var count int
		if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_events`).Scan(&count); err != nil || count != audits {
			t.Errorf("rejected operation wrote audit: %d vs %d %v", count, audits, err)
		}
	}
	check(revision, 1)
	if _, err = f.pool.Exec(f.ctx, `UPDATE service_offer_states SET state='withdrawn',revision=revision+1,updated_by=$1 WHERE offer_version_id=$2`, f.admin, offer); err != nil {
		t.Fatal(err)
	}
	check(revision, 1)
	// Simulate a previously detached model. Ownership survives both withdrawal and rollback.
	if _, err = f.pool.Exec(f.ctx, `UPDATE models SET active_revision=1 WHERE id=$1`, f.model); err != nil {
		t.Fatal(err)
	}
	check(1, revision)
}

func TestK3ActiveRouteDisclosure(t *testing.T) {
	f := k3DB(t)
	// Do not hold a result set open while validating disclosures on the pool.
	cfg := f.pool.Config()
	cfg.MaxConns = 1
	reader, err := pgxpool.NewWithConfig(f.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	store := catalog.New(reader, nil)
	for _, item := range []struct {
		expected  int64
		statement string
	}{{1, "并非固定 K3 A"}, {2, "并非固定 K3 B"}} {
		if _, _, err := f.publishAt(t, item.expected, func(body map[string]any) { body["statement"] = item.statement }, routing.DynamicPolicy{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		revision int64
		want     string
	}{{3, "并非固定 K3 B"}, {2, "并非固定 K3 A"}, {1, ""}} {
		if _, err := f.pool.Exec(f.ctx, `UPDATE models SET public_visible=true,active_revision=$2 WHERE id=$1`, f.model, tc.revision); err != nil {
			t.Fatal(err)
		}
		page, err := store.PublicModels(f.ctx, catalog.PublicCatalogFilter{})
		if err != nil || len(page.Data) != 1 {
			t.Fatalf("public models: %v %v", len(page.Data), err)
		}
		offer := page.Data[0].DynamicOffer
		if tc.want == "" && offer != nil || tc.want != "" && (offer == nil || offer.Statement != tc.want) {
			t.Errorf("wrong disclosure for revision %d: %+v", tc.revision, offer)
		}
	}
}

func TestK3OrdinaryRouteGuardRecognizesPolicyHistory(t *testing.T) {
	f := k3DB(t)
	store := catalog.New(f.pool, nil)
	rows, _, err := store.ListRouteRevisions(f.ctx, f.model, nil)
	if err != nil || len(rows) != 1 || rows[0].OfferManaged {
		t.Fatalf("plain route marked as managed: %v", err)
	}
	// An inactive route with an execution policy already gives ownership to
	// the offer workflow, even if no offer row is available for the revision.
	if _, err = f.pool.Exec(f.ctx, `WITH policy AS (
		INSERT INTO execution_policy_versions(created_by) VALUES ($1) RETURNING id
	),
	route AS (
		INSERT INTO route_policy_versions(model_id,revision,execution_policy_version_id)
		SELECT $2,2,id FROM policy RETURNING id
	)
	INSERT INTO model_bindings(route_policy_version_id,channel_id,channel_version_id,upstream_model,physical_model_id,weight,max_inflight)
	SELECT id,$3,$4,$5,$6,1,4 FROM route`, f.admin, f.model, f.chA, f.verA, k3UpstreamA, f.physA); err != nil {
		t.Fatal(err)
	}
	rows, _, err = store.ListRouteRevisions(f.ctx, f.model, nil)
	if err != nil || len(rows) != 2 || !rows[0].OfferManaged || !rows[1].OfferManaged {
		t.Fatalf("execution policy did not protect model history: %v", err)
	}
	if _, err = store.ActivateRouteRevision(f.ctx, f.admin, f.model, 1, 2); !errors.Is(err, catalog.ErrRouteEditManaged) {
		t.Fatalf("activation on policy-managed model: %v", err)
	}
}
