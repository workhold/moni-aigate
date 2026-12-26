package alerts

import (
	"strings"
	"testing"
	"time"
)

const qualitySnapshotSQL = `SELECT jsonb_build_object(
 'kind',$1::text,'scope_type','channel','scope_id',$2::text,'label','上游质量',
 'parameters',jsonb_build_object('trigger_bp',$3::text,'recovery_bp',$4::text,
  'window_seconds','900','min_samples','50','upstream_model','provider-model'))`

func TestQualitySQLValidatorsRejectMatrix(t *testing.T) {
	f := integration(t)
	version := f.qualityVersion(t)
	for _, kind := range []string{"upstream_success_low", "upstream_latency_high", "upstream_usage_gap_high"} {
		trigger, recovery := "9500", "9800"
		if kind == "upstream_usage_gap_high" {
			trigger, recovery = "500", "200"
		}
		var snapshot string
		if err := f.owner.QueryRow(f.ctx, qualitySnapshotSQL, kind, version, trigger, recovery).Scan(&snapshot); err != nil {
			t.Fatal(err)
		}
		var valid bool
		if err := f.owner.QueryRow(f.ctx, `SELECT alert_snapshot($1::jsonb)`, snapshot).Scan(&valid); err != nil || !valid {
			t.Fatalf("%s snapshot rejected: %v %v", kind, valid, err)
		}
		at := time.Date(2026, 12, 16, 9, 0, 0, 123456000, time.UTC)
		sample := map[string]any{"kind": kind, "as_of": qualityTime(t, at), "window_seconds": "900", "attempt_count": "100",
			"decided_count": "100", "evidence_count": "100", "gap_count": "0", "p95_bp": nil, "value_bp": "8000"}
		for _, broken := range []map[string]any{
			{"window_seconds": "60"}, {"decided_count": "101"}, {"value_bp": "10001"},
		} {
			for key, value := range broken {
				sample[key] = value
			}
			raw := qualityJSON(t, sample)
			var accepted bool
			if err := f.owner.QueryRow(f.ctx, `SELECT alert_sample($1::jsonb,$2)`, raw, kind).Scan(&accepted); err != nil || accepted {
				t.Errorf("%s accepted broken sample %v: %v %v", kind, broken, accepted, err)
			}
			for key := range broken {
				delete(sample, key)
			}
		}
	}
	var latencySnapshot string
	if err := f.owner.QueryRow(f.ctx, qualitySnapshotSQL, "upstream_latency_high", version, "50000", "60000").Scan(&latencySnapshot); err != nil {
		t.Fatal(err)
	}
	var accepted bool
	if err := f.owner.QueryRow(f.ctx, `SELECT alert_snapshot($1::jsonb)`, latencySnapshot).Scan(&accepted); err != nil || !accepted {
		t.Fatalf("latency threshold above 100ms rejected: %v %v", accepted, err)
	}
	latencySample := map[string]any{"kind": "upstream_latency_high", "as_of": qualityTime(t, time.Date(2026, 12, 16, 9, 0, 0, 123456000, time.UTC)), "window_seconds": "900", "attempt_count": "100", "decided_count": "100", "evidence_count": "100", "gap_count": "0", "p95_bp": "50000", "value_bp": "50000"}
	if err := f.owner.QueryRow(f.ctx, `SELECT alert_sample($1::jsonb,$2)`, qualityJSON(t, latencySample), "upstream_latency_high").Scan(&accepted); err != nil || !accepted {
		t.Fatalf("latency sample above 100ms rejected: %v %v", accepted, err)
	}
}

func TestQualitySQLDecisionMatchesGo(t *testing.T) {
	f := integration(t)
	version := f.qualityVersion(t)
	for _, sample := range []struct {
		kind, value, evidence string
		open                  bool
		want                  string
		short                 bool
	}{
		{"upstream_success_low", "9499", "100", false, "breach", false},
		{"upstream_success_low", "9500", "100", false, "hold", false},
		{"upstream_success_low", "9800", "100", true, "clear", false},
		{"upstream_success_low", "9799", "100", true, "hold", false},
		{"upstream_success_low", "10000", "49", false, "hold", true},
		{"upstream_latency_high", "9801", "55", false, "breach", false},
		{"upstream_latency_high", "9500", "55", false, "hold", false},
		{"upstream_latency_high", "9501", "55", false, "breach", false},
		{"upstream_usage_gap_high", "500", "100", false, "breach", false},
		{"upstream_usage_gap_high", "499", "100", false, "hold", false},
	} {
		trigger, recovery := "9500", "9800"
		if sample.kind == "upstream_usage_gap_high" {
			trigger, recovery = "500", "200"
		}
		var snapshot, wire string
		if err := f.owner.QueryRow(f.ctx, qualitySnapshotSQL, sample.kind, version, trigger, recovery).Scan(&snapshot); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 12, 16, 9, 0, 0, 123456000, time.UTC)
		decided := "100"
		if sample.short {
			decided = "49"
		}
		sampleValue := map[string]any{"kind": sample.kind, "as_of": qualityTime(t, at), "window_seconds": "900", "attempt_count": "100",
			"decided_count": decided, "evidence_count": sample.evidence, "gap_count": "0",
			"p95_bp": qualityP95(sample.kind, sample.value), "value_bp": sample.value}
		wire = qualityJSON(t, sampleValue)
		var decision string
		if err := f.owner.QueryRow(f.ctx, `SELECT alert_decision($1::jsonb,$2::jsonb,$3)`, snapshot, wire, sample.open).Scan(&decision); err != nil || decision != sample.want {
			t.Errorf("%s value=%s evidence=%s open=%v got %s want %s err=%v", sample.kind, sample.value, sample.evidence, sample.open, decision, sample.want, err)
		}
	}
}

func qualityP95(kind, value string) any {
	if kind == "upstream_latency_high" {
		return value
	}
	return nil
}

func (f *fixture) qualityVersion(t *testing.T) string {
	t.Helper()
	var version string
	if err := f.owner.QueryRow(f.ctx, `SELECT id FROM channel_versions LIMIT 1`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func qualityJSON(t *testing.T, value map[string]any) string {
	t.Helper()
	raw, err := encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func qualityTime(t *testing.T, at time.Time) string {
	t.Helper()
	raw, err := Time{at}.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Trim(string(raw), `"`)
}
