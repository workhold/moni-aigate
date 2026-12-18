package execution

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrEvidenceConflict is returned when the same key arrives with a different
// digest. The incoming observation is retained in the conflict table and the
// earlier evidence is left untouched.
var ErrEvidenceConflict = errors.New("execution evidence digest conflict")

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Record appends one evidence row. Same key and digest is idempotent; same key
// with a different digest is recorded as a conflict. It never updates or
// deletes an existing row.
func (store *Store) Record(ctx context.Context, evidence Evidence, sourceEventID string, observedAt time.Time) error {
	raw, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	conflict := false
	err = pgx.BeginFunc(ctx, store.pool, func(tx pgx.Tx) error {
		var existing string
		err := tx.QueryRow(ctx, `SELECT evidence_digest FROM execution_evidence
            WHERE outer_attempt_id=$1 AND source=$2 AND source_event_id=$3`,
			evidence.OuterAttemptID, Source, sourceEventID).Scan(&existing)
		if err == nil {
			if existing == evidence.EvidenceDigest {
				return nil
			}
			var evidenceID string
			if err = tx.QueryRow(ctx, `SELECT id FROM execution_evidence
                WHERE outer_attempt_id=$1 AND source=$2 AND source_event_id=$3`,
				evidence.OuterAttemptID, Source, sourceEventID).Scan(&evidenceID); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO execution_evidence_conflicts(id,evidence_id,incoming_digest,incoming_evidence)
                VALUES($1,$2,$3,$4) ON CONFLICT (id) DO NOTHING`,
				uuid.NewString(), evidenceID, evidence.EvidenceDigest, raw)
			if err != nil {
				return err
			}
			// Commit the retained conflict, then report it to the caller.
			// Returning the error inside this callback would roll it back.
			conflict = true
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO execution_evidence(id,outer_attempt_id,source,source_event_id,evidence,evidence_digest,observed_at)
            VALUES($1,$2,$3,$4,$5,$6,$7)`,
			uuid.NewString(), evidence.OuterAttemptID, Source, sourceEventID, raw, evidence.EvidenceDigest, observedAt)
		return err
	})
	if err != nil {
		return err
	}
	if conflict {
		return ErrEvidenceConflict
	}
	return nil
}
