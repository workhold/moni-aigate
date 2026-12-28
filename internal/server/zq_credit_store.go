package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type zqTarget struct{ tenant, request, attempt string }
type zqRead struct {
	view                            zqCredit
	downstream, credential, version string
}

var errZQConflict = errors.New("ambiguous ZQ observation")

// Keep this query independent of later financial corrections. Only the
// original adapter event can establish the cancelled stream and final usage.
// The current settlement is read separately on every projection.
const zqCreditSQL = `SELECT
 COALESCE(f.transport_end_reason='client_cancelled',false),
 CASE WHEN st.status='released' THEN 'released'
      WHEN st.refunded_amount>0 AND st.refunded_amount=st.charged_amount THEN 'refunded'
      WHEN st.charged_amount>0 THEN 'charged' WHEN st.charged_amount=0 THEN 'uncharged'
      WHEN r.billing_status IN ('pending_reconciliation','reserved') THEN 'pending' ELSE 'unknown' END,
 f.supplier_usage_state='confirmed_final',
 (SELECT jsonb_object_agg(q->>'dimension',q->>'quantity')
   FROM jsonb_array_elements(convert_from(f.supplier_quantities_canonical,'UTF8')::jsonb->'quantities') q),
 (f.supplier_usage_state='conflicting' OR f.retail_usage_state='conflicting'
 OR EXISTS (SELECT 1 FROM execution_evidence x JOIN execution_evidence_conflicts y ON y.evidence_id=x.id
             WHERE x.outer_attempt_id=a.id)
 OR EXISTS (SELECT 1 FROM metering_events m JOIN metering_event_conflicts y ON m.id=y.event_id AND m.tenant_id=y.tenant_id
             WHERE m.attempt_id=a.id AND m.tenant_id=a.tenant_id AND m.request_id=a.request_id)
 OR EXISTS (SELECT 1 FROM execution_evidence x WHERE x.source='execution' AND x.source_event_id=x.outer_attempt_id||':execution'
            AND length(x.evidence->>'downstream_request_id') BETWEEN 1 AND 128
            AND x.evidence->>'downstream_request_id'=e.evidence->>'downstream_request_id' AND x.outer_attempt_id<>a.id)),
 (c.enabled AND NOT c.quarantined AND c.current_version=v.id AND k.revoked_at IS NULL
    AND a.delivery_state IN ('completed','failed','unknown') AND v.base_url ~ '/v1/?$'),
 a.credential_id,a.channel_version_id,COALESCE(e.evidence->>'downstream_request_id',''),
 b.statement,b.observed_at
 FROM upstream_attempts a
 JOIN request_records r ON (r.tenant_id,r.id)=(a.tenant_id,a.request_id)
 JOIN model_capability_versions mc ON mc.id=r.profile_version AND mc.model_id=r.model_id
 JOIN channels c ON c.id=a.channel_id
 JOIN channel_versions v ON v.id=a.channel_version_id AND v.channel_id=c.id
 JOIN channel_version_credentials vc ON vc.channel_version_id=v.id AND vc.channel_id=c.id AND vc.credential_id=a.credential_id
 JOIN channel_credentials k ON k.id=vc.credential_id AND k.channel_id=c.id
 JOIN finalization_records f ON (f.tenant_id,f.request_id,f.attempt_id)=(a.tenant_id,a.request_id,a.id)
    AND f.source='adapter' AND f.source_event_id=a.id||':final'
 LEFT JOIN settlements st ON st.tenant_id=a.tenant_id AND st.request_id=a.request_id
 LEFT JOIN execution_evidence e ON e.outer_attempt_id=a.id AND e.source='execution'
    AND e.source_event_id=a.id||':execution' AND jsonb_typeof(e.evidence->'downstream_request_id')='string'
 LEFT JOIN zq_credit_statements b ON (b.tenant_id,b.request_id,b.attempt_id)=(a.tenant_id,a.request_id,a.id)
 WHERE a.tenant_id=$1 AND a.request_id=$2 AND a.id=$3
 AND v.channel_kind='direct' AND a.upstream_model='deepseek-flash' AND r.protocol='openai_chat'
 AND mc.profile->>'chat_usage_contract'='zq_deepseek_flash_v1' AND mc.profile->>'chat_usage_channel_id'=a.channel_id
 AND NOT EXISTS (SELECT 1 FROM upstream_attempts x WHERE x.tenant_id=a.tenant_id AND x.request_id=a.request_id AND x.id<>a.id)`

