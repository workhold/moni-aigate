package alerts

import (
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	UpstreamSuccessLow   Kind = "upstream_success_low"
	UpstreamLatencyHigh  Kind = "upstream_latency_high"
	UpstreamUsageGapHigh Kind = "upstream_usage_gap_high"
)

func IsQualityKind(k Kind) bool {
	return k == UpstreamSuccessLow || k == UpstreamLatencyHigh || k == UpstreamUsageGapHigh
}

type QualityParameters struct {
	TriggerBP     string `json:"trigger_bp"`
	RecoveryBP    string `json:"recovery_bp"`
	WindowSeconds string `json:"window_seconds"`
	MinSamples    string `json:"min_samples"`
	UpstreamModel string `json:"upstream_model"`
}

type QualitySample struct {
	Kind          Kind    `json:"kind"`
	AsOf          Time    `json:"as_of"`
	WindowSeconds string  `json:"window_seconds"`
	AttemptCount  string  `json:"attempt_count"`
	DecidedCount  string  `json:"decided_count"`
	EvidenceCount string  `json:"evidence_count"`
	GapCount      string  `json:"gap_count"`
	P95BP         *string `json:"p95_bp"`
	ValueBP       string  `json:"value_bp"`
}

func validQualityModel(value string) bool {
	return value != "" && len(value) <= 200 && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

func validQualityWindow(value string) bool {
	return value == "300" || value == "600" || value == "900"
}

func (v QualitySample) MarshalJSON() ([]byte, error) {
	valueLimit := "10000"
	if v.Kind == UpstreamLatencyHigh {
		valueLimit = qualityLatencyLimitText
	}
	if !IsQualityKind(v.Kind) || !validTime(v.AsOf.Time) || !validQualityWindow(v.WindowSeconds) ||
		!uintBound(v.AttemptCount, "1000000000000", false) || !uintBound(v.DecidedCount, "1000000000000", false) ||
		!uintBound(v.EvidenceCount, "1000000000000", false) || !uintBound(v.GapCount, "1000000000000", false) || !uintBound(v.ValueBP, valueLimit, false) {
		return nil, fail("alert_unavailable")
	}
	attempts, _ := strconv.ParseInt(v.AttemptCount, 10, 64)
	decided, _ := strconv.ParseInt(v.DecidedCount, 10, 64)
	evidence, _ := strconv.ParseInt(v.EvidenceCount, 10, 64)
	gaps, _ := strconv.ParseInt(v.GapCount, 10, 64)
	if decided > attempts || evidence > attempts || gaps > evidence || v.Kind == UpstreamSuccessLow && decided != evidence {
		return nil, fail("alert_unavailable")
	}
	if v.Kind == UpstreamLatencyHigh {
		if v.P95BP == nil {
			if v.ValueBP != "0" {
				return nil, fail("alert_unavailable")
			}
		} else if !uintBound(*v.P95BP, "1000000000000", false) || *v.P95BP != v.ValueBP {
			return nil, fail("alert_unavailable")
		}
	} else if v.P95BP != nil {
		return nil, fail("alert_unavailable")
	}
	type wire QualitySample
	return encode(wire(v))
}

func qualityInt(value string) *big.Int {
	parsed, _ := new(big.Int).SetString(value, 10)
	return parsed
}

func qualityRatioBP(numerator, denominator string) string {
	top := qualityInt(numerator)
	bottom := qualityInt(denominator)
	if bottom.Sign() == 0 {
		return "0"
	}
	return new(big.Int).Div(new(big.Int).Mul(top, big.NewInt(10000)), bottom).String()
}

func qualityDecision(r dbRule, v QualitySample, open bool) (string, error) {
	p, err := DecodeParameters(r.kind, r.params)
	if err != nil {
		return "", err
	}
	params, ok := p.(QualityParameters)
	if !ok || params.WindowSeconds != v.WindowSeconds {
		return "", fail("alert_unavailable")
	}
	evidence, _ := strconv.ParseInt(v.EvidenceCount, 10, 64)
	minimum, _ := strconv.ParseInt(params.MinSamples, 10, 64)
	if evidence < minimum || r.kind == UpstreamLatencyHigh && v.P95BP == nil {
		return "hold", nil
	}
	current := qualityInt(v.ValueBP)
	trigger := qualityInt(params.TriggerBP)
	recovery := qualityInt(params.RecoveryBP)
	if open {
		var cleared bool
		switch r.kind {
		case UpstreamSuccessLow:
			cleared = current.Cmp(recovery) >= 0
		case UpstreamLatencyHigh:
			cleared = current.Cmp(recovery) <= 0
		default:
			cleared = current.Cmp(recovery) < 0
		}
		if cleared {
			return "clear", nil
		}
		return "hold", nil
	}
	var breached bool
	switch r.kind {
	case UpstreamSuccessLow:
		breached = current.Cmp(trigger) < 0
	case UpstreamLatencyHigh:
		breached = current.Cmp(trigger) > 0
	default:
		breached = current.Cmp(trigger) >= 0
	}
	if breached {
		return "breach", nil
	}
	return "hold", nil
}
