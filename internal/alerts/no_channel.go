package alerts

import (
	"math/big"
	"strconv"
	"time"
)

const (
	NoChannelBurst         Kind      = "no_channel_burst"
	NoChannelPlatformScope ScopeType = "platform"
	NoChannelPlatformID              = "00000000-0000-0000-0000-000000000001"
)

type NoChannelParameters struct {
	WindowSeconds string `json:"window_seconds"`
	TriggerCount  string `json:"trigger_count"`
	RecoveryCount string `json:"recovery_count"`
}

type NoChannelSample struct {
	Kind              Kind   `json:"kind"`
	AsOf              Time   `json:"as_of"`
	WindowSeconds     string `json:"window_seconds"`
	ObservedCount     string `json:"observed_count"`
	InstanceStartedAt Time   `json:"instance_started_at"`
	CoverageSeconds   string `json:"coverage_seconds"`
	CountIsPartial    bool   `json:"count_is_partial"`
}

func (NoChannelParameters) alertParameters() {}
func (NoChannelSample) alertSample()         {}

func validNoChannelWindow(value string) bool {
	return value == "60" || value == "300" || value == "900"
}

func (p NoChannelParameters) MarshalJSON() ([]byte, error) {
	if !validNoChannelWindow(p.WindowSeconds) || !uintBound(p.TriggerCount, "1000000", true) ||
		!uintBound(p.RecoveryCount, "999999", false) {
		return nil, fail("invalid_request")
	}
	trigger, _ := new(big.Int).SetString(p.TriggerCount, 10)
	recovery, _ := new(big.Int).SetString(p.RecoveryCount, 10)
	if recovery.Cmp(trigger) >= 0 {
		return nil, fail("invalid_request")
	}
	type wire NoChannelParameters
	return encode(wire(p))
}

func (v NoChannelSample) MarshalJSON() ([]byte, error) {
	if v.Kind != NoChannelBurst || !validTime(v.AsOf.Time) || !validTime(v.InstanceStartedAt.Time) ||
		!validNoChannelWindow(v.WindowSeconds) || !uintBound(v.ObservedCount, "999999999999", false) ||
		!uintBound(v.CoverageSeconds, "900", false) {
		return nil, fail("alert_unavailable")
	}
	coverage, _ := strconv.ParseInt(v.CoverageSeconds, 10, 64)
	window, _ := strconv.ParseInt(v.WindowSeconds, 10, 64)
	if coverage > window || v.CountIsPartial != (coverage < window) ||
		v.InstanceStartedAt.Time.Add(time.Duration(coverage)*time.Second).After(v.AsOf.Time) {
		return nil, fail("alert_unavailable")
	}
	type wire NoChannelSample
	return encode(wire(v))
}

func noChannelDecision(r dbRule, v NoChannelSample, open bool) (string, error) {
	p, err := DecodeParameters(r.kind, r.params)
	if err != nil {
		return "", err
	}
	params, ok := p.(NoChannelParameters)
	if !ok || params.WindowSeconds != v.WindowSeconds {
		return "", fail("alert_unavailable")
	}
	if v.CountIsPartial {
		return "hold", nil
	}
	count, _ := new(big.Int).SetString(v.ObservedCount, 10)
	if open {
		recovery, _ := new(big.Int).SetString(params.RecoveryCount, 10)
		if count.Cmp(recovery) <= 0 {
			return "clear", nil
		}
		return "hold", nil
	}
	trigger, _ := new(big.Int).SetString(params.TriggerCount, 10)
	if count.Cmp(trigger) >= 0 {
		return "breach", nil
	}
	return "hold", nil
}
