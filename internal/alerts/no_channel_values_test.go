package alerts

import (
	"strings"
	"testing"
	"time"
)

const noChannelWire = `{"window_seconds":"300","trigger_count":"50","recovery_count":"10"}`

func TestNoChannelParametersRoundTripAndBoundaries(t *testing.T) {
	decoded, err := DecodeParameters(NoChannelBurst, []byte(noChannelWire))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decoded.MarshalJSON()
	if err != nil || strings.TrimSpace(string(raw)) != noChannelWire {
		t.Fatalf("round trip %s %v", raw, err)
	}
	snapshot, err := encode(RuleSnapshot{NoChannelBurst, NoChannelPlatformScope, NoChannelPlatformID, "无渠道告警", decoded})
	if err != nil {
		t.Fatal(err)
	}
	var restored RuleSnapshot
	if err = restored.UnmarshalJSON(snapshot); err != nil || restored.Parameters.(NoChannelParameters) != decoded.(NoChannelParameters) {
		t.Fatalf("snapshot %v", err)
	}
	for _, bad := range []string{
		`{"window_seconds":"60","trigger_count":"0","recovery_count":"0"}`,
		`{"window_seconds":"60","trigger_count":"1000001","recovery_count":"0"}`,
		`{"window_seconds":"60","trigger_count":"5","recovery_count":"1000000"}`,
		`{"window_seconds":"60","trigger_count":"5","recovery_count":"5"}`,
		`{"window_seconds":"120","trigger_count":"5","recovery_count":"1"}`,
		`{"window_seconds":"60","trigger_count":"5"}`,
	} {
		if _, err := DecodeParameters(NoChannelBurst, []byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestNoChannelSampleAndDecision(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 0, 0, 123456000, time.UTC)
	started := at.Add(-10 * time.Minute)
	base := NoChannelSample{NoChannelBurst, Time{at}, "300", "60", Time{started}, "300", false}
	if raw, err := base.MarshalJSON(); err != nil || !strings.Contains(string(raw), `"count_is_partial":false`) {
		t.Fatalf("wire %s %v", raw, err)
	}
	decoded, err := decodeSample(mustEncode(t, base))
	if err != nil || decoded.(NoChannelSample) != base {
		t.Fatalf("round trip %#v %v", decoded, err)
	}
	for _, mutate := range []func(NoChannelSample) NoChannelSample{
		func(v NoChannelSample) NoChannelSample { v.CoverageSeconds = "301"; return v },
		func(v NoChannelSample) NoChannelSample { v.CountIsPartial = true; return v },
		func(v NoChannelSample) NoChannelSample { v.ObservedCount = "-1"; return v },
		func(v NoChannelSample) NoChannelSample { v.WindowSeconds = "120"; return v },
		func(v NoChannelSample) NoChannelSample { v.InstanceStartedAt = Time{at.Add(time.Minute)}; return v },
	} {
		if _, err := mutate(base).MarshalJSON(); err == nil {
			t.Errorf("accepted invalid sample %+v", mutate(base))
		}
	}
	params := NoChannelParameters{"300", "50", "10"}
	rule := dbRule{kind: NoChannelBurst, params: mustEncode(t, params)}
	partial := base
	partial.CoverageSeconds, partial.CountIsPartial = "120", true
	for _, sample := range []struct {
		value NoChannelSample
		open  bool
		want  string
	}{
		{partial, false, "hold"},
		{partial, true, "hold"},
		{withNoChannelCount(base, "50"), false, "breach"},
		{withNoChannelCount(base, "49"), false, "hold"},
		{withNoChannelCount(base, "10"), true, "clear"},
		{withNoChannelCount(base, "11"), true, "hold"},
	} {
		decision, err := decide(rule, sample.value, sample.open)
		if err != nil || decision != sample.want {
			t.Errorf("count=%s open=%v got %s want %s err=%v", sample.value.ObservedCount, sample.open, decision, sample.want, err)
		}
	}
}

func withNoChannelCount(sample NoChannelSample, count string) NoChannelSample {
	sample.ObservedCount = count
	return sample
}
