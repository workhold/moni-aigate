package alerts

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestQualitySourceLifecyclePostgres(t *testing.T) {
	f := integration(t)
	version := f.version
	model := "provider-model"
	for index := 0; index < 25; index++ {
		requestID := fmt.Sprintf("quality-request-%d", index)
		state, protocol := "completed", "completed"
		if index < 10 {
			state, protocol = "failed", "failed"
		}
		f.seedQualityAttempt(t, requestID, version, model, state, protocol)
	}
	created := f.create(UpstreamSuccessLow, "channel", version, QualityParameters{"9500", "9800", "900", "20", model}, "enabled")
	if result := f.evaluate(); result.Outcome != "evaluated" {
		t.Fatal(result)
	}
	rule, err := f.store.Rule(f.ctx, f.reader(), *created.ResourceID)
	if err != nil || rule.Runtime.CurrentEpisodeID == nil || rule.Runtime.LastSample.(QualitySample).ValueBP != "6000" {
		t.Fatalf("25 attempts with 10 failures must breach at 60%%: %+v %v", rule.Runtime, err)
	}
	episode := *rule.Runtime.CurrentEpisodeID
	ack, err := f.store.Acknowledge(f.ctx, Reader{f.finance}, episode, Acknowledge{uuid.NewString(), "1"})
	requireApplied(t, ack, err)
	for index := 0; index < 500; index++ {
		f.seedQualityAttempt(t, fmt.Sprintf("quality-recovery-%d", index), version, model, "completed", "completed")
	}
	f.due(*created.ResourceID)
	if result := f.evaluate(); result.Outcome != "evaluated" {
		t.Fatal(result)
	}
	closed, err := f.store.Episode(f.ctx, f.reader(), episode)
	if err != nil || closed.Status != "resolved" || closed.ResolveReason == nil || *closed.ResolveReason != "recovered" {
		t.Fatalf("recovery must close the episode: %+v %v", closed, err)
	}
	retired, err := f.store.Retire(f.ctx, f.reader(), *created.ResourceID, RetireRule{uuid.NewString(), "1"})
	requireApplied(t, retired, err)
	rule, err = f.store.Rule(f.ctx, f.reader(), *created.ResourceID)
	if err != nil || rule.State != "retired" {
		t.Fatalf("retire must be terminal: %+v %v", rule, err)
	}
}

func (f *fixture) seedQualityAttempt(t *testing.T, request, version, model, state, protocol string) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Minute)
	tx, err := f.owner.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	if _, err = tx.Exec(f.ctx, `SET LOCAL session_replication_role='replica'`); err != nil {
		t.Fatal(err)
	}
	finalization := "final-" + request
	exec := func(sql string, args ...any) {
		if _, err := tx.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO request_records(id,tenant_id,key_id,owner_id,model_id,status,billing_status,profile_version,policy_version,request_hmac,route_revision,request_deadline,instance_id,streaming,created_at)
		VALUES($1,$2,'key','owner','model','succeeded','settled','p','p','hmac',1,now()+interval '1 day','instance',false,$3)`, request, f.tenant, at)
	exec(`INSERT INTO upstream_attempts(id,tenant_id,request_id,sequence,channel_id,channel_version_id,credential_id,upstream_model,delivery_state,created_at,completed_at)
		VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9,now())`, "attempt-"+request, f.tenant, request, f.channel, version, f.credential, model, state, at)
	exec(`INSERT INTO finalization_records(id,tenant_id,request_id,event_id,input_digest,protocol_outcome,transport_end_reason,delivery_stage,content_written,finish_reason,policy_version,created_at,attempt_id,retail_usage_state,supplier_usage_state,retail_quantities_canonical,retail_quantities_digest,supplier_quantities_canonical,supplier_quantities_digest,source,source_event_id)
		VALUES($1,$2,$3,$3,'digest',$4,$5,'none',true,'stop','p',now(),$6,'confirmed_final','confirmed_final',
		convert_to('{"quantities":[{"dimension":"text_input_token","unit":"token","quantity":"1"}]}','UTF8'),decode(repeat('ab',32),'hex'),
		convert_to('{"quantities":[{"dimension":"text_input_token","unit":"token","quantity":"1"}]}','UTF8'),decode(repeat('ab',32),'hex'),'adapter',$3)`, finalization, f.tenant, request, protocol, "done", "attempt-"+request)
	if err = tx.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
}
