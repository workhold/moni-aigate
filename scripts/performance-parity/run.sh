#!/usr/bin/env bash
set -Eeuo pipefail

# Fixed-resource 032 diagnostic runner. This is deliberately opt-in and
# fail-closed. It runs the existing TestCapacityConcurrentStreams fixture
# three times and emits one immutable JSON report per round plus summary.json.
# It does not claim the 50ms target, competitor parity, production readiness,
# or resource verification from declared configuration alone.

repo_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
profile=${PERF_RESOURCE_PROFILE:-}
rounds=${PERF_ROUNDS:-}
output=${PERF_OUTPUT_DIR:-}
db_url=${PERF_DATABASE_URL:-}

[ -n "$profile" ] || { echo "PERF_RESOURCE_PROFILE is required" >&2; exit 2; }
[ -f "$profile" ] || { echo "PERF_RESOURCE_PROFILE does not exist: $profile" >&2; exit 2; }
[ "$rounds" = 3 ] || { echo "PERF_ROUNDS must be exactly 3" >&2; exit 2; }
[ -n "$output" ] || { echo "PERF_OUTPUT_DIR is required" >&2; exit 2; }
[ -n "$db_url" ] || { echo "PERF_DATABASE_URL must point to the dedicated PostgreSQL database" >&2; exit 2; }
[ ! -e "$output" ] || { echo "PERF_OUTPUT_DIR already exists: $output" >&2; exit 2; }

commit=$(git -C "$repo_dir" rev-parse HEAD)
tree=$(git -C "$repo_dir" rev-parse HEAD^{tree})
if [ -n "$(git -C "$repo_dir" status --porcelain)" ]; then
  echo "working tree must be clean for a fixed-resource run" >&2
  exit 2
fi

profile_json=$(python3 - "$profile" "$commit" "$tree" <<'PY'
import json, pathlib, sys
path = pathlib.Path(sys.argv[1]).resolve()
commit = sys.argv[2]
tree = sys.argv[3]
with path.open(encoding="utf-8") as fh:
    value = json.load(fh)
import re
if value.get("status") != "verified":
    raise SystemExit("resource profile status must be verified")
if not re.fullmatch(r"[0-9a-f]{40}", value.get("source_commit_sha", "")):
    raise SystemExit("resource profile source_commit_sha must be 40 lowercase hex characters")
if not re.fullmatch(r"[0-9a-f]{64}", value.get("source_tree_sha256", "")):
    raise SystemExit("resource profile source_tree_sha256 must be 64 lowercase hex characters")
if value["source_commit_sha"] != commit or value["source_tree_sha256"] != tree:
    raise SystemExit("resource profile source identity does not match the clean checkout")
if value.get("profile_id") != "fixed-4cpu-8gib-v1":
    raise SystemExit("resource profile_id must be fixed-4cpu-8gib-v1")
if value.get("clock_skew_verified") is not True:
    raise SystemExit("resource clock skew must be independently verified")
expected = {
    "application": ("4", "8GiB"),
    "postgresql": ("2", "4GiB"),
    "load_generator": ("2", "2GiB"),
    "mock": ("1", "1GiB"),
}
for name, (cpu, memory) in expected.items():
    component = value.get("components", {}).get(name, {})
    if component.get("verified") is not True or (component.get("cpu"), component.get("memory")) != (cpu, memory):
        raise SystemExit(f"{name} is not independently verified at {cpu}/{memory}")
    samples = component.get("samples_jsonl")
    if not samples:
        raise SystemExit(f"{name}.samples_jsonl is required")
    sample_path = pathlib.Path(samples)
    if not sample_path.is_absolute():
        sample_path = path.parent / sample_path
    if not sample_path.is_file() or len(sample_path.read_text(encoding="utf-8").splitlines()) < 2:
        raise SystemExit(f"{name}.samples_jsonl needs at least two samples")
print(json.dumps({"profile": str(path), "profile_id": value["profile_id"]}, separators=(",", ":")))
PY
)

mkdir -p "$output"
printf '%s\n' "$profile_json" >"$output/profile-binding.json"

for round in 1 2 3; do
  report="$output/round-${round}.json"
  log="$output/round-${round}.log"
  echo "starting fixed-resource round ${round}/3"
  (
    cd "$repo_dir"
    TEST_DATABASE_URL="$db_url" \
    MONI_CAPACITY_TEST=true \
    MONI_CAPACITY_CONCURRENCY=100 \
    MONI_CAPACITY_DB_POOL=32 \
    MONI_CAPACITY_REPORT="$report" \
      go test -race -p 1 ./internal/server -run '^TestCapacityConcurrentStreams$' -count=1 -timeout 1200s
  ) 2>&1 | tee "$log"
  [ -s "$report" ] || { echo "round ${round} did not produce a capacity report" >&2; exit 1; }
  python3 - "$report" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as fh:
    value = json.load(fh)
results = value.get("results", {})
load = value.get("load", {})
if results.get("successful_done") != load.get("requests") or results.get("ledger_balanced") is not True:
    raise SystemExit("capacity report did not pass its own correctness gates")
if value.get("environment", {}).get("target_environment_verified") is True:
    raise SystemExit("local capacity fixture cannot self-declare target verification")
PY
done

python3 - "$output" "$profile_json" "$commit" "$tree" <<'PY'
import json, pathlib, sys
out = pathlib.Path(sys.argv[1])
profile = json.loads(sys.argv[2])
summary = {
    "schema_version": 1,
    "status": "PASS",
    "conclusion": "diagnostic_only_not_032_acceptance",
    "commit": sys.argv[3],
    "tree": sys.argv[4],
    "profile": profile,
    "rounds": 3,
    "reports": [f"round-{n}.json" for n in range(1, 4)],
    "logs": [f"round-{n}.log" for n in range(1, 4)],
    "target_50ms_adjudicated": False,
    "competitor_comparison": "not_compared",
    "production_verified": False,
}
(out / "summary.json").write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")
PY
echo "summary: $output/summary.json"
