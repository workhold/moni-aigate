-- 041-P2: LiteLLM read-only management observations. Same semantics as
-- new_api_observations: one append-only row per attempt, including failures;
-- the latest two successful rows drive the configuration diff.

ALTER TABLE channel_versions
    DROP CONSTRAINT channel_versions_channel_kind_check,
    DROP CONSTRAINT channel_versions_kind_mode_check;
ALTER TABLE channel_versions
    ADD CONSTRAINT channel_versions_channel_kind_check
        CHECK (channel_kind IN ('direct','new_api','sub2api','openai_compatible_gateway','litellm')),
    ADD CONSTRAINT channel_versions_kind_mode_check
        CHECK (
            (channel_kind = 'direct' AND integration_mode <> 'external_relay')
            OR channel_kind IN ('new_api','sub2api','litellm')
            OR (channel_kind = 'openai_compatible_gateway' AND integration_mode = 'external_relay')
        );

CREATE TABLE litellm_model_observations (
    id text PRIMARY KEY,
    channel_id text NOT NULL,
    channel_version_id text NOT NULL,
    actor text NOT NULL REFERENCES users(id),
    connection_name text NOT NULL CHECK (octet_length(connection_name) BETWEEN 1 AND 80),
    admin_url text NOT NULL CHECK (octet_length(admin_url) BETWEEN 1 AND 512),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    error_code text NOT NULL CHECK (error_code IN ('','access_denied','read_failed','incomplete')),
    deployments jsonb,
    FOREIGN KEY (channel_version_id,channel_id) REFERENCES channel_versions(id,channel_id),
    CHECK ((error_code='' AND deployments IS NOT NULL AND jsonb_typeof(deployments)='array' AND jsonb_array_length(deployments)<=500)
        OR (error_code<>'' AND deployments IS NULL))
);
CREATE INDEX litellm_model_observations_latest ON litellm_model_observations(channel_version_id,observed_at DESC,id DESC);
CREATE TRIGGER immutable_litellm_model_observations BEFORE UPDATE OR DELETE ON litellm_model_observations
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();
REVOKE ALL ON litellm_model_observations FROM PUBLIC;
