package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/execution"
)

func TestExecutionEvidencePersistsForDirectSuccessWithoutChangingBilling(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	response := fixture.request(t, t.Context(), false, false)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("request HTTP %d", response.StatusCode)
	}
	requestID := response.Header.Get("X-Request-ID")
	waitForExecutionEvidence(t, fixture, requestID)
	var attemptID string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT id FROM upstream_attempts WHERE request_id=$1`, requestID).Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	var evidence execution.Evidence
	var raw []byte
	if err := fixture.pool.QueryRow(t.Context(), `SELECT evidence FROM execution_evidence WHERE outer_attempt_id=$1 AND source='execution'`, attemptID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := decodeExecutionEvidence(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.AdapterKind != execution.AdapterKind || evidence.OuterAttemptID != attemptID || evidence.ExecutionPolicyID != "policy_unbound" {
		t.Fatalf("unexpected evidence: %+v", evidence)
	}
	if evidence.DownstreamRequestID != execution.StatusMissing || evidence.ActualModel != execution.StatusUnknown {
		t.Fatalf("unobserved fields must stay missing: %+v", evidence)
	}
	var finalizations, metering, attempts int
	if err := fixture.pool.QueryRow(t.Context(), `SELECT
        (SELECT count(*) FROM finalization_records WHERE request_id=$1),
        (SELECT count(*) FROM metering_events WHERE request_id=$1),
        (SELECT count(*) FROM upstream_attempts WHERE request_id=$1)`, requestID).Scan(&finalizations, &metering, &attempts); err != nil {
		t.Fatal(err)
	}
	if finalizations != 1 || metering != 1 || attempts != 1 {
		t.Fatalf("evidence changed the authoritative facts: finalization=%d metering=%d attempts=%d", finalizations, metering, attempts)
	}
	var terminal execution.Evidence
	if err := fixture.pool.QueryRow(t.Context(), `SELECT evidence FROM execution_evidence WHERE outer_attempt_id=$1 AND source_event_id=$2`, attemptID, attemptID+":finalization").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &terminal); err != nil {
		t.Fatal(err)
	}
	if terminal.ProtocolOutcome != "completed" || !terminal.Committed || terminal.UsageStatus == execution.StatusUnknown {
		t.Fatalf("terminal evidence lost the authoritative outcome: %+v", terminal)
	}
}

func TestExecutionEvidenceStoreIdempotentAndConflict(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewaySuccess(t)}, nil)
	store := execution.NewStore(fixture.pool)
	response := fixture.request(t, t.Context(), false, false)
	_ = response.Body.Close()
	requestID := response.Header.Get("X-Request-ID")
	waitForExecutionEvidence(t, fixture, requestID)
	var attemptID string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT id FROM upstream_attempts WHERE request_id=$1`, requestID).Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var digest string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT evidence,evidence_digest FROM execution_evidence WHERE outer_attempt_id=$1`, attemptID).Scan(&raw, &digest); err != nil {
		t.Fatal(err)
	}
	var evidence execution.Evidence
	if err := decodeExecutionEvidence(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(t.Context(), evidence, attemptID+":execution", time.Now()); err != nil {
		t.Fatalf("same digest must be idempotent: %v", err)
	}
	conflicting := evidence
	conflicting.ActualModel = "changed-model"
	conflicting.EvidenceDigest = execution.DigestOf(conflicting)
	if conflicting.EvidenceDigest == digest {
		t.Fatalf("digest did not change: %s", digest)
	}
	if err := store.Record(t.Context(), conflicting, attemptID+":execution", time.Now()); !errors.Is(err, execution.ErrEvidenceConflict) {
		t.Fatalf("expected digest conflict, got %v", err)
	}
	var conflicts int
	if err := fixture.pool.QueryRow(t.Context(), `SELECT count(*) FROM execution_evidence_conflicts`).Scan(&conflicts); err != nil {
		t.Fatal(err)
	}
	if conflicts != 1 {
		t.Fatalf("expected one retained conflict, got %d", conflicts)
	}
	var current string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT evidence_digest FROM execution_evidence WHERE outer_attempt_id=$1`, attemptID).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if current != digest {
		t.Fatal("conflicting evidence overwrote the earlier observation")
	}
	if _, err := fixture.pool.Exec(t.Context(), `DELETE FROM execution_evidence WHERE outer_attempt_id=$1`, attemptID); err == nil {
		t.Fatal("evidence must be immutable")
	}
}

func decodeExecutionEvidence(raw []byte, evidence *execution.Evidence) error {
	return json.Unmarshal(raw, evidence)
}

func waitForExecutionEvidence(t *testing.T, fixture *gatewayFixture, requestID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		if err := fixture.pool.QueryRow(t.Context(), `SELECT count(*) FROM execution_evidence e
            JOIN upstream_attempts a ON a.id=e.outer_attempt_id
            WHERE a.request_id=$1 AND e.source_event_id LIKE '%:finalization'`, requestID).Scan(&count); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		if count > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("terminal execution evidence was not recorded")
}

func TestExecutionEvidenceRecordsStreamingAndInterruptedStream(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewayStream(t, true)}, nil)
	response := fixture.request(t, t.Context(), true, true)
	_ = response.Body.Close()
	requestID := response.Header.Get("X-Request-ID")
	waitForExecutionEvidence(t, fixture, requestID)
	var attemptID string
	if err := fixture.pool.QueryRow(t.Context(), `SELECT id FROM upstream_attempts WHERE request_id=$1`, requestID).Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	var terminal execution.Evidence
	var raw []byte
	if err := fixture.pool.QueryRow(t.Context(), `SELECT evidence FROM execution_evidence WHERE outer_attempt_id=$1 AND source_event_id=$2`, attemptID, attemptID+":finalization").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &terminal); err != nil {
		t.Fatal(err)
	}
	if terminal.ProtocolOutcome != "completed" || !terminal.Committed {
		t.Fatalf("streaming terminal evidence is wrong: %+v", terminal)
	}

	broken := newGatewayFixture(t, []http.HandlerFunc{func(writer http.ResponseWriter, request *http.Request) {
		gatewayValidateUpstream(t, request)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = writer.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"))
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		panic(http.ErrAbortHandler)
	}}, nil)
	brokenResponse := broken.request(t, t.Context(), true, true)
	_ = brokenResponse.Body.Close()
	brokenID := brokenResponse.Header.Get("X-Request-ID")
	waitForExecutionEvidence(t, broken, brokenID)
	var brokenAttempt string
	if err := broken.pool.QueryRow(t.Context(), `SELECT id FROM upstream_attempts WHERE request_id=$1`, brokenID).Scan(&brokenAttempt); err != nil {
		t.Fatal(err)
	}
	var brokenTerminal execution.Evidence
	if err := broken.pool.QueryRow(t.Context(), `SELECT evidence FROM execution_evidence WHERE outer_attempt_id=$1 AND source_event_id=$2`, brokenAttempt, brokenAttempt+":finalization").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &brokenTerminal); err != nil {
		t.Fatal(err)
	}
	if brokenTerminal.ProtocolOutcome == "completed" || brokenTerminal.Committed {
		t.Fatalf("interrupted stream must not look committed: %+v", brokenTerminal)
	}
	if brokenTerminal.TransportEndReason == "" {
		t.Fatalf("interrupted stream lost its transport reason: %+v", brokenTerminal)
	}
}
