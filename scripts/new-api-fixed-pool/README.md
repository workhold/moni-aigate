# New API fixed-pool test-only audit

This command audits a **redacted observation** of a fixed New API inner pool. It
is a test-only evidence tool. It never writes New API configuration, sends a
model request, accepts a client-supplied credential, or turns an aigate relay
response into proof of an inner dispatch.

```sh
go run ./scripts/new-api-fixed-pool \
  --manifest /private/pool.json \
  --channels /private/channels.json \
  --dispatch /private/dispatch.json
```

`manifest.json` binds an immutable `pool_version`, canonical `pool_digest`,
physical model, retry generation and the list of New API channel IDs. The
`channels.json` file is a redacted result of the read-only `/api/channel/`
observation. Each member must be active and expose the expected model and
mapping. `dispatch.json` is optional and must contain a separately captured
inner request ID, selected channel, actual model, account pseudonym and the
same pool generation. It must be produced by a trusted local New API log or
instrumentation path. An outer aigate `X-Request-Id` is not an inner request
ID.

The command exits 0 only for `status=proven`. Missing or invalid inner dispatch
evidence returns `status=unproven`, `commercial_eligible=false` and exit 1.
That result is intentional. It does not qualify the pool for commercial use.
Malformed or digest-inconsistent input returns exit 2.

No production route, migration or HTTP endpoint is added by this tool.
