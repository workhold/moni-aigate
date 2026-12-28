-- The channel history index groups rows by version before time. The supply
-- workbench needs time ranges and a bounded newest-first scan across versions.
CREATE INDEX upstream_attempts_channel_time ON upstream_attempts
    (channel_id, created_at DESC, id COLLATE "C" DESC);
