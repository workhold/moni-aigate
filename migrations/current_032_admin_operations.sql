-- 041-P2: durable facts for downstream gateway writes. This slice persists
-- intent and state only; it never issues a downstream write. The partial
-- unique index is the single-writer guarantee: two non-terminal operations
-- for one resource would race and overwrite each other's desired state.

CREATE TABLE admin_operations (
    id text PRIMARY KEY,
    kind text NOT NULL CHECK (octet_length(kind) BETWEEN 1 AND 32),
    resource_type text NOT NULL CHECK (octet_length(resource_type) BETWEEN 1 AND 64),
    resource_id text NOT NULL CHECK (octet_length(resource_id) BETWEEN 1 AND 256),
    baseline_digest text NOT NULL CHECK (baseline_digest ~ '^[0-9a-f]{64}$'),
    desired jsonb NOT NULL CHECK (jsonb_typeof(desired)='object'),
    actor text NOT NULL REFERENCES users(id),
    state text NOT NULL CHECK (state IN ('prepared','dispatching','submitted','applied','rejected','partial_needs_review','unknown')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (updated_at >= created_at)
);

-- One non-terminal operation per resource. 'unknown' stays non-terminal on
-- purpose: it must block new desired state until the original fact is clear.
CREATE UNIQUE INDEX admin_operations_single_writer
    ON admin_operations(kind, resource_type, resource_id)
    WHERE state IN ('prepared','dispatching','submitted','unknown');
CREATE INDEX admin_operations_history ON admin_operations(created_at DESC, id DESC);

-- Append-only transition log. read-back digests land here, never on the
-- operation row, so the original desired and baseline stay immutable.
CREATE TABLE admin_operation_events (
    id text PRIMARY KEY,
    operation_id text NOT NULL REFERENCES admin_operations(id),
    actor text NOT NULL REFERENCES users(id),
    from_state text NOT NULL CHECK (from_state IN ('prepared','dispatching','submitted','applied','rejected','partial_needs_review','unknown')),
    to_state text NOT NULL CHECK (to_state IN ('prepared','dispatching','submitted','applied','rejected','partial_needs_review','unknown')),
    reason text NOT NULL CHECK (octet_length(reason) BETWEEN 1 AND 256),
    readback_digest text CHECK (readback_digest IS NULL OR readback_digest ~ '^[0-9a-f]{64}$'),
    created_txid bigint NOT NULL DEFAULT txid_current(),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (from_state <> to_state)
);
CREATE INDEX admin_operation_events_operation
    ON admin_operation_events(operation_id, created_at DESC, id DESC);

CREATE TRIGGER immutable_admin_operation_events BEFORE UPDATE OR DELETE ON admin_operation_events
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();

-- desired and baseline are the operator's frozen intent. Only state and
-- updated_at may change, and only through a recorded transition.
CREATE FUNCTION freeze_admin_operation_intent() RETURNS trigger AS $$
BEGIN
    IF NEW.id <> OLD.id OR NEW.kind <> OLD.kind OR NEW.resource_type <> OLD.resource_type
        OR NEW.resource_id <> OLD.resource_id OR NEW.baseline_digest <> OLD.baseline_digest
        OR NEW.desired <> OLD.desired OR NEW.actor <> OLD.actor OR NEW.created_at <> OLD.created_at THEN
        RAISE EXCEPTION 'admin operation intent is immutable';
    END IF;
    -- A state change is only legal when this same transaction already wrote
    -- the matching event. That makes an out-of-band UPDATE fail even for the
    -- table owner, and keeps the transition log authoritative.
    IF NEW.state <> OLD.state AND NOT EXISTS (
        SELECT 1 FROM admin_operation_events event
        WHERE event.operation_id = OLD.id AND event.from_state = OLD.state
          AND event.to_state = NEW.state AND event.created_txid = txid_current()
    ) THEN
        RAISE EXCEPTION 'admin operation state change requires a transition event';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER immutable_admin_operation_intent BEFORE UPDATE ON admin_operations
    FOR EACH ROW EXECUTE FUNCTION freeze_admin_operation_intent();

REVOKE ALL ON admin_operations FROM PUBLIC;
REVOKE ALL ON admin_operation_events FROM PUBLIC;
