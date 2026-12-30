#!/bin/sh
# Only runs inside the optional images. Keep secrets out of Compose, argv and logs.
set -eu

fail() {
    echo "Gateway startup stopped: $1" >&2
    exit 1
}

read_key() {
    key=$(cat "$1") || fail "cannot read $1"
    case "$key" in *[!a-f0-9]*) fail "invalid $1" ;; esac
    [ "${#key}" -eq 64 ] || fail "invalid $1"
    printf '%s\n' "$key"
}

# Generate only on first install. A damaged or incomplete restore must not rotate keys.
ensure_key() (
    umask 077
    if [ ! -e "$1" ]; then
        [ "$installed" = no ] || fail "restore missing $1 from backup"
        od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n' > "$1.tmp"
        read_key "$1.tmp" >/dev/null
        mv "$1.tmp" "$1"
    fi
    read_key "$1" >/dev/null
)

installed=no
case "$1" in
    new-api)
        umask 077
        cd /data
        if [ -e one-api.db ]; then installed=yes; fi
        ensure_key .session-key
        ensure_key .crypto-key
        SESSION_SECRET=$(read_key .session-key)
        CRYPTO_SECRET=$(read_key .crypto-key)
        export SESSION_SECRET CRYPTO_SECRET
        exec /new-api
        ;;
    sub-db|sub-redis)
        if [ "$1" = sub-db ]; then
            if [ -e "$PGDATA/PG_VERSION" ]; then installed=yes; fi
        elif [ -e /data/appendonlydir ] || [ -e /data/dump.rdb ]; then
            installed=yes
        fi
        # Only this dependency and Sub2API (gid 1000, read-only mount) share this file.
        ensure_key /run/auth/key
        chgrp 1000 /run/auth/key
        chmod 0640 /run/auth/key
        if [ "$1" = sub-db ]; then
            exec docker-entrypoint.sh postgres
        fi
        # Read the Redis configuration on stdin so requirepass is not a process argument.
        redis_key=$(read_key /run/auth/key)
        exec docker-entrypoint.sh redis-server - <<EOF
requirepass $redis_key
appendonly yes
EOF
        ;;
    sub2api)
        # The upstream entrypoint has already dropped privileges to sub2api.
        umask 077
        cd /app/data
        if [ -e .installed ] || [ -e config.yaml ]; then installed=yes; fi
        DATABASE_PASSWORD=$(read_key /run/db-auth/key)
        REDIS_PASSWORD=$(read_key /run/redis-auth/key)
        # Do not silently replace TOTP/JWT keys after a partial volume restore.
        has_schema=$(PGPASSWORD="$DATABASE_PASSWORD" PGCONNECT_TIMEOUT=5 psql -XAtw \
            -h "$DATABASE_HOST" -U "$DATABASE_USER" -d "$DATABASE_DBNAME" \
            -c "SELECT EXISTS (SELECT FROM pg_tables WHERE schemaname = 'public')")
        case "$installed:$has_schema" in
            yes:t|no:f) ;;
            no:t)
                # An interrupted first install can resume with its original secrets.
                [ -s .jwt-key ] && [ -s .totp-key ] && [ -s .initial-admin ] ||
                    fail "restore Sub2API data and secrets together with the database"
                ;;
            *) fail "installed Sub2API requires its original database" ;;
        esac
        ensure_key .jwt-key
        ensure_key .totp-key
        JWT_SECRET=$(read_key .jwt-key)
        TOTP_ENCRYPTION_KEY=$(read_key .totp-key)
        export DATABASE_PASSWORD REDIS_PASSWORD JWT_SECRET TOTP_ENCRYPTION_KEY
        if [ "$installed" = no ]; then
            ensure_key .initial-admin
            ADMIN_PASSWORD=$(read_key .initial-admin)
            export ADMIN_PASSWORD
        fi
        cd /app
        exec /app/sub2api
        ;;
    *) fail "unknown service" ;;
esac
