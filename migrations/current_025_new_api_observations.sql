CREATE TABLE new_api_observations (
    id text PRIMARY KEY,
    channel_id text NOT NULL,
    channel_version_id text NOT NULL,
    actor text NOT NULL REFERENCES users(id),
    connection_name text NOT NULL CHECK (octet_length(connection_name) BETWEEN 1 AND 80),
    admin_url text NOT NULL CHECK (octet_length(admin_url) BETWEEN 1 AND 512),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    error_code text NOT NULL CHECK (error_code IN ('','access_denied','read_failed','incomplete')),
    channels jsonb,
    FOREIGN KEY (channel_version_id,channel_id) REFERENCES channel_versions(id,channel_id),
    CHECK ((error_code='' AND channels IS NOT NULL AND jsonb_typeof(channels)='array' AND jsonb_array_length(channels)<=500)
        OR (error_code<>'' AND channels IS NULL))
);
CREATE INDEX new_api_observations_latest ON new_api_observations(channel_version_id,observed_at DESC,id DESC);
CREATE TRIGGER immutable_new_api_observations BEFORE UPDATE OR DELETE ON new_api_observations
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();
REVOKE ALL ON new_api_observations FROM PUBLIC;
