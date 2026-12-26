package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/moni-ai/moni-aigate/internal/strictjson"
)

// AdminOperationState is the downstream-write lifecycle. Non-terminal states
// all block a second writer on the same resource, including unknown: an
// unresolved operation may already have applied downstream.
type AdminOperationState string

const (
	AdminOperationPrepared           AdminOperationState = "prepared"
	AdminOperationDispatching        AdminOperationState = "dispatching"
	AdminOperationSubmitted          AdminOperationState = "submitted"
	AdminOperationApplied            AdminOperationState = "applied"
	AdminOperationRejected           AdminOperationState = "rejected"
	AdminOperationPartialNeedsReview AdminOperationState = "partial_needs_review"
	AdminOperationUnknown            AdminOperationState = "unknown"
)

var (
	ErrAdminOperationNotFound   = errors.New("admin operation not found")
	ErrAdminOperationConflict   = errors.New("admin operation conflict")
	ErrAdminOperationTransition = errors.New("admin operation transition rejected")
)

var (
	adminDeploymentID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,255}$`)
	adminCredentialMarker    = regexp.MustCompile(`(?i)(^|[-_])(sk-|nap_|mg_|bearer[-_]|api[-_]?key[-_]|token[-_]|secret[-_]|gh[pousr]_|github_pat_|xox[baprs]-)`)
	adminOperationDigestText = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// adminOperationTransitions is the complete legal graph. Anything absent is
// rejected, so a crash-recovery path cannot invent a shortcut.
var adminOperationTransitions = map[AdminOperationState][]AdminOperationState{
	AdminOperationPrepared:    {AdminOperationDispatching, AdminOperationUnknown, AdminOperationRejected},
	AdminOperationDispatching: {AdminOperationSubmitted, AdminOperationUnknown},
	AdminOperationSubmitted:   {AdminOperationApplied, AdminOperationRejected, AdminOperationPartialNeedsReview, AdminOperationUnknown},
	// unknown resolves only through an evidence-backed reconcile.
	AdminOperationUnknown: {AdminOperationApplied, AdminOperationRejected, AdminOperationPartialNeedsReview},
}

func AdminOperationTransitionAllowed(from, to AdminOperationState) bool {
	for _, candidate := range adminOperationTransitions[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

type AdminOperation struct {
	ID             string              `json:"id"`
	Kind           string              `json:"kind"`
	ResourceType   string              `json:"resource_type"`
	ResourceID     string              `json:"resource_id"`
	BaselineDigest string              `json:"baseline_digest"`
	Desired        json.RawMessage     `json:"desired"`
	Actor          string              `json:"actor"`
	State          AdminOperationState `json:"state"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
}

type AdminOperationEvent struct {
	ID             string              `json:"id"`
	OperationID    string              `json:"operation_id"`
	Actor          string              `json:"actor"`
	FromState      AdminOperationState `json:"from_state"`
	ToState        AdminOperationState `json:"to_state"`
	Reason         string              `json:"reason"`
	ReadbackDigest string              `json:"readback_digest"`
	CreatedAt      time.Time           `json:"created_at"`
}

// PrepareAdminOperationInput is the operator's frozen intent. Desired is kept
// as raw JSON so the digest covers exactly what the caller will review.
type PrepareAdminOperationInput struct {
	Kind           string
	ResourceType   string
	ResourceID     string
	BaselineDigest string
	Desired        json.RawMessage
}

func validAdminOperationResource(kind, resourceType, id string) bool {
	switch kind {
	case "new_api":
		channel, err := strconv.ParseInt(id, 10, 64)
		return resourceType == "channel" && err == nil && channel > 0 && strconv.FormatInt(channel, 10) == id
	case "litellm":
		return resourceType == "deployment" && adminDeploymentID.MatchString(id) && !adminCredentialMarker.MatchString(id)
	default:
		return false
	}
}

// Only typed management controls may enter the journal. Never retain arbitrary
// configuration objects or downstream strings, including on a partial match.
func canonicalAdminDesired(kind string, raw json.RawMessage) (json.RawMessage, error) {
	value, err := strictjson.Parse(raw, 64<<10)
	object, ok := value.(map[string]any)
	if err != nil || !ok || len(object) == 0 {
		return nil, ErrInvalid
	}
	switch kind {
	case "new_api":
		for key, value := range object {
			number, ok := value.(json.Number)
			if !ok || (key != "priority" && key != "weight") {
				return nil, ErrInvalid
			}
			integer, err := number.Int64()
			if err != nil || key == "weight" && integer < 0 {
				return nil, ErrInvalid
			}
			object[key] = integer
		}
	case "litellm":
		if _, ok := object["blocked"].(bool); !ok || len(object) != 1 {
			return nil, ErrInvalid
		}
	default:
		return nil, ErrInvalid
	}
	return json.Marshal(object)
}

