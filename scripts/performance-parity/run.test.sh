#!/usr/bin/env bash
set -Eeuo pipefail

repo_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/moni-performance-parity-test.XXXXXX")
clean_repo="$tmp/repo"
cleanup() {
  rm -rf "$tmp"
}
trap cleanup EXIT
git init -q "$clean_repo"
git -C "$clean_repo" config user.email test@example.invalid
git -C "$clean_repo" config user.name test
mkdir -p "$clean_repo/scripts/performance-parity"
cp "$repo_dir/scripts/performance-parity/run.sh" "$clean_repo/scripts/performance-parity/run.sh"
chmod +x "$clean_repo/scripts/performance-parity/run.sh"
git -C "$clean_repo" add scripts/performance-parity/run.sh
git -C "$clean_repo" commit -qm baseline
runner="$clean_repo/scripts/performance-parity/run.sh"

cat >"$tmp/profile.json" <<'JSON'
{
  "status": "verified",
  "profile_id": "fixed-4cpu-8gib-v1",
  "source_commit_sha": "0000000000000000000000000000000000000000",
  "source_tree_sha256": "0000000000000000000000000000000000000000000000000000000000000000",
  "clock_skew_verified": true,
  "components": {}
}
JSON
if PERF_RESOURCE_PROFILE="$tmp/profile.json" PERF_ROUNDS=3 PERF_OUTPUT_DIR="$tmp/out-mismatch" PERF_DATABASE_URL='postgres://dedicated' "$runner"; then
  echo "resource profile source mismatch was accepted" >&2
  exit 1
fi
[ ! -e "$tmp/out-mismatch" ] || { echo "mismatch created an output directory" >&2; exit 1; }

python3 - "$tmp/profile.json" <<'PY'
import json, sys
path = sys.argv[1]
with open(path, encoding="utf-8") as fh:
    value = json.load(fh)
value["status"] = "not_verified"
with open(path, "w", encoding="utf-8") as fh:
    json.dump(value, fh)
PY
if PERF_RESOURCE_PROFILE="$tmp/profile.json" PERF_ROUNDS=3 PERF_OUTPUT_DIR="$tmp/out-status" PERF_DATABASE_URL='postgres://dedicated' "$runner"; then
  echo "unverified resource profile was accepted" >&2
  exit 1
fi
[ ! -e "$tmp/out-status" ] || { echo "unverified profile created an output directory" >&2; exit 1; }

if PERF_RESOURCE_PROFILE="$tmp/profile.json" PERF_ROUNDS=2 PERF_OUTPUT_DIR="$tmp/out-rounds" PERF_DATABASE_URL='postgres://dedicated' "$runner"; then
  echo "non-three-round run was accepted" >&2
  exit 1
fi
[ ! -e "$tmp/out-rounds" ] || { echo "invalid rounds created an output directory" >&2; exit 1; }
echo "performance parity guard tests passed"
