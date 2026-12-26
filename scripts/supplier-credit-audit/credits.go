package main

import (
	"math/big"
	"regexp"
	"strings"
)

type prices struct {
	Prompt     string `json:"prompt"`
	Completion string `json:"completion"`
	Read       string `json:"input_cache_read"`
	Write      string `json:"input_cache_write"`
	Request    string `json:"request"`
}

type roundingRule struct {
	Rounding string `json:"rounding"`
	Minimum  int64  `json:"minimum"`
	Evidence string `json:"evidence_sha256"`
	HalfUp   string `json:"half_up_evidence_sha256,omitempty"`
}

func (r *roundingRule) valid() bool {
	if r == nil {
		return true
	}
	if r.Minimum < 0 || !validDigest(r.Evidence) {
		return false
	}
	if r.HalfUp != "" && (r.Rounding != "nearest" || !validDigest(r.HalfUp) || r.HalfUp == r.Evidence) {
		return false
	}
	return r.Rounding == "nearest" || r.Rounding == "floor" || r.Rounding == "ceil"
}

var (
	scale        = big.NewInt(1_000_000)
	pricePattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,17})(\.[0-9]{1,6})?$`)
)

type microRates struct {
	prompt, completion, read, write, request *big.Int
}

func parsePrice(value string) *big.Int {
	if !pricePattern.MatchString(value) {
		return nil
	}
	whole, frac, _ := strings.Cut(value, ".")
	rate, _ := new(big.Int).SetString(whole+frac+strings.Repeat("0", 6-len(frac)), 10)
	return rate
}

func (p prices) rates() (microRates, bool) {
	r := microRates{prompt: parsePrice(p.Prompt), completion: parsePrice(p.Completion),
		read: parsePrice(p.Read), write: parsePrice(p.Write), request: parsePrice(p.Request)}
	return r, r.prompt != nil && r.completion != nil && r.read != nil && r.write != nil && r.request != nil
}

func (r microRates) linear(d debit) *big.Int {
	total := new(big.Int).Set(r.request)
	add := func(tokens int64, rate *big.Int) {
		total.Add(total, new(big.Int).Mul(big.NewInt(tokens), rate))
	}
	// The bill partitions input into uncached, read, and write. Reasoning is
	// already included in completion. Never substitute response cache fields.
	add(d.Input-d.Read-d.Write, r.prompt)
	add(d.Read, r.read)
	add(d.Write, r.write)
	add(d.Output, r.completion)
	return total
}

func (r *roundingRule) estimate(micro *big.Int) (*big.Int, string) {
	if r == nil {
		return nil, "unknown"
	}
	if micro.Sign() == 0 {
		return nil, "zero_unverified"
	}
	whole, remainder := new(big.Int), new(big.Int)
	whole.QuoRem(micro, scale, remainder)
	switch r.Rounding {
	case "ceil":
		if remainder.Sign() > 0 {
			whole.Add(whole, big.NewInt(1))
		}
	case "nearest":
		half := remainder.Int64()*2 - scale.Int64()
		if half == 0 && r.HalfUp == "" {
			return nil, "tie_unverified"
		}
		if half >= 0 {
			whole.Add(whole, big.NewInt(1))
		}
	}
	if min := big.NewInt(r.Minimum); whole.Cmp(min) < 0 {
		return min, ""
	}
	return whole, ""
}

func decimal(micro *big.Int) string {
	return strings.TrimRight(strings.TrimRight(new(big.Rat).SetFrac(micro, scale).FloatString(6), "0"), ".")
}

// Credit amounts on the wire use decimal strings; there is no float or FX
// conversion. Unknown estimates stay null, including in the batch totals.
type amounts struct {
	Recorded    string  `json:"recorded_credits"`
	Linear      string  `json:"linear_quote_credits"`
	LinearDelta string  `json:"actual_minus_linear_credits"`
	Estimated   *string `json:"estimated_credits"`
	RuleDelta   *string `json:"actual_minus_estimate_credits"`
}

func compareAmounts(actual, linear, estimate *big.Int) amounts {
	delta := new(big.Int).Mul(actual, scale)
	values := amounts{Recorded: actual.String(), Linear: decimal(linear), LinearDelta: decimal(delta.Sub(delta, linear))}
	if estimate != nil {
		estimated := estimate.String()
		difference := new(big.Int).Sub(actual, estimate).String()
		values.Estimated, values.RuleDelta = &estimated, &difference
	}
	return values
}

type line struct {
	Row          int    `json:"row"`
	RuleStatus   string `json:"rule_status"`
	UsageState   string `json:"usage_state"`
	UsageStatus  string `json:"usage_status"`
	Cancelled    bool   `json:"cancelled"`
	Billing      string `json:"billing"`
	SupplierOnly bool   `json:"supplier_debit_without_customer_charge"`
	amounts
}

type report struct {
	Rounding        string  `json:"rounding"`
	Minimum         *string `json:"minimum"`
	HalfUpSupported bool    `json:"half_up_supported"`
	Unit            string  `json:"unit"`
	Verdict         string  `json:"verdict"`
	Total           amounts `json:"total"`
	Records         []line  `json:"records"`
}

func reconcile(s supplierFile, a attemptFile) (report, string) {
	if s.Supplier != "ZQ" || s.Supplier != a.Supplier || s.Unit != "credits" || !modelPattern.MatchString(s.Model) || a.Model != s.Model ||
		len(s.Records) == 0 || len(s.Records) > maxRows || len(s.Records) != len(a.Records) {
		return report{}, "incomplete_or_mismatched_scope"
	}
	rates, ok := s.Pricing.rates()
	if !ok || !s.Rule.valid() {
		return report{}, "invalid_pricing"
	}
	remaining := make(map[string]execution, len(a.Records))
	for _, x := range a.Records {
		if !x.valid() {
			return report{}, "invalid_execution"
		}
		if _, found := remaining[x.Hash]; found {
			return report{}, "ambiguous_execution"
		}
		remaining[x.Hash] = x
	}
	result := report{Unit: s.Unit, Verdict: "matched", Rounding: "unknown"}
	if s.Rule != nil {
		minimum := big.NewInt(s.Rule.Minimum).String()
		result.Rounding = s.Rule.Rounding
		result.Minimum = &minimum
		result.HalfUpSupported = s.Rule.HalfUp != ""
	}
	paid, quoted, projected := new(big.Int), new(big.Int), new(big.Int)
	for i, d := range s.Records {
		if !d.valid() {
			return report{}, "invalid_debit"
		}
		x, found := remaining[d.Hash]
		if !found {
			return report{}, "duplicate_or_unmatched_debit"
		}
		delete(remaining, d.Hash)
		actual := big.NewInt(d.Quota)
		linear := rates.linear(d)
		estimate, status := s.Rule.estimate(linear)
		paid.Add(paid, actual)
		quoted.Add(quoted, linear)
		if estimate == nil {
			projected = nil
		} else {
			if projected != nil {
				projected.Add(projected, estimate)
			}
			status = "match"
			if actual.Cmp(estimate) != 0 {
				status = "mismatch"
			}
		}
		row := line{
			Row: i + 1, RuleStatus: status, UsageStatus: "unconfirmed", UsageState: x.Usage,
			Cancelled: x.End == "client_cancelled", Billing: x.Billing,
			SupplierOnly: d.Quota > 0 && (x.Charged == nil || *x.Charged == 0),
			amounts:      compareAmounts(actual, linear, estimate),
		}
		if x.Usage == "confirmed_final" {
			row.UsageStatus = "match"
			if *x.Input != d.Input || *x.Output != d.Output {
				row.UsageStatus = "mismatch"
			}
		}
		if row.RuleStatus != "match" || row.UsageStatus != "match" || row.SupplierOnly || x.Billing == "pending_reconciliation" {
			result.Verdict = "hold"
		}
		result.Records = append(result.Records, row)
	}
	result.Total = compareAmounts(paid, quoted, projected)
	return result, ""
}
