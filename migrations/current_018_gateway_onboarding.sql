ALTER TABLE channel_versions
    DROP CONSTRAINT channel_versions_channel_kind_check,
    DROP CONSTRAINT channel_versions_kind_mode_check;
ALTER TABLE channel_versions
    ADD CONSTRAINT channel_versions_channel_kind_check
        CHECK (channel_kind IN ('direct','new_api','sub2api','openai_compatible_gateway')),
    ADD CONSTRAINT channel_versions_kind_mode_check
        CHECK (
            (channel_kind = 'direct' AND integration_mode <> 'external_relay')
            OR channel_kind IN ('new_api','sub2api')
            OR (channel_kind = 'openai_compatible_gateway' AND integration_mode = 'external_relay')
        );

CREATE TABLE gateway_onboarding_probes (
    id text PRIMARY KEY,
    actor text NOT NULL REFERENCES users(id),
    discovery_id text NOT NULL REFERENCES channel_model_discoveries(id),
    upstream_model text NOT NULL CHECK(octet_length(upstream_model) BETWEEN 1 AND 200),
    output_limit_field text NOT NULL CHECK(output_limit_field IN ('max_tokens','max_completion_tokens')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(discovery_id,upstream_model)
);

CREATE TABLE gateway_onboarding_probe_results (
    probe_id text PRIMARY KEY REFERENCES gateway_onboarding_probes(id),
    protocol_success boolean NOT NULL,
    usage_status text NOT NULL CHECK(usage_status IN ('confirmed_final','provisional','missing','conflicting')),
    consumption text NOT NULL CHECK(consumption IN ('confirmed','not_sent','rejected_no_consumption','unknown')),
    error_code text NOT NULL CHECK(error_code = '' OR error_code ~ '^[a-z][a-z0-9_]{0,79}$'),
    latency_ms bigint NOT NULL CHECK(latency_ms >= 0),
    completed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((error_code = '') = (protocol_success AND usage_status = 'confirmed_final')),
    CHECK ((consumption = 'confirmed') = (protocol_success AND usage_status = 'confirmed_final'))
);

CREATE TRIGGER immutable_gateway_onboarding_probe BEFORE UPDATE OR DELETE ON gateway_onboarding_probes
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();
CREATE TRIGGER immutable_gateway_onboarding_probe_result BEFORE UPDATE OR DELETE ON gateway_onboarding_probe_results
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();
REVOKE ALL ON gateway_onboarding_probes,gateway_onboarding_probe_results FROM PUBLIC;
