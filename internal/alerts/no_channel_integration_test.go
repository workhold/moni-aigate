package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const noChannelSnapshotSQL = `SELECT jsonb_build_object(
 'kind','no_channel_burst','scope_type','platform','scope_id',$1::text,'label','无可用渠道',
 'parameters',jsonb_build_object('window_seconds',$2::text,'trigger_count',$3::text,'recovery_count',$4::text))`

func TestNoChannelSQLValidators(t *testing.T) {
	f := integration(t)
	var snapshot string
	if err := f.owner.QueryRow(f.ctx, noChannelSnapshotSQL, NoChannelPlatformID, "300", "50", "10").Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	var valid bool
	if err := f.owner.QueryRow(f.ctx, `SELECT alert_snapshot($1::jsonb)`, snapshot).Scan(&valid); err != nil || !valid {
		t.Fatalf("snapshot rejected %v %v", valid, err)
	}
	for _, scopeID := range []string{uuid.NewString(), "00000000-0000-0000-0000-000000000000"} {
		var other string
		if err := f.owner.QueryRow(f.ctx, noChannelSnapshotSQL, scopeID, "300", "50", "10").Scan(&other); err != nil {
			t.Fatal(err)
		}
		if err := f.owner.QueryRow(f.ctx, `SELECT alert_snapshot($1::jsonb)`, other).Scan(&valid); err != nil || valid {
			t.Errorf("accepted non-reserved scope %s: %v %v", scopeID, valid, err)
		}
	}
	at := time.Date(2026, 12, 18, 9, 0, 0, 123456000, time.UTC)
	started := at.Add(-10 * time.Minute)
	sample := map[string]any{"kind": NoChannelBurst, "as_of": qualityTime(t, at), "window_seconds": "300",
		"observed_count": "60", "instance_started_at": qualityTime(t, started), "coverage_seconds": "300", "count_is_partial": false}
	for _, broken := range []map[string]any{
		{"coverage_seconds": "301"}, {"count_is_partial": true}, {"window_seconds": "120"},
		{"instance_started_at": qualityTime(t, at.Add(time.Minute))},
	} {
		for key, value := range broken {
			sample[key] = value
		}
		var accepted bool
		if err := f.owner.QueryRow(f.ctx, `SELECT alert_sample($1::jsonb,'no_channel_burst')`, qualityJSON(t, sample)).Scan(&accepted); err != nil || accepted {
			t.Errorf("accepted broken sample %v: %v %v", broken, accepted, err)
		}
		for key := range broken {
			delete(sample, key)
		}
	}
	sample["instance_started_at"] = qualityTime(t, started)
	sample["window_seconds"] = "300"
	sample["coverage_seconds"] = "300"
	sample["count_is_partial"] = false
	for _, tc := range []struct {
		count string
		open  bool
		want  string
	}{
		{"50", false, "breach"}, {"49", false, "hold"}, {"10", true, "clear"}, {"11", true, "hold"},
	} {
		sample["observed_count"] = tc.count
		var decision string
		if err := f.owner.QueryRow(f.ctx, `SELECT alert_decision($1::jsonb,$2::jsonb,$3)`, snapshot, qualityJSON(t, sample), tc.open).Scan(&decision); err != nil || decision != tc.want {
			t.Errorf("count=%s open=%v got %s want %s err=%v", tc.count, tc.open, decision, tc.want, err)
		}
	}
}

func TestNoChannelBurstLifecyclePostgres(t *testing.T) {
	f := integration(t)
	f.store.instanceStarted = time.Now().UTC().Add(-10 * time.Minute)
	created := f.create(NoChannelBurst, NoChannelPlatformScope, NoChannelPlatformID, NoChannelParameters{"60", "3", "1"}, "enabled")
	f.seedNoChannelMinutes(t, f.store.instanceID, 3)
	if result := f.evaluate(); result.Outcome != "evaluated" {
		t.Fatal(result)
	}
	rule, err := f.store.Rule(f.ctx, f.reader(), *created.ResourceID)
	if err != nil || rule.Runtime.CurrentEpisodeID == nil {
		t.Fatalf("three no-channel requests must breach: %+v %v", rule.Runtime, err)
	}
	episode := *rule.Runtime.CurrentEpisodeID
	ack, err := f.store.Acknowledge(f.ctx, Reader{f.finance}, episode, Acknowledge{uuid.NewString(), "1"})
	requireApplied(t, ack, err)
	f.clearNoChannelMinutes(t, f.store.instanceID)
	f.due(*created.ResourceID)
	if result := f.evaluate(); result.Outcome != "evaluated" {
		t.Fatal(result)
	}
	closed, err := f.store.Episode(f.ctx, f.reader(), episode)
	if err != nil || closed.Status != "resolved" || closed.ResolveReason == nil || *closed.ResolveReason != "recovered" {
		t.Fatalf("zero requests must recover: %+v %v", closed, err)
	}
}

func (f *fixture) seedNoChannelMinutes(t *testing.T, instance string, count int) {
	t.Helper()
	tx, err := f.owner.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	minute := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	if _, err := tx.Exec(f.ctx, `INSERT INTO gateway_no_channel_minutes(instance_id,minute,count) VALUES($1,$2,$3)`, instance, minute, count); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) clearNoChannelMinutes(t *testing.T, instance string) {
	t.Helper()
	if _, err := f.owner.Exec(f.ctx, `DELETE FROM gateway_no_channel_minutes WHERE instance_id=$1`, instance); err != nil {
		t.Fatal(err)
	}
}

func TestNoChannelSampleWireIsClosed(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	raw, err := encode(NoChannelSample{NoChannelBurst, Time{at}, "60", "0", Time{at.Add(-time.Minute)}, "60", false})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"instance_started_at":"2026-12-18T08:59:00.000000Z"`) {
		t.Fatalf("unexpected wire %s", raw)
	}
}
