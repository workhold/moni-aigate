package catalog

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

// OfferRouting is a platform projection. Never expose a raw profile, disclosure,
// evidence document, route snapshot or provider connection on this surface.
type OfferRouting struct {
	ID         string         `json:"id"`
	Name       string         `json:"public_name"`
	Enabled    bool           `json:"enabled"`
	Visible    bool           `json:"public_visible"`
	Managed    bool           `json:"managed"`
	Protocol   string         `json:"protocol"`
	Profile    string         `json:"profile_version"`
	AsOf       time.Time      `json:"as_of"`
	Price      *offerPrice    `json:"price"`
	Policy     *offerPolicy   `json:"policy"`
	Offer      *offerVersion  `json:"offer"`
	Candidates []offerBinding `json:"candidates"`
	Samples    []offerSample  `json:"samples"`
}

type offerPrice struct {
	ID       string          `json:"id"`
	SchemaID string          `json:"schema_id"`
	Rates    json.RawMessage `json:"rates"`
}

type offerPolicy struct {
	ID               string                    `json:"id"`
	Revision         int64                     `json:"revision"`
	CreatedAt        time.Time                 `json:"created_at"`
	ReleaseIntent    string                    `json:"release_intent"`
	CurrentProfile   bool                      `json:"current_profile"`
	CostMode         string                    `json:"cost_mode"`
	UnknownCost      string                    `json:"unknown_cost"`
	QualityFloor     string                    `json:"quality_floor"`
	Margin           *int                      `json:"margin_bps"`
	Scoring          routing.ScoringPolicy     `json:"scoring"`
	Stickiness       *routing.StickinessPolicy `json:"stickiness"`
	FailureThreshold int                       `json:"failure_threshold"`
	OpenMS           int                       `json:"open_ms"`
	HalfOpenTokens   int                       `json:"half_open_tokens"`
	CacheTTL         int                       `json:"cache_ttl_seconds"`
}

type offerVersion struct {
	ID            string              `json:"id"`
	State         string              `json:"state"`
	Kind          string              `json:"kind"`
	Task          string              `json:"task"`
	PriceID       string              `json:"price_version_id"`
	PriceSource   string              `json:"price_source"`
	PriceCurrent  bool                `json:"price_current"`
	Suite         string              `json:"suite"`
	Metric        string              `json:"metric"`
	Direction     string              `json:"direction"`
	Threshold     int                 `json:"threshold_micro"`
	MinSamples    int                 `json:"minimum_samples"`
	MinLower      int                 `json:"minimum_lower_micro"`
	MaxAge        int64               `json:"max_age_seconds"`
	Settlement    string              `json:"settlement"`
	MaxAttempts   int                 `json:"max_attempts"`
	MaxRelayDepth int                 `json:"max_relay_depth"`
	MarginBPS     int                 `json:"margin_bps"`
	Disclosure    *PublicDynamicOffer `json:"disclosure"`
}

type offerBinding struct {
	ID          string     `json:"id"`
	Channel     string     `json:"channel"`
	ChannelID   string     `json:"channel_id"`
	Kind        string     `json:"kind"`
	Version     string     `json:"version_id"`
	Current     bool       `json:"current"`
	Upstream    string     `json:"upstream_model"`
	Tier        string     `json:"tier"`
	Enabled     bool       `json:"enabled"`
	Isolated    bool       `json:"isolated"`
	Priority    int        `json:"priority"`
	Weight      int        `json:"weight"`
	MaxInflight int        `json:"max_inflight"`
	Release     string     `json:"release"`
	Quality     string     `json:"quality"`
	Score       *int       `json:"score"`
	Bound       *int       `json:"bound"`
	Samples     *int       `json:"samples"`
	ValidUntil  *time.Time `json:"valid_until"`
}

type offerSample struct {
	ID            string    `json:"id"`
	Tenant        string    `json:"tenant_id"`
	CreatedAt     time.Time `json:"created_at"`
	Status        string    `json:"status"`
	BillingStatus string    `json:"billing_status"`
	Attempts      []string  `json:"attempts"`
	Sticky        bool      `json:"sticky"`
	Degraded      bool      `json:"degraded"`
}

