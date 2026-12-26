package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

var ErrRouteEditManaged = errors.New("route_edit_managed")
var ErrRouteEditUnsupported = errors.New("route_edit_unsupported")
var ErrRouteEditRevisionChanged = errors.New("route_edit_revision_changed")
var ErrRouteEditChannelChanged = errors.New("route_edit_channel_changed")
var ErrRouteEditQualification = errors.New("route_edit_qualification_required")

// OfferManagedSQL checks ownership on the logical model (alias m), including withdrawn offers and
// historical routes whose active pointer was moved to an ordinary revision.
const OfferManagedSQL = `(EXISTS (SELECT 1 FROM service_offer_versions WHERE logical_model_id=m.id)
	OR EXISTS (SELECT 1 FROM route_policy_versions WHERE model_id=m.id AND execution_policy_version_id IS NOT NULL))`

// The caller holds the model lock and has checked the expected active revision.
// Read ownership after taking that lock so a concurrent publication is visible.
func requireOrdinaryRoute(ctx context.Context, tx pgx.Tx, model string) error {
	var managed bool
	if err := tx.QueryRow(ctx, "SELECT "+OfferManagedSQL+" FROM models m WHERE m.id=$1", model).Scan(&managed); err != nil {
		return err
	}
	if managed {
		return ErrRouteEditManaged
	}
	return nil
}

type routeBindingIdentity struct{ channel, upstream string }

type routeEditBinding struct {
	channelVersionID, physicalID, releaseEvidenceID string
}

type routeEditSnapshot struct {
	policy                      routing.DynamicPolicy
	breaker                     routing.BreakerConfig
	releaseIntent               string
	cacheTTL                    int
	scoringJSON, stickinessJSON []byte
	bindings                    map[routeBindingIdentity]routeEditBinding
}

func (s *Store) EditRouteBindings(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy) (int64, error) {
	if expected <= 0 {
		return 0, ErrInvalid
	}
	return s.publishDynamicOffer(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseTestOnly, routing.DefaultBreakerConfig(), 0, nil, true)
}

// The model row is locked and the active revision has passed CAS. The policy
// and its bindings are immutable, so these reads need no additional locks.
func routeEditBase(ctx context.Context, tx pgx.Tx, model string, revision int64, profileVersion string, costPolicy routing.CostPolicy) (routeEditSnapshot, error) {
	var snapshot routeEditSnapshot
	var policyID, routeProfile string
	var qualityFloor *string
	var openMS int
	err := tx.QueryRow(ctx, `SELECT p.id,p.profile_version,p.release_intent,p.scoring,p.quality_floor,p.min_margin_rate,p.stickiness,
		p.failure_threshold,p.open_ms,p.half_open_tokens,p.cache_ttl_seconds
		FROM route_policy_versions p WHERE p.model_id=$1 AND p.revision=$2`, model, revision).Scan(
		&policyID, &routeProfile, &snapshot.releaseIntent, &snapshot.scoringJSON, &qualityFloor, &snapshot.policy.MinMarginRate,
		&snapshot.stickinessJSON, &snapshot.breaker.FailureThreshold, &openMS, &snapshot.breaker.HalfOpenTokens, &snapshot.cacheTTL)
	if errors.Is(err, pgx.ErrNoRows) {
		return snapshot, ErrRouteEditUnsupported
	}
	if err != nil {
		return snapshot, err
	}
	if routeProfile != profileVersion || (snapshot.releaseIntent != ReleaseTestOnly && snapshot.releaseIntent != ReleaseCommercial) {
		return snapshot, ErrRouteEditUnsupported
	}
	snapshot.policy.CostPolicy = costPolicy
	if qualityFloor != nil {
		snapshot.policy.QualityFloor = *qualityFloor
	}
	snapshot.breaker.OpenDuration = time.Duration(openMS) * time.Millisecond
	if !decodeRouteEditPolicy(snapshot.scoringJSON, &snapshot.policy.Scoring) || !decodeRouteEditPolicy(snapshot.stickinessJSON, &snapshot.policy.Stickiness) ||
		snapshot.policy.Validate() != nil || routing.ValidateBreakerConfig(snapshot.breaker) != nil || snapshot.cacheTTL != 0 && (snapshot.cacheTTL < 60 || snapshot.cacheTTL > 86400) {
		return snapshot, ErrRouteEditUnsupported
	}
	rows, err := tx.Query(ctx, `SELECT b.channel_id,b.upstream_model,b.channel_version_id,b.physical_model_id,b.variant_key,b.release_evidence_id,
		b.quality_evidence_id IS NOT NULL OR EXISTS(
			SELECT 1 FROM binding_cost_rate_limits l WHERE l.binding_id=b.id AND (
			l.dimension NOT IN ('text_input_token','text_output_token') OR l.unit<>'token'
			OR mod(l.numerator::numeric*1000000,l.denominator)<>0
			OR div(l.numerator::numeric*1000000,l.denominator)>9223372036854775807))
		FROM model_bindings b WHERE b.route_policy_version_id=$1`, policyID)
	if err != nil {
		return snapshot, err
	}
	defer rows.Close()
	snapshot.bindings = map[routeBindingIdentity]routeEditBinding{}
	for rows.Next() {
		var identity routeBindingIdentity
		var binding routeEditBinding
		var variant string
		var releaseEvidence *string
		var unsupported bool
		if err = rows.Scan(&identity.channel, &identity.upstream, &binding.channelVersionID, &binding.physicalID, &variant, &releaseEvidence, &unsupported); err != nil {
			return snapshot, err
		}
		if _, duplicate := snapshot.bindings[identity]; duplicate || variant != "default" || unsupported || (snapshot.releaseIntent == ReleaseCommercial) != (releaseEvidence != nil) {
			return snapshot, ErrRouteEditUnsupported
		}
		if releaseEvidence != nil {
			binding.releaseEvidenceID = *releaseEvidence
		}
		snapshot.bindings[identity] = binding
	}
	return snapshot, rows.Err()
}

func decodeRouteEditPolicy(raw []byte, value any) bool {
	if raw == nil {
		return true
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value) == nil
}
