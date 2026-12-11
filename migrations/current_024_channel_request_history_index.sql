CREATE INDEX upstream_attempts_channel_version_time ON upstream_attempts
    (channel_id, channel_version_id, created_at DESC, id COLLATE "C" DESC);
