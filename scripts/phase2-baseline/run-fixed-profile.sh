#!/usr/bin/env bash
set -Eeuo pipefail

# Reproducible entry point for the 032 fixed-resource profile. This wrapper
# validates the profile contract before delegating to the Go runner. It does
# not provision resources, create credentials, or turn a local run into an
# acceptance result.

repo_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
config=""
output=""
mode=""
usage() {
  cat >&2 <<'USAGE'
usage: scripts/phase2-baseline/run-fixed-profile.sh \
  --config PATH --output PATH --execute|--finalize

--execute creates a new measurement directory and runs three 60s/300s repeats.
--finalize performs no network load and requires correctness.json bound to the
same immutable measurement. The API key is read by the Go runner from the
API key environment name in the config.
USAGE
}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --config) [ "$#" -ge 2 ] || { usage; exit 2; }; config=$2; shift 2 ;;
    --output) [ "$#" -ge 2 ] || { usage; exit 2; }; output=$2; shift 2 ;;
    --execute|--finalize) [ -z "$mode" ] || { echo "choose only one mode" >&2; exit 2; }; mode=${1#--}; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1" >&2; usage; exit 2 ;;
  esac
done
[ -n "$config" ] && [ -n "$output" ] && [ -n "$mode" ] || { usage; exit 2; }

python3 - "$config" <<'PY'
import json, pathlib, sys
path = pathlib.Path(sys.argv[1])
with path.open(encoding="utf-8") as fh:
    cfg = json.load(fh)
expected = {
    "application": ("4", "8GiB"),
    "postgresql": ("2", "4GiB"),
    "load_generator": ("2", "2GiB"),
    "mock": ("1", "1GiB"),
}
for name, (cpu, memory) in expected.items():
    value = cfg.get("resources", {}).get(name, {})
    if (value.get("cpu"), value.get("memory")) != (cpu, memory):
        raise SystemExit(f"{name} must use fixed profile {cpu}/{memory}")
load = cfg.get("load", {})
if {k: load.get(k) for k in ("concurrent_clients", "expected_active_streams", "warmup_seconds", "sample_seconds", "repeats")} != {
    "concurrent_clients": 100, "expected_active_streams": 100,
    "warmup_seconds": 60, "sample_seconds": 300, "repeats": 3,
}:
    raise SystemExit("load must be 100 clients, 60s warmup, 300s sample, repeated three times")
if load.get("rotation_order") != ["moni", "moni", "moni"]:
    raise SystemExit("rotation_order must contain three explicit moni entries")
if cfg.get("connection", {}).get("cache") != "disabled":
    raise SystemExit("cache must be disabled for the fixed profile")
if cfg.get("commercial_chain", {}).get("wallet_hard_reservation") is not True:
    raise SystemExit("wallet_hard_reservation is required")
PY

if [ "$mode" = execute ] && [ -e "$output" ]; then
  echo "execute output already exists: $output" >&2
  exit 2
fi
if [ "$mode" = finalize ] && [ ! -d "$output" ]; then
  echo "finalize output directory does not exist: $output" >&2
  exit 2
fi
cd "$repo_dir"
exec go run ./scripts/phase2-baseline -config "$config" -output "$output" "-$mode"
