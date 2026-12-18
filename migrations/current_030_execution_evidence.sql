-- 041-P2: append-only execution evidence. It is never a settlement, usage or
-- cost authority; finalization_records, metering_events and upstream_attempts
-- remain the source of truth.

CREATE TABLE execution_evidence (
    id text PRIMARY KEY,
    outer_attempt_id text NOT NULL,
    source text NOT NULL CHECK (octet_length(source) BETWEEN 1 AND 32),
    source_event_id text NOT NULL CHECK (octet_length(source_event_id) BETWEEN 1 AND 128),
    evidence jsonb NOT NULL CHECK (jsonb_typeof(evidence)='object'),
    evidence_digest text NOT NULL CHECK (evidence_digest ~ '^[0-9a-f]{64}$'),
    observed_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(outer_attempt_id, source, source_event_id),
    FOREIGN KEY (outer_attempt_id) REFERENCES upstream_attempts(id)
);
CREATE INDEX execution_evidence_attempt ON execution_evidence(outer_attempt_id, recorded_at DESC, id DESC);
CREATE TRIGGER immutable_execution_evidence BEFORE UPDATE OR DELETE ON execution_evidence
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();

-- A same key with a different digest is retained for review instead of being
-- silently dropped or overwriting the earlier observation.
CREATE TABLE execution_evidence_conflicts (
    id text PRIMARY KEY,
    evidence_id text NOT NULL REFERENCES execution_evidence(id),
    incoming_digest text NOT NULL CHECK (incoming_digest ~ '^[0-9a-f]{64}$'),
    incoming_evidence jsonb NOT NULL CHECK (jsonb_typeof(incoming_evidence)='object'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TRIGGER immutable_execution_evidence_conflicts BEFORE UPDATE OR DELETE ON execution_evidence_conflicts
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();

REVOKE ALL ON execution_evidence FROM PUBLIC;
REVOKE ALL ON execution_evidence_conflicts FROM PUBLIC;
