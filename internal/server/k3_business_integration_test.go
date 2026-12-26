package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

// Replay only the durable decision, including the offer economics, request shape
// and candidate digest. A fresh catalog lookup could mask a stale decision.
func replayK3Decision(t *testing.T, f *gatewayFixture, requestID, upstream string) routing.RouteDecision {
	t.Helper()
	var decision routing.RouteDecision
	var actual string
	err := f.pool.QueryRow(t.Context(), `SELECT to_jsonb(d) || jsonb_build_object(
		'draw',d.draw::text,'candidates_digest',encode(d.candidates_digest,'hex')), a.upstream_model
		FROM route_decisions d JOIN upstream_attempts a ON a.id=d.attempt_id AND a.request_id=d.request_id
		JOIN request_records r ON r.id=d.request_id AND r.tenant_id=d.tenant_id
		WHERE d.tenant_id=$1 AND d.request_id=$2 AND r.key_id=$3`, f.tenant, requestID, f.key).Scan(&decision, &actual)
	if err != nil {
		t.Fatal(err)
	}
	if actual != upstream || decision.Sequence != 1 || decision.Degradation != "none" || len(decision.Candidates) != 2 ||
		decision.Request.Economics == nil || decision.Request.Economics.MaxOuterAttempts() != 1 {
		t.Fatalf("K3 decision lost its single-attempt offer: upstream=%q sequence=%d degradation=%q", actual, decision.Sequence, decision.Degradation)
	}
	if prior := decision.Request.PriorCost; !prior.Complete || prior.Vector == nil || len(prior.Vector) != 0 {
		t.Fatalf("missing or invalid first-dispatch cost basis: %+v", prior)
	}
	if _, err = routing.ReplayRoute(&decision); err != nil {
		t.Fatalf("replay K3 request %s: %v", requestID, err)
	}
	for _, candidate := range decision.Candidates {
		if candidate.BindingID == decision.SelectedBindingID && candidate.PhysicalModelID == decision.SelectedPhysicalModelID &&
			candidate.UpstreamModel == actual && candidate.QualityTier == "standard" && candidate.FilterReason == "" {
			return decision
		}
	}
	t.Fatalf("selected model did not match the actual K3 attempt: %s", actual)
	return decision
}

func assertK3Charged(t *testing.T, f *gatewayFixture, requestID string) {
	t.Helper()
	v := f.state(t, requestID)
	if v.attempts != 1 || v.settlements != 1 || v.billing != "settled" || v.reservation != "settled" ||
		v.amount <= 0 || v.charge != v.amount || v.usage != "confirmed_final" || v.keyHeld != 0 || v.held != 0 {
		t.Fatalf("K3 fixed full settlement: %+v", v)
	}
	var reason string
	var input, output int64
	err := f.pool.QueryRow(t.Context(), `SELECT s.reason, meter_event_quantity(e.id,'text_input_token'),
		meter_event_quantity(e.id,'text_output_token') FROM settlements s
		JOIN request_records r ON r.id=s.request_id JOIN finalization_records z ON z.id=r.latest_finalization_id
		JOIN metering_events e ON e.id=z.event_id WHERE s.request_id=$1`, requestID).Scan(&reason, &input, &output)
	if err != nil || reason != "charged_fixed_full_reservation" || input != 10 || output != 5 {
		t.Fatalf("fixed full charge or final quantities: %q %d/%d err=%v", reason, input, output, err)
	}
}