// The active pointer can move backwards. Never pick the newest revision, offer
// or price in place of the precise contract to which the request is bound.
const offerRoutingSQL = `SELECT m.id,m.public_name,m.enabled,m.public_visible,` + OfferManagedSQL + `,
 mc.protocol,m.profile_version,transaction_timestamp(),
 CASE WHEN price.id IS NOT NULL THEN jsonb_build_object('id',price.id,'schema_id',mc.schema_id,
   'rates',convert_from(price.rates_canonical,'UTF8')::jsonb) END,
 CASE WHEN p.id IS NOT NULL THEN jsonb_build_object(
   'id',p.id,'revision',p.revision,'created_at',p.created_at,'release_intent',p.release_intent,
   'current_profile',p.profile_version=m.profile_version,'cost_mode',p.cost_mode,'unknown_cost',p.unknown_cost_policy,
   'quality_floor',coalesce(p.quality_floor,''),'margin_bps',p.min_margin_rate,'scoring',p.scoring,'stickiness',p.stickiness,
   'failure_threshold',p.failure_threshold,'open_ms',p.open_ms,'half_open_tokens',p.half_open_tokens,
   'cache_ttl_seconds',p.cache_ttl_seconds) END,
 CASE WHEN o.id IS NOT NULL THEN jsonb_build_object(
   'id',o.id,'state',st.state,'kind',o.kind,'task',t.default_task_class,'price_version_id',o.price_version_id,
   'price_source',CASE WHEN pinned.price_group_id IS NULL THEN 'default' ELSE 'group' END,
   'price_current',coalesce(o.price_version_id=(
     SELECT pv.id FROM price_versions pv WHERE pv.model_id=m.id
       AND pv.price_group_id IS NOT DISTINCT FROM pinned.price_group_id
       AND pv.schema_id=mc.schema_id AND pv.schema_digest=mc.schema_digest AND pv.variant_key='default'
       AND pv.effective_at<=transaction_timestamp()
     ORDER BY pv.effective_at DESC,pv.created_at DESC,pv.id DESC LIMIT 1),false),
   'suite',q.suite_version,'metric',q.metric,'direction',q.direction,'threshold_micro',q.threshold_micro,
   'minimum_samples',q.min_sample_count,'minimum_lower_micro',q.min_confidence_lower_bound_micro,
   'max_age_seconds',q.max_age_seconds,'settlement',x.settlement_mode,'max_attempts',x.max_outer_attempts,
   'max_relay_depth',x.max_relay_depth,'margin_bps',e.min_margin_rate) END,
 o.disclosure_version_id,o.task_policy_version_id,o.quality_policy_version_id,o.execution_policy_version_id
 FROM models m JOIN model_capability_versions mc ON mc.id=m.profile_version AND mc.model_id=m.id
 LEFT JOIN LATERAL (SELECT id,rates_canonical FROM price_versions
   WHERE model_id=m.id AND price_group_id IS NULL AND schema_id=mc.schema_id AND schema_digest=mc.schema_digest
   AND variant_key='default' AND effective_at<=transaction_timestamp()
   ORDER BY effective_at DESC,created_at DESC,id DESC LIMIT 1) price ON true
 LEFT JOIN route_policy_versions p ON p.model_id=m.id AND p.revision=m.active_revision
 LEFT JOIN service_offer_versions o ON o.logical_model_id=m.id AND o.route_policy_version_id=p.id
   AND o.profile_version_id=mc.id AND p.profile_version=mc.id AND o.execution_policy_version_id=p.execution_policy_version_id
 LEFT JOIN price_versions pinned ON pinned.id=o.price_version_id
 LEFT JOIN service_offer_states st ON st.offer_version_id=o.id
 LEFT JOIN task_policy_versions t ON t.id=o.task_policy_version_id
 LEFT JOIN quality_policy_versions q ON q.id=o.quality_policy_version_id
 LEFT JOIN execution_policy_versions x ON x.id=o.execution_policy_version_id
 LEFT JOIN economics_policy_versions e ON e.id=o.economics_version_id
 WHERE m.id=$1`

func (s *Store) OfferRouting(ctx context.Context, model string) (OfferRouting, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return OfferRouting{}, err
	}
	defer tx.Rollback(ctx)
	view := OfferRouting{Candidates: []offerBinding{}, Samples: []offerSample{}}
	var disclosure, task, quality, execution *string
	if err = tx.QueryRow(ctx, offerRoutingSQL, model).Scan(&view.ID, &view.Name, &view.Enabled, &view.Visible, &view.Managed, &view.Protocol, &view.Profile, &view.AsOf, &view.Price, &view.Policy, &view.Offer, &disclosure, &task, &quality, &execution); err != nil {
		return OfferRouting{}, err
	}
	if view.Policy != nil {
		if o := view.Offer; o != nil && o.State == "test_active" && o.Kind == "branded_dynamic" {
			d, err := validateK3DynamicDisclosure(ctx, tx, model, *disclosure, *task, *quality, *execution, view.Policy.ID)
			if err != nil {
				return OfferRouting{}, ErrPublicCatalogUnavailable
			}
			safe := publicDynamicOffer(d)
			o.Disclosure = &safe
		}
		if err = view.readBindings(ctx, tx); err != nil {
			return OfferRouting{}, err
		}
		rows, err := tx.Query(ctx, offerSamplesSQL, model, view.Policy.Revision, view.AsOf)
		if err != nil {
			return OfferRouting{}, err
		}
		view.Samples, err = pgx.CollectRows(rows, pgx.RowToStructByPos[offerSample])
		if err != nil {
			return OfferRouting{}, err
		}
	}
	return view, tx.Commit(ctx)
}

