-- One immutable, original-unit observation. This is deliberately not a cost
-- component, a customer meter, or a supplier-to-fiat conversion rate.
CREATE TABLE zq_credit_statements (
    attempt_id text PRIMARY KEY,
    tenant_id text NOT NULL,
    request_id text NOT NULL,
    actor text NOT NULL REFERENCES users(id),
    operation_digest text NOT NULL UNIQUE CHECK (operation_digest ~ '^[0-9a-f]{64}$'),
    downstream_digest text NOT NULL UNIQUE CHECK (downstream_digest ~ '^[0-9a-f]{64}$'),
    statement jsonb NOT NULL CHECK (jsonb_typeof(statement)='object' AND octet_length(statement::text)<=4096),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (tenant_id, attempt_id, request_id) REFERENCES upstream_attempts(tenant_id,id,request_id)
);
CREATE TRIGGER immutable_zq_credit_statements BEFORE UPDATE OR DELETE ON zq_credit_statements
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();
REVOKE ALL ON zq_credit_statements FROM PUBLIC;

-- Refuse to attribute an upstream debit to multiple executions. Compare IDs
-- inside PostgreSQL without copying the upstream value into SQL parameters.
CREATE INDEX execution_evidence_downstream_lookup ON execution_evidence ((evidence->>'downstream_request_id'))
    WHERE source='execution' AND source_event_id=outer_attempt_id||':execution'
      AND length(evidence->>'downstream_request_id') BETWEEN 1 AND 128;