func TestK3DynamicSessionReplayAndPreDispatchAlternative(t *testing.T) {
	const primary, alternative = "deepseek-chat", "glm-4.7-air"
	var sent atomic.Value
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode dispatched model: %v", err)
		}
		sent.Store(body.Model)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, gatewayJSON)
	}
	f := newGatewayFixture(t, []http.HandlerFunc{handler}, nil)
	publishGatewayK3OfferWithStickiness(t, f, &routing.StickinessPolicy{Enabled: true, MaxAgeS: 300, BreakOn: []string{"quality", "cost", "health"}})
	send := func(session, want string, extra map[string]any) routing.RouteDecision {
		t.Helper()
		before := f.posts.Load()
		response := k3GatewayPost(t, f, session, extra)
		var result struct{ Model string }
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || response.StatusCode != http.StatusOK ||
			result.Model != "k3-dynamic" || f.posts.Load() != before+1 || sent.Load() != want {
			t.Fatalf("K3 request: status=%d model=%s dispatched=%v want=%s posts=%d err=%v", response.StatusCode, result.Model, sent.Load(), want, f.posts.Load()-before, err)
		}
		id := response.Header.Get("X-Request-ID")
		assertK3Charged(t, f, id)
		return replayK3Decision(t, f, id, want)
	}

	session := uuid.NewString()
	first := send(session, primary, nil)
	target, err := f.server.Catalog.RouteSession(t.Context(), f.tenant, session)
	if err != nil || target == nil || first.Sticky != "establish" || target.PhysicalModelID != first.SelectedPhysicalModelID {
		t.Fatalf("K3 session not established: %q target=%+v err=%v", first.Sticky, target, err)
	}
	// The same order without an existing session picks the other model.
	order := map[string]any{"route": map[string]any{"order": []string{alternative}}}
	second := send(session, primary, order)
	if second.Sticky != "inherit" || second.Request.SessionID != session || second.Request.Sticky == nil ||
		*second.Request.Sticky != *target || second.SelectedBindingID != first.SelectedBindingID || second.RequestID == first.RequestID {
		t.Fatalf("second request did not inherit the K3 binding: sticky=%q", second.Sticky)
	}
	send("", alternative, order)

	// Disqualify only the primary before admission. Its channel remains healthy
	// and is shared with the still-eligible alternative.
	tag, err := f.pool.Exec(t.Context(), `INSERT INTO quality_evidence_withdrawals(evidence_id,withdrawn_by,reason)
		SELECT id,approved_by,'K3 primary withdrawn' FROM quality_evidence WHERE physical_model_id=$1`, first.SelectedPhysicalModelID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("withdraw primary quality evidence: rows=%d err=%v", tag.RowsAffected(), err)
	}
	next := send(session, alternative, nil)
	if next.PolicyVersionID != first.PolicyVersionID || next.Request.Economics.OfferVersionID() != first.Request.Economics.OfferVersionID() ||
		next.SelectedPhysicalModelID == first.SelectedPhysicalModelID {
		t.Fatal("candidate switch changed the K3 offer or kept the withdrawn physical model")
	}
	for _, candidate := range next.Candidates {
		if candidate.UpstreamModel == primary && candidate.FilterReason == "quality_evidence_withdrawn" {
			// Withdrawal cannot rewrite the historical selection.
			replayK3Decision(t, f, first.RequestID, primary)
			return
		}
	}
	t.Fatal("first dispatch did not explain the primary exclusion")
}