func (t zqTarget) read(ctx context.Context, tx pgx.Tx, lock bool) (zqRead, error) {
	result := zqRead{view: zqCredit{AttemptID: t.attempt, Status: "blocked", UsageStatus: "unconfirmed", MinimumStatus: "unverified", RoundingStatus: "unverified"}}
	v := &result.view
	var confirmed, conflict, active bool
	var quantities map[string]string
	var debit *provider.ZQStatement
	var observed *time.Time
	sql := zqCreditSQL
	if lock {
		sql += " FOR SHARE OF c,k"
	}
	err := tx.QueryRow(ctx, sql, t.tenant, t.request, t.attempt).Scan(&v.Cancelled, &v.CustomerStatus, &confirmed, &quantities, &conflict, &active, &result.credential, &result.version, &result.downstream, &debit, &observed)
	if err != nil {
		return zqRead{}, err
	}
	if conflict {
		v.UsageStatus = "conflict"
	}
	if debit != nil && observed != nil {
		v.Status = "hold"
		v.Statement = zqStatementView(*debit, *observed)
		if !conflict && confirmed && quantities["text_input_token"] != "" && quantities["text_output_token"] != "" {
			v.UsageStatus = "mismatch"
			if quantities["text_input_token"] == v.Statement.Prompt && quantities["text_output_token"] == v.Statement.Completion {
				v.UsageStatus = "match"
			}
		}
	} else if active && !conflict && result.downstream != "" && result.downstream != "missing" && result.downstream != "unknown" {
		v.Status = "unread"
		v.CanFetch = true
	}
	return result, nil
}

// Decrypt only for an explicit, authorized read and only for the actual
// credential and immutable origin used by this execution.
func (s *Server) zqEndpoint(ctx context.Context, tx pgx.Tx, read zqRead) (provider.Endpoint, error) {
	var base, ciphertext string
	var cidrs []string
	err := tx.QueryRow(ctx, `SELECT v.base_url,v.allowed_cidrs,k.secret_ciphertext
 FROM channel_versions v JOIN channels c ON c.id=v.channel_id AND c.current_version=v.id
 JOIN channel_version_credentials p ON p.channel_id=c.id AND p.channel_version_id=v.id
 JOIN channel_credentials k ON k.channel_id=c.id AND k.id=p.credential_id
 WHERE c.enabled AND NOT c.quarantined AND k.revoked_at IS NULL AND v.id=$1 AND k.id=$2`, read.version, read.credential).Scan(&base, &cidrs, &ciphertext)
	if err != nil {
		return provider.Endpoint{}, err
	}
	key, err := s.Config.Secrets.OpenFor(ciphertext, "provider:platform", read.credential)
	if err != nil {
		return provider.Endpoint{}, err
	}
	return provider.Endpoint{URL: base, APIKey: key, Network: catalog.NetworkPolicy(base, cidrs), Model: "deepseek-flash", ChannelKind: "direct"}, nil
}

func (t zqTarget) checkOperation(ctx context.Context, tx pgx.Tx, operation string) error {
	var reused bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM zq_credit_statements WHERE operation_digest=$1 AND attempt_id<>$2)", operation, t.attempt).Scan(&reused)
	if reused {
		return errZQConflict
	}
	return err
}

func (s *Server) saveZQDebit(ctx context.Context, t zqTarget, before zqRead, actor, operation string, d provider.ZQStatement) (zqCredit, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return zqCredit{}, err
	}
	defer tx.Rollback(ctx)
	now, err := t.read(ctx, tx, true)
	if err != nil {
		return zqCredit{}, err
	}
	if now.credential != before.credential || now.version != before.version || now.downstream != before.downstream {
		return zqCredit{}, errZQConflict
	}
	if now.view.CanFetch {
		digest := sha256.Sum256([]byte(now.downstream))
		projection, err := json.Marshal(d)
		if err != nil {
			return zqCredit{}, err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO zq_credit_statements(tenant_id,request_id,attempt_id,actor,operation_digest,downstream_digest,statement)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, t.tenant, t.request, t.attempt, actor, operation, hex.EncodeToString(digest[:]), projection)
		if err != nil {
			return zqCredit{}, err
		}
		if tag.RowsAffected() == 1 {
			if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,tenant_scope,action,target) VALUES($1,$2,'zq.credit.observe',$3)`, actor, t.tenant, t.attempt); err != nil {
				return zqCredit{}, err
			}
		}
		now, err = t.read(ctx, tx, false)
		if err != nil {
			return zqCredit{}, err
		}
	}
	if now.view.Statement == nil || now.view.UsageStatus == "conflict" {
		return zqCredit{}, errZQConflict
	}
	if err = t.checkOperation(ctx, tx, operation); err != nil {
		return zqCredit{}, err
	}
	return now.view, tx.Commit(ctx)
}