// CanonicalAdminOperation normalizes intent and returns its digest. A digest
// mismatch means the caller reviewed a different payload than the one stored.
func CanonicalAdminOperation(in PrepareAdminOperationInput) (PrepareAdminOperationInput, string, error) {
	if !validAdminOperationResource(in.Kind, in.ResourceType, in.ResourceID) || !adminOperationDigestText.MatchString(in.BaselineDigest) {
		return PrepareAdminOperationInput{}, "", ErrInvalid
	}
	canonical, err := canonicalAdminDesired(in.Kind, in.Desired)
	if err != nil {
		return PrepareAdminOperationInput{}, "", ErrInvalid
	}
	in.Desired = canonical
	digest := sha256.Sum256(canonical)
	return in, hex.EncodeToString(digest[:]), nil
}

// These fixed phrases were accepted by existing clients. Only the canonical
// code is persisted on new transitions or exposed when reading old events.
func adminOperationReason(to AdminOperationState, reason string) string {
	switch to {
	case AdminOperationDispatching:
		if reason == "dispatch started" || reason == "dispatch_started" {
			return "dispatch_started"
		}
	case AdminOperationSubmitted:
		if reason == "submitted" {
			return reason
		}
	case AdminOperationUnknown:
		if reason == "startup_recovery" || reason == "probe" || reason == "dispatch_unknown" {
			return reason
		}
	case AdminOperationApplied:
		if reason == "applied_confirmed" {
			return reason
		}
	case AdminOperationRejected:
		if reason == "not applied" || reason == "confirmed not applied" || reason == "not_applied_confirmed" {
			return "not_applied_confirmed"
		}
	case AdminOperationPartialNeedsReview:
		if reason == "partial_needs_review" {
			return reason
		}
	}
	return ""
}

// MarshalJSON applies the same output boundary to list, detail, create and
// reconcile. Project a copy so an unsafe legacy record remains immutable and
// can still be reconciled under its original operation ID.
func (op AdminOperation) MarshalJSON() ([]byte, error) {
	type view AdminOperation
	if !validAdminOperationResource(op.Kind, op.ResourceType, op.ResourceID) {
		op.Kind, op.ResourceType, op.ResourceID, op.Desired = "redacted", "redacted", "redacted", nil
	} else {
		op.Desired, _ = canonicalAdminDesired(op.Kind, op.Desired)
	}
	return json.Marshal(view(op))
}

func (event AdminOperationEvent) MarshalJSON() ([]byte, error) {
	type view AdminOperationEvent
	event.Reason = adminOperationReason(event.ToState, event.Reason)
	if event.Reason == "" {
		event.Reason = "redacted"
	}
	return json.Marshal(view(event))
}