func k3StreamEvents(t *testing.T, response *http.Response) []string {
	t.Helper()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("K3 stream status=%d type=%s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	wire, err := io.ReadAll(io.LimitReader(response.Body, 65536))
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, frame := range strings.Split(strings.TrimSpace(string(wire)), "\n\n") {
		data, ok := strings.CutPrefix(frame, "data: ")
		if !ok {
			t.Fatalf("unexpected K3 stream frame: %q", frame)
		}
		if data == "[DONE]" {
			events = append(events, "done")
			continue
		}
		var chunk struct {
			Model   string
			Error   *struct{ Code string }
			Choices []struct {
				Delta  struct{ Content string }
				Finish string `json:"finish_reason"`
			}
			Usage *struct {
				Input  int64 `json:"prompt_tokens"`
				Output int64 `json:"completion_tokens"`
				Total  int64 `json:"total_tokens"`
			}
		}
		if err = json.Unmarshal([]byte(data), &chunk); err != nil {
			t.Fatal(err)
		}
		switch {
		case chunk.Error != nil:
			events = append(events, chunk.Error.Code)
		case chunk.Model != "k3-dynamic":
			t.Fatalf("chunk did not echo the K3 product: %q", chunk.Model)
		case chunk.Usage != nil:
			if len(chunk.Choices) != 0 || chunk.Usage.Input != 10 || chunk.Usage.Output != 5 || chunk.Usage.Total != 15 {
				t.Fatalf("unexpected K3 usage chunk: %+v", chunk.Usage)
			}
			events = append(events, "usage")
		case len(chunk.Choices) != 1:
			t.Fatal("unexpected choice count in K3 stream")
		case chunk.Choices[0].Finish == "stop":
			events = append(events, "stop")
		default:
			events = append(events, chunk.Choices[0].Delta.Content)
		}
	}
	return events
}

func TestK3DynamicStreamUsageAndRecovery(t *testing.T) {
	const conflicting = `{"id":"local-result","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":6,"total_tokens":16}}`
	for _, tc := range []struct {
		name, state    string
		upstream, want []string
	}{
		{"repeated usage", "confirmed_final", []string{gatewayContent, gatewayFinish, gatewayUsage, gatewayUsage, "[DONE]"}, []string{"hello", "stop", "usage", "done"}},
		{"conflicting usage", "conflicting", []string{gatewayContent, gatewayFinish, gatewayUsage, conflicting, "[DONE]"}, []string{"hello", "stop", "billing_pending"}},
		{"interrupted after content", "missing", []string{gatewayContent}, []string{"hello", "stream_failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := func(w http.ResponseWriter, r *http.Request) {
				var input struct {
					Model  string
					Stream bool
				}
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Model != "deepseek-chat" || !input.Stream {
					t.Errorf("K3 stream dispatched incorrectly: %+v err=%v", input, err)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range tc.upstream {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
				}
			}
			f := newGatewayFixture(t, []http.HandlerFunc{handler}, nil)
			publishGatewayK3Offer(t, f)
			response := k3GatewayPost(t, f, "", map[string]any{"stream": true, "stream_options": map[string]bool{"include_usage": true}})
			if got := k3StreamEvents(t, response); !slices.Equal(got, tc.want) || f.posts.Load() != 1 {
				t.Fatalf("events=%v want=%v posts=%d", got, tc.want, f.posts.Load())
			}
			id := response.Header.Get("X-Request-ID")
			if tc.state == "confirmed_final" {
				assertK3Charged(t, f, id)
				return
			}
			assertK3Pending(t, f, id, tc.state)
			if tc.state != "missing" {
				return
			}
			// Make the request eligible for real recovery without expiring
			// the financial reservation or depending on a wall-clock sleep.
			if _, err := f.pool.Exec(t.Context(), `UPDATE request_records SET request_deadline=clock_timestamp()-interval '1 second' WHERE id=$1`, id); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(t.Context(), `UPDATE recovery_jobs SET next_run_at=clock_timestamp() WHERE request_id=$1`, id); err != nil {
				t.Fatal(err)
			}
			recovery, err := billing.New(f.pool).Recover(t.Context(), billing.RecoverInput{})
			if err != nil || recovery.Processed != 1 || recovery.Pending != 1 || recovery.Released != 0 || recovery.Settled != 0 {
				t.Fatalf("interrupted K3 recovery: %+v err=%v", recovery, err)
			}
			assertK3Pending(t, f, id, tc.state)
		})
	}
}

func assertK3Pending(t *testing.T, f *gatewayFixture, id, usage string) {
	t.Helper()
	v := f.state(t, id)
	if !v.content || v.usage != usage || v.billing != "pending_reconciliation" || v.reservation != "pending_reconciliation" ||
		v.amount <= 0 || v.held != v.amount || v.keyHeld != v.amount || v.spent != 0 || v.settlements != 0 || v.attempts != 1 || f.posts.Load() != 1 {
		t.Fatalf("K3 uncertain usage changed the hold or replayed: %+v posts=%d", v, f.posts.Load())
	}
	var pending bool
	err := f.pool.QueryRow(t.Context(), `SELECT a.cost_status='unknown' AND a.cost_amount IS NULL AND
		e.retail_usage_state=$2 AND e.supplier_usage_state=$2 AND c.reason='usage_unconfirmed'
		FROM upstream_attempts a JOIN metering_events e ON e.attempt_id=a.id
		JOIN reconciliation_cases c ON c.request_id=a.request_id WHERE a.request_id=$1`, id, usage).Scan(&pending)
	if err != nil || !pending {
		t.Fatalf("missing K3 metering evidence, unknown cost or reconciliation: %v", err)
	}
}

func TestK3DynamicUnknownFirstEventReleasesWithoutRetry(t *testing.T) {
	f := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: error\ndata: {\"error\":{\"code\":\"untrusted_error\"}}\n\n")
	}}, nil)
	publishGatewayK3Offer(t, f)
	response := k3GatewayPost(t, f, "", map[string]any{"stream": true})
	if response.StatusCode < 400 || strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("first event failure committed a K3 stream: HTTP %d", response.StatusCode)
	}
	id := response.Header.Get("X-Request-ID")
	v := f.state(t, id)
	var reason string
	err := f.pool.QueryRow(t.Context(), "SELECT reason FROM settlements WHERE request_id=$1", id).Scan(&reason)
	if err != nil || reason != "released_no_delivery" || v.content || v.reservation != "released" || v.settlements != 1 ||
		v.charge != 0 || v.held != 0 || v.keyHeld != 0 || v.spent != 0 || v.attempts != 1 || f.posts.Load() != 1 {
		t.Fatalf("unknown first event released incorrectly or replayed: %+v reason=%q posts=%d err=%v", v, reason, f.posts.Load(), err)
	}
}
