package server

import (
	"math"
	"testing"
	"time"

	"github.com/moni-ai/moni-aigate/internal/provider"
)

func TestZQStatementPricing(t *testing.T) {
	yes, no := true, false
	sample := provider.ZQStatement{Prompt: 10, Completion: 5, CacheRead: 3, CacheWrite: 4, Reasoning: 2, Quota: 1, Peak: &yes, PeakPricing: &yes, CreatedAt: 1798439003}
	card := provider.ZQCard{Enabled: true, Normal: provider.ZQRates{Input: 1000, Output: 4000, Read: 20, Write: 1000}, Peak: provider.ZQRates{Input: 2000, Output: 8000, Read: 40, Write: 2000}, Timezone: "beijing", Windows: "12345@09:00-12:00,12345@14:00-18:00"}
	sample.Card = &card
	sample.Rates = &card.Peak
	for _, tc := range []struct {
		name                         string
		edit                         func(*provider.ZQStatement)
		linear, delta, price, window string
	}{
		{"peak", func(*provider.ZQStatement) {}, "0.05412", "0.94588", "consistent", "consistent"},
		{"normal_rate_peak_time", func(s *provider.ZQStatement) { s.Rates = &card.Normal }, "0.02706", "0.97294", "mismatch", "consistent"},
		{"wrong_window", func(s *provider.ZQStatement) { s.Peak = &no; s.Rates = &card.Normal }, "0.02706", "0.97294", "consistent", "mismatch"},
		{"no_price_card", func(s *provider.ZQStatement) { s.Card = nil }, "0.05412", "0.94588", "unverified", "unverified"},
		{"no_rates", func(s *provider.ZQStatement) { s.Rates = nil }, "", "", "unverified", "consistent"},
		{"no_peak", func(s *provider.ZQStatement) { s.Peak = nil }, "0.05412", "0.94588", "unverified", "unverified"},
		{"zero", func(s *provider.ZQStatement) { s.Rates = &provider.ZQRates{}; s.Quota = 0 }, "0", "0", "mismatch", "consistent"},
		{"half", func(s *provider.ZQStatement) { s.Rates = &provider.ZQRates{Output: 300000} }, "1.5", "-0.5", "mismatch", "consistent"},
		{"overflow_64", func(s *provider.ZQStatement) { s.Rates = &provider.ZQRates{Output: math.MaxInt64} }, "46116860184273.879035", "-46116860184272.879035", "mismatch", "consistent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sample
			tc.edit(&s)
			v := zqStatementView(s, time.Now())
			if v.RateStatus != tc.price || v.WindowStatus != tc.window || v.RecordedCredits != zqInt(s.Quota) {
				t.Fatalf("%+v", v)
			}
			if tc.linear == "" {
				if v.LinearCredits != nil || v.DeltaCredits != nil || v.Rates != nil {
					t.Fatal("invented missing amounts")
				}
			} else if v.LinearCredits == nil || v.DeltaCredits == nil || *v.LinearCredits != tc.linear || *v.DeltaCredits != tc.delta {
				t.Fatalf("%+v", v)
			}
		})
	}
}

func TestZQBeijingPeaks(t *testing.T) {
	for when, want := range map[string]bool{"2026-12-28 08:59": false, "2026-12-28 09:00": true, "2026-12-28 11:59": true, "2026-12-28 12:00": false, "2026-12-28 14:00": true, "2026-12-28 18:00": false, "2027-01-01 15:59": true, "2027-01-02 15:59": false, "2027-01-03 09:15": false} {
		d, err := time.Parse("2006-01-02 15:04 -0700", when+" +0800")
		if err != nil || zqPeak(d.UTC()) != want {
			t.Fatal(when, err)
		}
	}
}