// PrepareAdminOperation durably records intent before any downstream I/O.
// The single-writer index turns a concurrent second writer into ErrConflict.
func (store *Store) PrepareAdminOperation(ctx context.Context, actor string, in PrepareAdminOperationInput, digest string) (AdminOperation, error) {
	canonical, computed, err := CanonicalAdminOperation(in)
	if err != nil || computed != digest {
		return AdminOperation{}, ErrInvalid
	}
	operation := AdminOperation{
		ID: uuid.NewString(), Kind: canonical.Kind, ResourceType: canonical.ResourceType, ResourceID: canonical.ResourceID,
		BaselineDigest: canonical.BaselineDigest, Desired: json.RawMessage(canonical.Desired), Actor: actor,
		State: AdminOperationPrepared, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	err = pgx.BeginFunc(ctx, store.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO admin_operations(id,kind,resource_type,resource_id,baseline_digest,desired,actor,state)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING state::text`, operation.ID, operation.Kind, operation.ResourceType,
			operation.ResourceID, operation.BaselineDigest, operation.Desired, operation.Actor, operation.State).Scan(new(string)); err != nil {
			return err
		}
		return audit(ctx, tx, actor, "admin_operation.prepared", operation.ID)
	})
	if err != nil {
		if isUniqueViolation(err) {
			return AdminOperation{}, ErrAdminOperationConflict
		}
		return AdminOperation{}, err
	}
	return operation, nil
}

// TransitionAdminOperation applies one legal transition and appends the
// matching event. rejected is only reachable with explicit confirmation.
func (store *Store) TransitionAdminOperation(ctx context.Context, actor, operationID string, from, to AdminOperationState, reason, readbackDigest string) (AdminOperation, error) {
	reason = adminOperationReason(to, reason)
	if !canonicalOperationUUID(operationID) || !AdminOperationTransitionAllowed(from, to) ||
		reason == "" || readbackDigest != "" && !adminOperationDigestText.MatchString(readbackDigest) {
		return AdminOperation{}, ErrAdminOperationTransition
	}
	// Every resolution of unknown, and every rejection even before recovery,
	// needs a recorded read-back digest before the single-writer lock is freed.
	if (from == AdminOperationUnknown || to == AdminOperationRejected) && readbackDigest == "" {
		return AdminOperation{}, ErrAdminOperationTransition
	}
	var operation AdminOperation
	err := pgx.BeginFunc(ctx, store.Pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id,kind,resource_type,resource_id,baseline_digest,desired,actor,state,created_at
            FROM admin_operations WHERE id=$1 FOR UPDATE`, operationID).Scan(&operation.ID, &operation.Kind, &operation.ResourceType,
			&operation.ResourceID, &operation.BaselineDigest, &operation.Desired, &operation.Actor, &operation.State, &operation.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAdminOperationNotFound
		}
		if err != nil {
			return err
		}
		if operation.State != from {
			return ErrAdminOperationTransition
		}
		eventID := uuid.NewString()
		if _, err = tx.Exec(ctx, `INSERT INTO admin_operation_events(id,operation_id,actor,from_state,to_state,reason,readback_digest)
            VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''))`, eventID, operationID, actor, from, to, reason, readbackDigest); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE admin_operations SET state=$2,updated_at=clock_timestamp() WHERE id=$1`, operationID, to); err != nil {
			return err
		}
		return audit(ctx, tx, actor, "admin_operation."+string(to), operationID)
	})
	if err != nil {
		return AdminOperation{}, err
	}
	operation.State = to
	operation.UpdatedAt = time.Now().UTC()
	return operation, nil
}

// RecoverAdminOperations locks every non-terminal operation as unknown on
// startup. A local prepared row is not proof that nothing was sent.
func (store *Store) RecoverAdminOperations(ctx context.Context) (int, error) {
	ids := []string{}
	err := pgx.BeginFunc(ctx, store.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,actor,state FROM admin_operations
            WHERE state IN ('prepared','dispatching','submitted') ORDER BY id FOR UPDATE`)
		if err != nil {
			return err
		}
		type pending struct {
			ID    string
			Actor string
			State AdminOperationState
		}
		pendingRows, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pending])
		if err != nil {
			return err
		}
		for _, row := range pendingRows {
			eventID := uuid.NewString()
			if _, err = tx.Exec(ctx, `INSERT INTO admin_operation_events(id,operation_id,actor,from_state,to_state,reason)
                VALUES($1,$2,$3,$4,'unknown','startup_recovery')`, eventID, row.ID, row.Actor, row.State); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE admin_operations SET state='unknown',updated_at=clock_timestamp() WHERE id=$1`, row.ID); err != nil {
				return err
			}
			ids = append(ids, row.ID)
		}
		return nil
	})
	return len(ids), err
}

func (store *Store) AdminOperation(ctx context.Context, operationID string) (AdminOperation, []AdminOperationEvent, error) {
	var operation AdminOperation
	var events []AdminOperationEvent
	err := pgx.BeginTxFunc(ctx, store.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id,kind,resource_type,resource_id,baseline_digest,desired,actor,state,created_at,updated_at
            FROM admin_operations WHERE id=$1`, operationID).Scan(&operation.ID, &operation.Kind, &operation.ResourceType,
			&operation.ResourceID, &operation.BaselineDigest, &operation.Desired, &operation.Actor, &operation.State,
			&operation.CreatedAt, &operation.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAdminOperationNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id,operation_id,actor,from_state,to_state,reason,coalesce(readback_digest,''),created_at
            FROM admin_operation_events WHERE operation_id=$1 ORDER BY created_at,id`, operationID)
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, pgx.RowToStructByPos[AdminOperationEvent])
		return err
	})
	return operation, events, err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