const offerSamplesSQL = `WITH samples AS MATERIALIZED (
 SELECT id,tenant_id,created_at,status,billing_status FROM request_records
 WHERE model_id=$1 AND route_revision=$2 AND created_at >= $3::timestamptz - interval '24 hours' AND created_at < $3
 ORDER BY created_at DESC,id COLLATE "C",tenant_id COLLATE "C" LIMIT 50)
 SELECT r.id,r.tenant_id,r.created_at,r.status,r.billing_status,
 ARRAY(SELECT a.upstream_model FROM upstream_attempts a WHERE a.tenant_id=r.tenant_id AND a.request_id=r.id ORDER BY a.sequence),
 coalesce(d.sticky,false),coalesce(d.degraded,false) FROM samples r
 LEFT JOIN LATERAL (SELECT bool_or(sticky='inherit') sticky,bool_or(degradation='tier_changed') degraded
 FROM route_decisions WHERE tenant_id=r.tenant_id AND request_id=r.id) d ON true
 ORDER BY r.created_at DESC,r.id COLLATE "C",r.tenant_id COLLATE "C"`

// Release evidence is reported as attached or withdrawn, not a new commercial
// authorization. Publication still has to pass validateCommercialBinding.
const offerBindingsSQL = `SELECT b.id,c.name,c.id,v.channel_kind,v.id,v.id=c.current_version,
 b.upstream_model,pm.capability->>'quality_tier',
 c.enabled AND pm.state='active' AND EXISTS(
  SELECT 1 FROM channel_version_credentials cp JOIN channel_credentials k ON k.id=cp.credential_id
  WHERE cp.channel_version_id=v.id AND k.revoked_at IS NULL),
 c.quarantined OR EXISTS(SELECT 1 FROM route_binding_isolations i WHERE i.channel_version_id=v.id AND i.upstream_model=b.upstream_model),
 b.priority,b.weight,b.max_inflight,
 CASE WHEN v.channel_kind<>'direct' THEN 'external_blocked'
  WHEN b.release_evidence_id IS NULL THEN 'not_attached'
  WHEN EXISTS (SELECT 1 FROM channel_profile_release_withdrawals w WHERE w.evidence_id=b.release_evidence_id) THEN 'withdrawn'
  WHEN EXISTS (SELECT 1 FROM channel_version_credentials cp
   JOIN channel_credentials k ON k.id=cp.credential_id AND k.revoked_at IS NULL
   WHERE cp.channel_version_id=v.id AND NOT EXISTS (SELECT 1 FROM channel_profile_release_evidence_credentials rel
    WHERE rel.evidence_id=b.release_evidence_id AND rel.channel_version_id=v.id AND rel.credential_id=cp.credential_id))
   THEN 'coverage_changed' ELSE 'attached' END,
 b.physical_model_id,coalesce(e.id,''),coalesce(e.physical_model_id,''),coalesce(e.channel_id,''),
 coalesce(e.channel_version_id,''),coalesce(e.execution_profile_version,''),coalesce(e.protocol,''),
 e.score_micro,e.uncertainty_micro,e.confidence_lower_bound_micro,e.sample_count,e.observed_at,e.valid_until,
 EXISTS (SELECT 1 FROM quality_evidence_withdrawals w WHERE w.evidence_id=e.id)
 FROM model_bindings b JOIN channels c ON c.id=b.channel_id
 JOIN channel_versions v ON v.id=b.channel_version_id AND v.channel_id=c.id
 JOIN physical_models pm ON pm.id=b.physical_model_id
 LEFT JOIN quality_evidence e ON e.id=b.quality_evidence_id
 WHERE b.route_policy_version_id=$1
 ORDER BY b.priority,b.upstream_model COLLATE "C",c.id COLLATE "C",b.id COLLATE "C"`

func (v *OfferRouting) readBindings(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, offerBindingsSQL, v.Policy.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b offerBinding
		var physical string
		var ev offerCandidateEvidence
		var uncertainty, lower *int
		var observed *time.Time
		if err = rows.Scan(&b.ID, &b.Channel, &b.ChannelID, &b.Kind, &b.Version, &b.Current, &b.Upstream, &b.Tier, &b.Enabled, &b.Isolated,
			&b.Priority, &b.Weight, &b.MaxInflight, &b.Release, &physical, &ev.quality.EvidenceID, &ev.physical, &ev.channel, &ev.version, &ev.profile,
			&ev.quality.Protocol, &b.Score, &uncertainty, &lower, &b.Samples, &observed, &b.ValidUntil, &ev.withdrawn); err != nil {
			return err
		}
		b.Quality = "not_required"
		if o := v.Offer; o != nil {
			if b.Score != nil {
				ev.score, ev.uncertainty, ev.lower, ev.samples = *b.Score, *uncertainty, *lower, *b.Samples
				ev.observed, ev.validUntil = *observed, *b.ValidUntil
				bound := ev.comparisonBound(o.Direction)
				b.Bound = &bound
			}
			c := Candidate{PhysicalModelID: physical, ChannelID: b.ChannelID, VersionID: b.Version, ChannelKind: b.Kind}
			b.Quality = qualityCandidateExclusion(c, ev, o.State, o.Suite, o.Metric, o.Direction, o.Threshold, o.MinSamples, o.MinLower, o.MaxAge, v.Profile, v.Protocol, v.AsOf)
			if b.Quality == "" {
				b.Quality = "meets_policy"
			}
		} else if v.Managed {
			b.Quality = "offer_inactive"
		}
		v.Candidates = append(v.Candidates, b)
	}
	return rows.Err()
}
