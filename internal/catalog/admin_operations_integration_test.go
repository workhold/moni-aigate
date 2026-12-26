package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moni-ai/moni-aigate/internal/security"
	"github.com/moni-ai/moni-aigate/migrations"
)

const adminOperationActorID = "10000000-0000-4000-8000-000000000003"

// openAdminOperationDB gives each test its own schema with the real
// migrations, so the single-writer index and immutability triggers are the
// ones production runs.
func openAdminOperationDB(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required for real admin operation transactions")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "admin_op_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	owner, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		owner.Close()
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(cleanup, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	if err = migrations.ApplyCurrent(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Exec(ctx, `INSERT INTO users(id,email,password_hash,platform_role) VALUES($1,$2,'fixture','admin')`,
		adminOperationActorID, adminOperationActorID+"@fixture.invalid"); err != nil {
		t.Fatal(err)
	}
	return New(owner, &security.Secrets{Keys: map[string][]byte{"admin": bytes.Repeat([]byte{0x31}, 32)}, Active: "admin"}), owner
}

func TestAdminOperationSingleWriterAndRecovery(t *testing.T) {
	store, pool := openAdminOperationDB(t)
	ctx := context.Background()
	actor := adminOperationActorID
	baseline := digestOf("baseline")
	input := PrepareAdminOperationInput{
		Kind: "litellm", ResourceType: "deployment", ResourceID: "dep-1",
		BaselineDigest: baseline, Desired: json.RawMessage(`{"blocked":true}`),
	}
	_, digest, err := CanonicalAdminOperation(input)
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.PrepareAdminOperation(ctx, actor, input, digest)
	if err != nil || first.State != AdminOperationPrepared {
		t.Fatalf("prepare failed: %+v %v", first, err)
	}
	// A second writer on the same resource is refused while the first is open.
	if _, err = store.PrepareAdminOperation(ctx, actor, input, digest); !errors.Is(err, ErrAdminOperationConflict) {
		t.Fatalf("second writer accepted: %v", err)
	}
	// A different resource is unaffected.
	other := input
	other.ResourceID = "dep-2"
	if _, err = store.PrepareAdminOperation(ctx, actor, other, digest); err != nil {
		t.Fatalf("unrelated resource blocked: %v", err)
	}
	// rejected requires a read-back digest; without it the transition refuses.
	if _, err = store.TransitionAdminOperation(ctx, actor, first.ID, AdminOperationPrepared, AdminOperationRejected, "not applied", ""); !errors.Is(err, ErrAdminOperationTransition) {
		t.Fatalf("rejected accepted without evidence: %v", err)
	}
	// Recovery locks every non-terminal operation, including local prepared.
	recovered, err := store.RecoverAdminOperations(ctx)
	if err != nil || recovered != 2 {
		t.Fatalf("unexpected recovery count %d: %v", recovered, err)
	}
	operation, events, err := store.AdminOperation(ctx, first.ID)
	if err != nil || operation.State != AdminOperationUnknown || operation.BaselineDigest != baseline {
		t.Fatalf("recovery did not lock as unknown: %+v %v", operation, err)
	}
	if len(events) != 1 || events[0].FromState != AdminOperationPrepared || events[0].ToState != AdminOperationUnknown || events[0].Reason != "startup_recovery" {
		t.Fatalf("recovery event missing or wrong: %+v", events)
	}
	// unknown still holds the single-writer slot.
	if _, err = store.PrepareAdminOperation(ctx, actor, input, digest); !errors.Is(err, ErrAdminOperationConflict) {
		t.Fatalf("unknown released the writer slot: %v", err)
	}
	// Neither a reason code alone nor another outcome's evidence may release the lock.
	for _, tc := range []struct {
		to             AdminOperationState
		reason, digest string
	}{
		{AdminOperationApplied, "applied_confirmed", ""},
		{AdminOperationPartialNeedsReview, "partial_needs_review", ""},
		{AdminOperationApplied, "not_applied_confirmed", digestOf("readback")},
		{AdminOperationRejected, "free text sentinel", digestOf("readback")},
	} {
		if _, err := store.TransitionAdminOperation(ctx, actor, first.ID, AdminOperationUnknown, tc.to, tc.reason, tc.digest); !errors.Is(err, ErrAdminOperationTransition) {
			t.Errorf("invalid reconcile to %s accepted: %v", tc.to, err)
		}
	}
	// Reconcile with evidence resolves it and frees the slot.
	readback := digestOf("readback")
	resolved, err := store.TransitionAdminOperation(ctx, actor, first.ID, AdminOperationUnknown, AdminOperationRejected, "confirmed not applied", readback)
	if err != nil || resolved.State != AdminOperationRejected {
		t.Fatalf("evidence-backed reconcile failed: %+v %v", resolved, err)
	}
	third, err := store.PrepareAdminOperation(ctx, actor, input, digest)
	if err != nil || third.ID == first.ID {
		t.Fatalf("terminal operation did not free the slot: %+v %v", third, err)
	}
	_, events, err = store.AdminOperation(ctx, first.ID)
	if err != nil || len(events) != 2 || events[1].ReadbackDigest != readback || events[1].Reason != "not_applied_confirmed" {
		t.Fatalf("reconcile event not appended: %+v %v", events, err)
	}
	// Original desired is immutable even across state changes.
	var stored string
	if err = pool.QueryRow(ctx, `SELECT desired::text FROM admin_operations WHERE id=$1`, first.ID).Scan(&stored); err != nil {
		t.Fatalf("desired mutated: %s %v", stored, err)
	}
	var desired map[string]any
	if err = json.Unmarshal([]byte(stored), &desired); err != nil || desired["blocked"] != true {
		t.Fatalf("desired mutated: %s %v", stored, err)
	}
}

func TestAdminOperationIntentIsImmutable(t *testing.T) {
	store, pool := openAdminOperationDB(t)
	ctx := context.Background()
	actor := adminOperationActorID
	input := PrepareAdminOperationInput{
		Kind: "new_api", ResourceType: "channel", ResourceID: "10",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`{"weight":4}`),
	}
	_, digest, err := CanonicalAdminOperation(input)
	if err != nil {
		t.Fatal(err)
	}
	operation, err := store.PrepareAdminOperation(ctx, actor, input, digest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE admin_operations SET desired='{"weight":9}'::jsonb WHERE id=$1`, operation.ID); err == nil {
		t.Fatal("desired was rewritten")
	}
	if _, err = store.TransitionAdminOperation(ctx, actor, operation.ID, AdminOperationPrepared, AdminOperationDispatching, "dispatch started", ""); err != nil {
		t.Fatal(err)
	}
	// The transition event is append-only.
	if _, err = pool.Exec(ctx, `DELETE FROM admin_operation_events WHERE operation_id=$1`, operation.ID); err == nil {
		t.Fatal("operation events were deleted")
	}
	var state string
	if err = pool.QueryRow(ctx, `SELECT state::text FROM admin_operations WHERE id=$1`, operation.ID).Scan(&state); err != nil || state != "dispatching" {
		t.Fatalf("state did not advance: %s %v", state, err)
	}
	// An out-of-band state edit is refused by the transition contract.
	if _, err = pool.Exec(ctx, `UPDATE admin_operations SET state='applied' WHERE id=$1`, operation.ID); err == nil {
		t.Fatal("state was edited without a transition event")
	}
}

func TestAdminOperationConcurrentWriters(t *testing.T) {
	store, _ := openAdminOperationDB(t)
	ctx := context.Background()
	actor := adminOperationActorID
	input := PrepareAdminOperationInput{
		Kind: "litellm", ResourceType: "deployment", ResourceID: "shared",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`{"blocked":true}`),
	}
	_, digest, err := CanonicalAdminOperation(input)
	if err != nil {
		t.Fatal(err)
	}
	const writers = 8
	var success, conflict int
	var group sync.WaitGroup
	var mutex sync.Mutex
	for range writers {
		group.Add(1)
		go func() {
			defer group.Done()
			_, prepareErr := store.PrepareAdminOperation(ctx, actor, input, digest)
			mutex.Lock()
			defer mutex.Unlock()
			switch {
			case prepareErr == nil:
				success++
			case errors.Is(prepareErr, ErrAdminOperationConflict):
				conflict++
			default:
				t.Errorf("unexpected error: %v", prepareErr)
			}
		}()
	}
	group.Wait()
	if success != 1 || conflict != writers-1 {
		t.Fatalf("single-writer violated: success=%d conflict=%d", success, conflict)
	}
}
