package server

import (
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/moni-ai/moni-aigate/internal/provider"
)

type zqCredit struct {
	AttemptID      string   `json:"attempt_id"`
	CanFetch       bool     `json:"can_fetch"`
	Cancelled      bool     `json:"cancelled"`
	Status         string   `json:"status"`
	UsageStatus    string   `json:"usage_status"`
	CustomerStatus string   `json:"customer_status"`
	Statement      *zqDebit `json:"statement"`
	MinimumStatus  string   `json:"minimum_status"`
	RoundingStatus string   `json:"rounding_status"`
}

type zqDebit struct {
	ObservedAt      time.Time `json:"observed_at"`
	BilledAt        time.Time `json:"billed_at"`
	RecordedCredits string    `json:"recorded_credits"`
	LinearCredits   *string   `json:"linear_credits"`
	DeltaCredits    *string   `json:"delta_credits"`
	Peak            *bool     `json:"peak"`
	RateStatus      string    `json:"rate_status"`
	WindowStatus    string    `json:"window_status"`
	Rates           *zqRates  `json:"rates"`
	Prompt          string    `json:"prompt_tokens"`
	Completion      string    `json:"completion_tokens"`
	CacheRead       string    `json:"cache_read_tokens"`
	CacheWrite      string    `json:"cache_write_tokens"`
	Reasoning       string    `json:"reasoning_tokens"`
}

type zqRates struct {
	Input  string `json:"input"`
	Output string `json:"output"`
	Read   string `json:"read"`
	Write  string `json:"write"`
}

func zqInt(n int64) string { return strconv.FormatInt(n, 10) }

func zqDecimal(micro *big.Int) *string {
	number := new(big.Rat).SetFrac(micro, big.NewInt(1_000_000)).FloatString(6)
	value := strings.TrimRight(strings.TrimRight(number, "0"), ".")
	return &value
}

func zqPeak(billed time.Time) bool {
	at := billed.In(time.FixedZone("Beijing", 8*3600))
	h := at.Hour()
	return at.Weekday() >= time.Monday && at.Weekday() <= time.Friday && (h >= 9 && h < 12 || h >= 14 && h < 18)
}

func zqComparison(ok bool) string {
	if ok {
		return "consistent"
	}
	return "mismatch"
}

// The log contains the applied rates. The separately observed catalogue can
// corroborate or contradict them, but cannot fill gaps in historical prices.
func zqStatementView(s provider.ZQStatement, observed time.Time) *zqDebit {
	v := &zqDebit{ObservedAt: observed.UTC(), BilledAt: time.Unix(s.CreatedAt, 0).UTC(),
		RecordedCredits: zqInt(s.Quota), Peak: s.Peak, RateStatus: "unverified", WindowStatus: "unverified",
		Prompt: zqInt(s.Prompt), Completion: zqInt(s.Completion), CacheRead: zqInt(s.CacheRead), CacheWrite: zqInt(s.CacheWrite), Reasoning: zqInt(s.Reasoning)}
	r, card := s.Rates, s.Card
	if card != nil && s.Peak != nil && s.PeakPricing != nil {
		samePolicy := *s.PeakPricing == card.Enabled && (!*s.Peak || card.Enabled)
		if card.Timezone == "beijing" && card.Windows == "12345@09:00-12:00,12345@14:00-18:00" {
			v.WindowStatus = zqComparison(samePolicy && *s.Peak == (card.Enabled && zqPeak(v.BilledAt)))
		}
		if r != nil {
			want := card.Normal
			if *s.Peak {
				want = card.Peak
			}
			v.RateStatus = zqComparison(samePolicy && *r == want)
		}
	}
	if r == nil {
		return v
	}
	v.Rates = &zqRates{Input: zqInt(r.Input), Output: zqInt(r.Output), Read: zqInt(r.Read), Write: zqInt(r.Write)}
	// Rates in credits per million tokens are microcredits per token.
	// Input partitions are exclusive. Completion already includes reasoning.
	sum := new(big.Int)
	add := func(count, price int64) { sum.Add(sum, new(big.Int).Mul(big.NewInt(count), big.NewInt(price))) }
	add(s.Prompt-s.CacheRead-s.CacheWrite, r.Input)
	add(s.CacheRead, r.Read)
	add(s.CacheWrite, r.Write)
	add(s.Completion, r.Output)
	actual := new(big.Int).Mul(big.NewInt(s.Quota), big.NewInt(1_000_000))
	v.LinearCredits = zqDecimal(sum)
	v.DeltaCredits = zqDecimal(actual.Sub(actual, sum))
	return v
}
