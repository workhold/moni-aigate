package server

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestUpstreamQualityLatencyCoverage(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	const outcomes = `SELECT ` + qualityOutcomeSQL + ` FROM (VALUES ($1::text)) a(delivery_state)
		CROSS JOIN (VALUES ($2::text, $3::text)) f(protocol_outcome, transport_end_reason)`
	for _, sample := range []struct{ state, protocol, reason, want string }{
		{"failed", "failed", "client_cancelled", "cancelled"},
		{"failed", "failed", "not_sent", "not_sent"},
		{"failed", "failed", "provider_error", "failed"},
		{"unknown", "incomplete", "platform_timeout", "failed"},
		{"sending", "", "", "unknown"},
	} {
		var result string
		if err := fixture.pool.QueryRow(t.Context(), outcomes, sample.state, sample.protocol, sample.reason).Scan(&result); err != nil || result != sample.want {
			t.Fatalf("unexpected attempt classification: %+v gave %s, %v", sample, result, err)
		}
	}
	const query = `WITH samples AS (
		SELECT ` + qualityLatencySQL + ` AS latency_ms
		FROM generate_series(0, $1::int + 3) idx
		CROSS JOIN LATERAL (SELECT idx<>$1 AS streaming) r
		CROSS JOIN LATERAL (SELECT idx<>$1+1 AS content_written) f
		CROSS JOIN LATERAL (SELECT now() AS created_at,
			CASE WHEN idx<>$1+2 THEN now()+interval '1 second' END AS completed_at,
			now() + (CASE WHEN idx=$1+3 THEN -1 ELSE idx END)*interval '1 millisecond' AS first_content_at) a
	) SELECT count(latency_ms), ` + qualityPercentileSQL + ` FROM samples`
	for _, size := range []int{49, 50} {
		var samples int
		var percentile *float64
		if err := fixture.pool.QueryRow(t.Context(), query, size).Scan(&samples, &percentile); err != nil {
			t.Fatal(err)
		}
		if samples != size || size == 49 && percentile != nil || size == 50 && (percentile == nil || math.Abs(*percentile-46.55) > 0.0001) {
			t.Fatalf("invalid latency for %d valid samples: got %d samples, P95 %v", size, samples, percentile)
		}
	}
}

func TestUpstreamQualityLatestCostAndStreamingSamples(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	admin, _ := probeAdmin(t, fixture)
	response := fixture.request(t, t.Context(), false, false)
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("completion HTTP %d", response.StatusCode)
	}
	var attempt string
	if err := fixture.pool.QueryRow(t.Context(), "SELECT id FROM upstream_attempts WHERE request_id=$1", response.Header.Get("X-Request-ID")).Scan(&attempt); err != nil {
		t.Fatal(err)
	}
	authExec(t, fixture.pool, `INSERT INTO attempt_cost_components(id,tenant_id,attempt_id,component_id,layer,source,source_event_id,revision,currency,basis,amount_micro,as_of,evidence_ref) VALUES
		($3,$1,$2,'fee','inner','fixture','fee-revision',1,'USD','contract',70,clock_timestamp(),'private-ref'),
		($4,$1,$2,'fee','inner','fixture','fee-revision',2,'USD','invoice',0,clock_timestamp(),'private-ref'),
		($5,$1,$2,'extra','inner','fixture','other-event',1,'CNY','invoice',9007199254740993,clock_timestamp(),'private-ref'),
		($6,$1,$2,'unresolved','inner','fixture','missing',1,'CNY','unknown',NULL,clock_timestamp(),'private-ref')`,
		fixture.tenant, attempt, uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString())
	result := keyPolicyHTTP(t, fixture.http.Config.Handler, http.MethodGet, "/api/platform/gateway-monitor/upstream?window=7d", "", admin, "", "", "", nil)
	requireAuthStatus(t, result, http.StatusOK)
	var reading struct {
		Summary struct {
			Attempts     int               `json:"attempts"`
			Pending      int               `json:"pending"`
			Streams      int               `json:"streams"`
			Samples      int               `json:"latency_samples"`
			P95          *float64          `json:"p95_ms"`
			Input        string            `json:"input_tokens"`
			Output       string            `json:"output_tokens"`
			UnknownCosts int               `json:"unknown_costs"`
			Costs        map[string]string `json:"costs"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(authData(t, result), &reading); err != nil {
		t.Fatal(err)
	}
	stats := reading.Summary
	if stats.Attempts != 1 || stats.Streams != 0 || stats.Samples != 0 || stats.P95 != nil || stats.Input != "10" || stats.Output != "5" ||
		stats.Pending != 1 || stats.UnknownCosts != 2 || stats.Costs["CNY"] != "9007199254740993" || stats.Costs["USD"] != "0" {
		t.Fatalf("cost revision, quantity or stream sample inflated: %+v", stats)
	}
}
