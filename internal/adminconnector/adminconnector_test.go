package adminconnector

import (
	"context"
	"reflect"
	"testing"
)

func snapshot(resources ...Resource) Snapshot {
	return Snapshot{Kind: "new_api", Resources: resources}
}

func resource(id, name string, models []string, fields ...Field) Resource {
	return Resource{ID: id, Name: name, Models: models, Fields: fields}
}

func TestBuildChangePlanClassifiesEveryDifference(t *testing.T) {
	desired := snapshot(
		resource("1", "kept", []string{"a", "b"}, Field{"status", "enabled"}, Field{"weight", "10"}),
		resource("2", "removed", []string{"a"}, Field{"status", "enabled"}),
		resource("3", "retuned", []string{"a"}, Field{"status", "enabled"}, Field{"weight", "5"}),
	)
	observed := snapshot(
		resource("1", "kept", []string{"a", "b"}, Field{"status", "enabled"}, Field{"weight", "10"}),
		resource("3", "retuned", []string{"a"}, Field{"status", "disabled"}, Field{"weight", "7"}),
		resource("4", "added", []string{"c"}, Field{"status", "enabled"}),
	)
	plan, err := BuildChangePlan(desired, observed)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != "new_api" || plan.Summary.Add != 1 || plan.Summary.Remove != 1 || plan.Summary.Change != 1 {
		t.Fatalf("unexpected summary: %+v", plan.Summary)
	}
	kinds := map[string]ChangeKind{}
	for _, change := range plan.Changes {
		kinds[change.ID] = change.Kind
	}
	if !reflect.DeepEqual(kinds, map[string]ChangeKind{"2": ChangeRemove, "3": ChangeModify, "4": ChangeAdd}) {
		t.Fatalf("unexpected change kinds: %+v", kinds)
	}
	if plan.Changes[0].ID != "2" || plan.Changes[1].ID != "3" || plan.Changes[2].ID != "4" {
		t.Fatalf("changes are not in stable ID order: %+v", plan.Changes)
	}
}

func TestBuildChangePlanReportsModelOnlyDifference(t *testing.T) {
	desired := snapshot(resource("1", "same", []string{"a"}, Field{"status", "enabled"}))
	observed := snapshot(resource("1", "same", []string{"a", "b"}, Field{"status", "enabled"}))
	plan, err := BuildChangePlan(desired, observed)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.Change != 1 || len(plan.Changes) != 1 || plan.Changes[0].Kind != ChangeModify {
		t.Fatalf("model-only difference was not reported: %+v", plan)
	}
}

func TestBuildChangePlanNoDifferenceIsEmpty(t *testing.T) {
	state := snapshot(resource("1", "same", []string{"a"}, Field{"status", "enabled"}))
	plan, err := BuildChangePlan(state, state)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 0 || plan.Summary.Add != 0 || plan.Summary.Remove != 0 || plan.Summary.Change != 0 {
		t.Fatalf("identical snapshots produced changes: %+v", plan)
	}
}

func TestBuildChangePlanRejectsKindMismatch(t *testing.T) {
	_, err := BuildChangePlan(snapshot(), Snapshot{Kind: "other"})
	if err == nil {
		t.Fatal("expected kind mismatch")
	}
}

type stubConnector struct {
	kind string
}

func (stub stubConnector) Kind() string { return stub.kind }
func (stub stubConnector) Capabilities(_ context.Context, _ Target) (Capabilities, error) {
	return Capabilities{Kind: stub.kind, ReadSnapshot: true, BuildChangePlan: true}, nil
}
func (stub stubConnector) ReadSnapshot(_ context.Context, _ Target, _ Connection) (Snapshot, error) {
	return Snapshot{Kind: stub.kind}, nil
}

func TestLookupRejectsUnregisteredKind(t *testing.T) {
	registry := NewRegistry()
	if _, err := registry.Lookup("not-a-gateway"); err != ErrUnsupportedKind {
		t.Fatalf("expected unsupported kind, got %v", err)
	}
}

func TestRegistryRejectsDuplicateKind(t *testing.T) {
	registry := NewRegistry()
	registry.Register(stubConnector{kind: "stub"})
	defer func() {
		if recover() == nil {
			t.Fatal("expected duplicate kind panic")
		}
	}()
	registry.Register(stubConnector{kind: "stub"})
}

func TestRegistryListsKindsInStableOrder(t *testing.T) {
	registry := NewRegistry()
	registry.Register(stubConnector{kind: "zeta"})
	registry.Register(stubConnector{kind: "alpha"})
	if kinds := registry.Kinds(); !reflect.DeepEqual(kinds, []string{"alpha", "zeta"}) {
		t.Fatalf("unexpected kinds: %+v", kinds)
	}
}
