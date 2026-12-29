-- 041-P2: Sub2API read-only management observations. The connector only
-- stores safe account/group/proxy projections. OAuth/session credentials and
-- arbitrary downstream JSON never enter this table.

CREATE TABLE sub2api_admin_observations (
    id text PRIMARY KEY,
    channel_id text NOT NULL,
    channel_version_id text NOT NULL,
    actor text NOT NULL REFERENCES users(id),
    connection_name text NOT NULL CHECK (octet_length(connection_name) BETWEEN 1 AND 80),
    admin_url text NOT NULL CHECK (octet_length(admin_url) BETWEEN 1 AND 512),
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    error_code text NOT NULL CHECK (error_code IN ('','access_denied','read_failed','incomplete')),
    resources jsonb,
    FOREIGN KEY (channel_version_id,channel_id) REFERENCES channel_versions(id,channel_id),
    CHECK ((error_code='' AND resources IS NOT NULL AND jsonb_typeof(resources)='array' AND jsonb_array_length(resources)<=3000)
        OR (error_code<>'' AND resources IS NULL))
);
CREATE INDEX sub2api_admin_observations_latest ON sub2api_admin_observations(channel_version_id,observed_at DESC,id DESC);
CREATE TRIGGER immutable_sub2api_admin_observations BEFORE UPDATE OR DELETE ON sub2api_admin_observations
    FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();
REVOKE ALL ON sub2api_admin_observations FROM PUBLIC;
