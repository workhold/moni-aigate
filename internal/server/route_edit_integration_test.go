package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
)

func TestRouteEditorPreservesActivePolicyAndPhysicalBindings(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected provider I/O") })
	path := "/api/platform/models/" + fixture.model + "/bindings"
	call := func(body string, want int, code string) {
		t.Helper()
		status, raw := fixture.call(t, http.MethodPut, path, body, fixture.session, fixture.csrf)
		if status != want || !strings.Contains(string(raw), code) {
			t.Fatalf("publish status=%d want=%d code=%q: %s", status, want, code, raw)
		}
	}
	binding := func(upstream string, weight int, extra string) string {
		return fmt.Sprintf(`{"channel_id":%q,"upstream_model":%q,"priority":1,"weight":%d,"max_inflight":4,"max_input_cost_rate":"1000000","max_output_cost_rate":"3000000"%s}`, fixture.channel, upstream, weight, extra)
	}
	capability := `,"expose_to_customer":true,"capability":{"context_limit":120,"input_upper_bound":100,"output_limit":20,"usage_semantics":"final","modalities":["text"],"quality_tier":"premium","quality_score":0.93,"max_concurrency":7,"supported_parameters":[]}`
	initial := fmt.Sprintf(`{"expected_revision":2,"scoring":{"auto":true,"allow_degradation":true},"quality_floor":"standard","min_margin_rate":123,"stickiness":{"enabled":true,"max_age_s":90,"break_on":["quality"]},"failure_threshold":7,"open_ms":9500,"half_open_tokens":3,"cache_ttl_seconds":120,"bindings":[%s,%s]}`,
		binding("provider-model", 2, ""), binding("other-physical", 3, capability))
	call(initial, http.StatusOK, `"revision":3`)
	status, raw := fixture.call(t, http.MethodGet, "/api/platform/models", "", fixture.session, fixture.csrf)
	if status != http.StatusOK || !strings.Contains(string(raw), `"max_input_cost_rate":"1000000"`) || !strings.Contains(string(raw), `"max_output_cost_rate":"3000000"`) || !strings.Contains(string(raw), `"upstream_model":"other-physical"`) {
		t.Fatalf("editor did not get canonical bindings: %d %s", status, raw)
	}
	version := fmt.Sprintf(`,"expected_channel_version_id":%q`, fixture.version)
	edit := fmt.Sprintf(`{"expected_revision":3,"preserve_existing_policy":true,"cost_policy":{"mode":"cost_first","unknown_cost_policy":"deny"},"bindings":[%s,%s]}`, binding("provider-model", 9, version), binding("other-physical", 11, version))
	call(strings.Replace(edit, `"bindings"`, `"cache_ttl_seconds":0,"bindings"`, 1), http.StatusBadRequest, `"invalid_request"`)
	call(strings.Replace(edit, `"other-physical"`, `"provider-model"`, 1), http.StatusBadRequest, `"invalid_configuration"`)
	call(strings.Replace(edit, `"max_output_cost_rate":"3000000"`, `"max_output_cost_rate":null`, 1), http.StatusBadRequest, `"invalid_configuration"`)
	call(edit, http.StatusOK, `"revision":4`)
	call(edit, http.StatusConflict, `"revision_conflict"`)
	var preserved bool
	err := fixture.pool.QueryRow(context.Background(), `SELECT
		ROW(b.profile_version,b.release_intent,b.scoring,b.quality_floor,b.min_margin_rate,b.stickiness,b.failure_threshold,b.open_ms,b.half_open_tokens,b.cache_ttl_seconds)
			IS NOT DISTINCT FROM ROW(a.profile_version,a.release_intent,a.scoring,a.quality_floor,a.min_margin_rate,a.stickiness,a.failure_threshold,a.open_ms,a.half_open_tokens,a.cache_ttl_seconds)
		AND b.cost_mode='cost_first' AND b.unknown_cost_policy='deny' AND m.active_revision=b.revision
		AND (SELECT count(*) FROM model_bindings new JOIN model_bindings old ON old.route_policy_version_id=a.id AND old.channel_id=new.channel_id AND old.upstream_model=new.upstream_model
			JOIN physical_models pm ON pm.id=new.physical_model_id WHERE new.route_policy_version_id=b.id
			AND new.channel_version_id=old.channel_version_id AND new.physical_model_id=old.physical_model_id
			AND ((new.upstream_model='provider-model' AND new.weight=9) OR
				(new.upstream_model='other-physical' AND new.weight=11 AND pm.expose_to_customer AND pm.capability->>'max_concurrency'='7')))=2
		FROM route_policy_versions a JOIN route_policy_versions b ON b.model_id=a.model_id JOIN models m ON m.id=a.model_id
		WHERE a.model_id=$1 AND a.revision=3 AND b.revision=4`, fixture.model).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatalf("edited policy or binding metadata changed: preserved=%v err=%v", preserved, err)
	}

	_, currentVersion, err := fixture.server.Catalog.SaveChannelWithVersion(context.Background(), fixture.actor, fixture.channel, catalog.ChannelInput{Name: "rotated directory channel"})
	if err != nil || currentVersion == fixture.version {
		t.Fatalf("fixture channel did not advance: %q %v", currentVersion, err)
	}
	edit = strings.Replace(edit, `"expected_revision":3`, `"expected_revision":4`, 1)
	call(edit, http.StatusConflict, `"route_edit_channel_changed"`)
	call(strings.ReplaceAll(edit, version, ""), http.StatusConflict, `"route_edit_channel_changed"`)
	call(strings.ReplaceAll(edit, fixture.version, currentVersion), http.StatusOK, `"revision":5`)
	var advancedBindings int
	err = fixture.pool.QueryRow(context.Background(), `SELECT count(*) FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id WHERE p.model_id=$1 AND p.revision=5 AND b.channel_version_id=$2`, fixture.model, currentVersion).Scan(&advancedBindings)
	if err != nil || advancedBindings != 2 {
		t.Fatalf("channel refresh count=%d err=%v", advancedBindings, err)
	}
}

