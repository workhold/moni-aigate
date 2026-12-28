package server

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/reporting"
)

type requestProfit struct {
	requestLookup `json:"lookup"`
	ZQCredit      *zqCredit              `json:"zq_credit,omitempty"`
	AsOf          time.Time              `json:"as_of"`
	Report        *reporting.RequestRow  `json:"report"`
	Observations  []executionObservation `json:"observations"`
}

type executionObservation struct {
	AttemptID            string    `json:"attempt_id"`
	Phase                string    `json:"phase"`
	ObservedAt           time.Time `json:"observed_at"`
	Conflict             bool      `json:"conflict"`
	DownstreamIDRecorded *bool     `json:"downstream_id_recorded"`
}

// Adapter IDs can originate in upstream headers. Return only their presence.
// Ignore other event kinds and keep conflicts distinct from authoritative
// delivery, billing and procurement facts in the same read-only snapshot.
const requestExecutionObservationsSQL = `SELECT a.id,
 CASE WHEN e.source_event_id=a.id||':execution' THEN 'execution' ELSE 'finalization' END AS phase,
 e.observed_at, EXISTS(SELECT 1 FROM execution_evidence_conflicts c WHERE c.evidence_id=e.id),
 CASE WHEN e.source_event_id=a.id||':execution' THEN
  COALESCE(jsonb_typeof(e.evidence->'downstream_request_id')='string'
   AND e.evidence->>'downstream_request_id' NOT IN ('','missing','unknown'),false) END
 FROM upstream_attempts a JOIN execution_evidence e ON e.outer_attempt_id=a.id AND e.source='execution'
 WHERE a.request_id=$1 AND a.tenant_id=$2
 AND e.source_event_id IN (a.id||':execution',a.id||':finalization')
 ORDER BY a.sequence,e.source_event_id COLLATE "C"`

func (p *requestProfit) readProfit(ctx context.Context, tx pgx.Tx) error {
	p.Observations = []executionObservation{}
	// A single media settlement can only prove one attempt's supplier cost.
	// Without per-attempt costs, preserve the lookup and withhold the row.
	if p.Source == "media" && len(p.Attempts) > 1 {
		return nil
	}
	row, err := reporting.ReadRequest(ctx, tx, p.TenantID, p.RequestID, p.Source)
	if err != nil {
		return err
	}
	p.Report = &row
	if p.Source != "text" || len(p.Attempts) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, requestExecutionObservationsSQL, p.RequestID, p.TenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var observation executionObservation
		if err := rows.Scan(&observation.AttemptID, &observation.Phase, &observation.ObservedAt, &observation.Conflict, &observation.DownstreamIDRecorded); err != nil {
			return err
		}
		observation.ObservedAt = observation.ObservedAt.UTC()
		p.Observations = append(p.Observations, observation)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(p.Attempts) == 1 {
		a := p.Attempts[0]
		if a.ChannelKind != nil && *a.ChannelKind == "direct" && a.UpstreamModel != nil && *a.UpstreamModel == "deepseek-flash" {
			v, err := (zqTarget{p.TenantID, p.RequestID, a.ID}).read(ctx, tx, false)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				p.ZQCredit = &v.view
			}
		}
	}
	return nil
}
