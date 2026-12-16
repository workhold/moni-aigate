package alerts

import (
	"strings"
	"testing"
	"time"
)

const qualityParametersWire = `{"trigger_bp":"9500","recovery_bp":"9800","window_seconds":"900","min_samples":"50","upstream_model":"provider-model"}`

func TestQualityParametersRoundTripAndBoundaries(t *testing.T) {
	for _, kind := range []Kind{UpstreamSuccessLow, UpstreamLatencyHigh, UpstreamUsageGapHigh} {
		wire := qualityParametersWire
		if kind == UpstreamUsageGapHigh {
			wire = `{"trigger_bp":"500","recovery_bp":"200","window_seconds":"900","min_samples":"50","upstream_model":"provider-model"}`
		}
		decoded, err := DecodeParameters(kind, []byte(wire))
		if err != nil {
			t.Fatal(kind, err)
		}
		raw, err := decoded.MarshalJSON()
		if err != nil || strings.TrimSpace(string(raw)) != wire {
			t.Fatalf("%s round trip %s %v", kind, raw, err)
		}
		snapshot, err := encode(RuleSnapshot{kind, "channel", testID, "质量告警", decoded})
		if err != nil {
			t.Fatal(kind, err)
		}
		var restored RuleSnapshot
		if err = restored.UnmarshalJSON(snapshot); err != nil || restored.Parameters.(QualityParameters) != decoded.(QualityParameters) {
			t.Fatalf("%s snapshot %v", kind, err)
		}
	}
	for _, kind := range []Kind{UpstreamSuccessLow, UpstreamLatencyHigh} {
		if _, err := DecodeParameters(kind, []byte(`{"trigger_bp":"9800","recovery_bp":"9800","window_seconds":"900","min_samples":"50","upstream_model":"m"}`)); err == nil {
			t.Errorf("%s accepted zero hysteresis", kind)
		}
	}
	if _, err := DecodeParameters(UpstreamUsageGapHigh, []byte(`{"trigger_bp":"500","recovery_bp":"500","window_seconds":"900","min_samples":"50","upstream_model":"m"}`)); err == nil {
		t.Error("usage accepted zero hysteresis")
	}
	for _, field := range []string{
		`"trigger_bp":"0"`, `"trigger_bp":"10001"`, `"recovery_bp":"0"`, `"window_seconds":"60"`, `"min_samples":"19"`,
		`"min_samples":"10001"`, `"upstream_model":""`, strings.Repeat("x", 201) + `"`, `"upstream_model":"a\nb"`,
	} {
		raw := strings.Replace(qualityParametersWire, `"trigger_bp":"9500"`, field, 1)
		if !strings.Contains(raw, field) {
			raw = strings.Replace(qualityParametersWire, `"upstream_model":"provider-model"`, `"upstream_model":"`+field, 1)
		}
		if _, err := DecodeParameters(UpstreamSuccessLow, []byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestQualitySampleValidationAndDecision(t *testing.T) {
	at := time.Date(2026, 12, 16, 9, 0, 0, 123456000, time.UTC)
	base := QualitySample{Kind: UpstreamSuccessLow, AsOf: Time{at}, WindowSeconds: "900", AttemptCount: "120", DecidedCount: "100", EvidenceCount: "100", GapCount: "0", ValueBP: "8000"}
	if raw, err := base.MarshalJSON(); err != nil || !strings.Contains(string(raw), `"p95_bp":null`) {
		t.Fatalf("sample wire %s %v", raw, err)
	}
	decoded, err := decodeSample(mustEncode(t, base))
	if err != nil || decoded.(QualitySample) != base {
		t.Fatalf("sample round trip %#v %v", decoded, err)
	}
	for _, mutate := range []func(QualitySample) QualitySample{
		func(v QualitySample) QualitySample { v.DecidedCount = "101"; return v },
		func(v QualitySample) QualitySample { v.EvidenceCount = "121"; return v },
		func(v QualitySample) QualitySample { v.ValueBP = "10001"; return v },
		func(v QualitySample) QualitySample { v.ValueBP = "-1"; return v },
		func(v QualitySample) QualitySample { v.WindowSeconds = "60"; return v },
		func(v QualitySample) QualitySample { v.P95BP = stringPointer("1"); return v },
	} {
		if _, err := mutate(base).MarshalJSON(); err == nil {
			t.Errorf("accepted invalid sample %+v", mutate(base))
		}
	}
	params := QualityParameters{"9500", "9800", "900", "50", "provider-model"}
	high := QualitySample{Kind: UpstreamLatencyHigh, AsOf: Time{at}, WindowSeconds: "900", AttemptCount: "60", DecidedCount: "55", EvidenceCount: "55", ValueBP: "9800", P95BP: stringPointer("9800")}
	for _, sample := range []struct {
		rule  Kind
		value QualitySample
		open  bool
		want  string
	}{
		{UpstreamSuccessLow, base, false, "breach"},
		{UpstreamSuccessLow, withQualityValue(base, "9500"), false, "hold"},
		{UpstreamSuccessLow, withQualityValue(base, "9800"), true, "clear"},
		{UpstreamSuccessLow, withQualityValue(base, "9799"), true, "hold"},
		{UpstreamSuccessLow, withQualityEvidence(base, "49"), false, "hold"},
		{UpstreamSuccessLow, withQualityEvidence(base, "0"), true, "hold"},
		{UpstreamLatencyHigh, high, false, "breach"},
		{UpstreamLatencyHigh, withQualityValue(high, "9500"), false, "hold"},
		{UpstreamLatencyHigh, withQualityValue(high, "9501"), false, "breach"},
		{UpstreamLatencyHigh, withQualityValue(high, "9800"), true, "clear"},
		{UpstreamUsageGapHigh, withQualityValue(withQualityKind(base, UpstreamUsageGapHigh), "499"), false, "hold"},
		{UpstreamUsageGapHigh, withQualityValue(withQualityKind(base, UpstreamUsageGapHigh), "8000"), false, "breach"},
		{UpstreamUsageGapHigh, withQualityEvidence(withQualityValue(withQualityKind(base, UpstreamUsageGapHigh), "500"), "100"), false, "breach"},
	} {
		ruleParams := params
		if sample.rule == UpstreamUsageGapHigh {
			ruleParams = QualityParameters{"500", "200", "900", "50", "provider-model"}
		}
		rule := dbRule{kind: sample.rule, params: mustEncode(t, ruleParams)}
		decision, err := decide(rule, sample.value, sample.open)
		if err != nil || decision != sample.want {
			t.Errorf("%s value=%s evidence=%s open=%v got %s want %s err=%v", sample.rule, sample.value.ValueBP, sample.value.EvidenceCount, sample.open, decision, sample.want, err)
		}
	}
}

func withQualityValue(sample QualitySample, value string) QualitySample {
	sample.ValueBP = value
	if sample.Kind == UpstreamLatencyHigh {
		sample.P95BP = stringPointer(value)
	}
	return sample
}

func withQualityEvidence(sample QualitySample, value string) QualitySample {
	sample.EvidenceCount = value
	return sample
}

func withQualityKind(sample QualitySample, kind Kind) QualitySample {
	sample.Kind = kind
	return sample
}

func stringPointer(value string) *string { return &value }

func mustEncode(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