func TestRouteEditorRejectsUnrepresentableActiveCostCap(t *testing.T) {
	fixture := newDiscoveryFixture(t, "openai", func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected provider I/O") })
	ctx := context.Background()
	tx, err := fixture.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var policyID, bindingID string
	if err = tx.QueryRow(ctx, `INSERT INTO route_policy_versions(model_id,revision) VALUES($1,3) RETURNING id`, fixture.model).Scan(&policyID); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO model_bindings(route_policy_version_id,channel_id,channel_version_id,upstream_model,physical_model_id,weight,max_inflight)
		SELECT $2,b.channel_id,b.channel_version_id,b.upstream_model,b.physical_model_id,1,4
		FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id WHERE p.model_id=$1 AND p.revision=2 RETURNING id`, fixture.model, policyID).Scan(&bindingID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO binding_cost_rate_limits(binding_id,dimension,unit,numerator,denominator) VALUES
		($1,'text_input_token','token',1,3),($1,'text_output_token','token',1,1)`, bindingID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE models SET active_revision=3 WHERE id=$1`, fixture.model); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	status, raw := fixture.call(t, http.MethodGet, "/api/platform/models", "", fixture.session, fixture.csrf)
	if status != http.StatusOK || !strings.Contains(string(raw), `"max_input_cost_rate":"1000000/3"`) {
		t.Fatalf("the administrative read rounded a fractional cap: %d %s", status, raw)
	}
	edit := fmt.Sprintf(`{"expected_revision":3,"preserve_existing_policy":true,"cost_policy":{"mode":"manual","unknown_cost_policy":"allow"},"bindings":[{"channel_id":%q,"upstream_model":"provider-model","weight":2,"max_inflight":4}]}`, fixture.channel)
	status, raw = fixture.call(t, http.MethodPut, "/api/platform/models/"+fixture.model+"/bindings", edit, fixture.session, fixture.csrf)
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(raw), `"route_edit_unsupported"`) {
		t.Fatalf("the editor accepted unrepresentable active caps: %d %s", status, raw)
	}
	var latest int
	if err = fixture.pool.QueryRow(ctx, `SELECT max(revision) FROM route_policy_versions WHERE model_id=$1`, fixture.model).Scan(&latest); err != nil || latest != 3 {
		t.Fatalf("rejected edit changed history: latest=%d err=%v", latest, err)
	}
}
