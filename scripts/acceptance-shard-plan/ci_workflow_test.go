package main

import (
	"os"
	"strings"
	"testing"
)

func TestWorkflowRestoresExactPackageAndRunFilterExecution(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	source := string(raw)
	const matrix = "billing-0, billing-1, billing-2, billing-3, server-0, server-1, server-2, server-3, identity, other"
	if strings.Join(shardNames, ", ") != matrix || !strings.Contains(source, "shard: ["+matrix+"]") {
		t.Fatal("workflow and planner must cover exactly the ten active shards")
	}
	for _, required := range []string{
		`PROCUREMENT_ATTEMPT_RULES_DATABASE_URL=$TEST_DATABASE_URL`,
		`mapfile -t packages < "$RUNNER_TEMP/ci-packages-$package_class.txt"`,
		`go run ./scripts/acceptance-shard-plan --emit-legacy "$RUNNER_TEMP"`,
		// Identity executes its planner-emitted partitions directly.
		`expression="^($(paste -sd '|' "$RUNNER_TEMP/ci-tests-$package_class-$part.txt"))$"`,
		// billing/server shards derive their run filters exclusively
		// from the planner-emitted top-level test list: split that exact file
		// mechanically, then rebuild one anchored alternation per part file.
		// No hand-maintained test list may enter the workflow.
		`split -n l/4 -d -a 1 "$RUNNER_TEMP/ci-tests-$GO_TEST_SHARD.txt" "$RUNNER_TEMP/ci-tests-$GO_TEST_SHARD-part-"`,
		`expression="^($(paste -sd '|' "$part"))$"`,
		// Every process keeps the frozen execution contract.
		`go test -json -race -p 1 -count=1 -timeout=10m`,
		`-run "$expression"`,
	} {
		if !strings.Contains(source, required) {
			t.Errorf("workflow is missing exact execution contract %q", required)
		}
	}
}
