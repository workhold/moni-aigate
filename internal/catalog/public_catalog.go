package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

var (
	ErrPublicCatalogInvalid     = errors.New("invalid_public_catalog_configuration")
	ErrPublicCatalogUnavailable = errors.New("public_catalog_unavailable")
	ErrPublicCatalogConflict    = errors.New("public_catalog_revision_conflict")
	ErrPublicCatalogForbidden   = errors.New("public_catalog_forbidden")
)

type PublicCatalogFilter struct {
	Prefix, Protocol, AfterName, AfterID string
}

type PublicCatalogPage struct {
	Data    []PublicModel
	AsOf    time.Time
	HasMore bool
}

type PublicModel struct {
	ID           string              `json:"id"`
	PublicName   string              `json:"public_name"`
	Aliases      []string            `json:"aliases"`
	Protocol     string              `json:"protocol"`
	Capabilities PublicCapabilities  `json:"capabilities"`
	Limits       PublicLimits        `json:"limits"`
	Pricing      PublicPricing       `json:"pricing"`
	DynamicOffer *PublicDynamicOffer `json:"dynamic_offer,omitempty"`
}

// PublicDynamicOffer is the customer-facing projection of an active
// branded_dynamic offer. Only the immutable public disclosure leaves the
// platform: no procurement price, evidence internals, credential, or channel
// identity is included.
type PublicDynamicOffer struct {
	Product          string                   `json:"product"`
	Statement        string                   `json:"statement"`
	Scenario         string                   `json:"scenario"`
	Candidates       []PublicDynamicCandidate `json:"candidates"`
	Rules            []PublicDynamicRule      `json:"rules"`
	QualityFloor     k3DynamicQualityFloor    `json:"quality_floor"`
	Settlement       string                   `json:"settlement"`
	Cache            string                   `json:"cache"`
	MaxOuterAttempts int64                    `json:"max_outer_attempts"`
	Degradation      string                   `json:"degradation"`
	Reasoning        string                   `json:"reasoning"`
}

type PublicDynamicCandidate struct {
	UpstreamModel string `json:"upstream_model"`
	Label         string `json:"label"`
	Note          string `json:"note,omitempty"`
	Primary       bool   `json:"primary"`
}

type PublicDynamicRule struct {
	When   string `json:"when"`
	Target string `json:"target"`
}

type PublicCapabilities struct {
	Streaming bool `json:"streaming"`
	Tools     bool `json:"tools"`
	InputOnly bool `json:"input_only"`
	TextOnly  bool `json:"text_only"`
}

type PublicLimits struct {
	ContextTokens        int64 `json:"context_tokens"`
	InputTokenUpperBound int64 `json:"input_token_upper_bound"`
	MaxOutputTokens      int64 `json:"max_output_tokens"`
	DefaultOutputTokens  int64 `json:"default_output_tokens"`
}

type PublicPricing struct {
	Status         string          `json:"status"`
	PriceVersionID *string         `json:"price_version_id"`
	SchemaID       string          `json:"schema_id"`
	SchemaDigest   string          `json:"schema_digest"`
	VariantKey     string          `json:"variant_key"`
	Currency       string          `json:"currency"`
	Rates          json.RawMessage `json:"rates"`
	EffectiveAt    *time.Time      `json:"effective_at"`
}

type PublicationView struct {
	ID             string `json:"id"`
	PublicName     string `json:"public_name"`
	Enabled        bool   `json:"enabled"`
	PublicVisible  bool   `json:"public_visible"`
	PublicRevision string `json:"public_revision"`
}

func canonicalPublicUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func validPublicName(name string) bool {
	if len(name) < 1 || len(name) > 100 || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func publicProfile(name string, body []byte) (provider.Profile, error) {
	var p provider.Profile
	if !validPublicName(name) || len(body) == 0 || len(body) > 16384 || json.Unmarshal(body, &p) != nil || p.Validate() != nil {
		return p, ErrPublicCatalogInvalid
	}
	if p.Model != name || p.ContextLimit > 10_000_000 || p.InputTokenUpperBound > 10_000_000 || p.OutputLimit > 10_000_000 || p.DefaultOutputLimit > 10_000_000 {
		return p, ErrPublicCatalogInvalid
	}
	return p, nil
}

func publicProtocol(protocol string) bool {
	switch protocol {
	case provider.ProtocolChat, provider.ProtocolResponses, provider.ProtocolMessages, provider.ProtocolEmbeddings, provider.ProtocolRerank, provider.ProtocolGemini:
		return true
	}
	return false
}

func normalizePublicFilter(in PublicCatalogFilter) (PublicCatalogFilter, error) {
	in.Prefix = strings.TrimSpace(in.Prefix)
	if len(in.Prefix) > 100 || !utf8.ValidString(in.Prefix) || (in.Protocol != "" && !publicProtocol(in.Protocol)) {
		return in, ErrPublicCatalogInvalid
	}
	for _, r := range in.Prefix {
		if unicode.IsControl(r) {
			return in, ErrPublicCatalogInvalid
		}
	}
	if (in.AfterName == "") != (in.AfterID == "") || (in.AfterName != "" && (!validPublicName(in.AfterName) || !canonicalPublicUUID(in.AfterID))) {
		return in, ErrPublicCatalogInvalid
	}
	return in, nil
}

func literalPublicPrefix(prefix string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
}

// One materialized instant is returned even for an empty page. Profiles larger
// than the publication bound never leave PostgreSQL, including malformed rows
// created outside the management API.
const publicCatalogSQL = `WITH instant AS MATERIALIZED (SELECT clock_timestamp() AS at),
 selected AS MATERIALIZED (
  SELECT m.id AS lookup_id,true AS present,
   CASE WHEN octet_length(m.id)=36 THEN m.id END AS id,
   CASE WHEN octet_length(m.public_name) BETWEEN 1 AND 100 THEN m.public_name END AS public_name,
   CASE WHEN octet_length(meter_model_profile(m.id)::text)<=16384 THEN meter_model_profile(m.id) END AS profile,
   octet_length(meter_model_profile(m.id)::text)<=16384 AS profile_bounded
  FROM models m
  WHERE m.public_visible AND m.enabled
   AND m.public_name LIKE $1 ESCAPE '\'
   AND ($2='' OR COALESCE(NULLIF(meter_model_profile(m.id)->>'protocol',''),'openai_chat')=$2)
   AND ($3='' OR (m.public_name COLLATE "C",m.id COLLATE "C")>($3 COLLATE "C",$4 COLLATE "C"))
   AND ($5='' OR m.id=$5)
  ORDER BY m.public_name COLLATE "C",m.id COLLATE "C" LIMIT 51
 )
 SELECT instant.at,m.present,m.id,m.public_name,m.profile,m.profile_bounded,
  p.present,p.id,c.schema_id,encode(c.schema_digest,'hex'),p.variant_key,p.currency,
  CASE WHEN p.id IS NULL THEN NULL ELSE convert_from(p.rates_canonical,'UTF8')::jsonb END,p.effective_at
 FROM instant LEFT JOIN selected m ON true
 LEFT JOIN model_capability_versions c ON c.id=(SELECT profile_version FROM models WHERE id=m.lookup_id) AND c.model_id=m.lookup_id
 LEFT JOIN LATERAL (
  SELECT true AS present,CASE WHEN octet_length(id)=36 THEN id END AS id,
   CASE WHEN currency='COIN' THEN 'COIN' END AS currency,variant_key,rates_canonical,effective_at FROM price_versions
  WHERE model_id=m.lookup_id AND price_group_id IS NULL AND schema_id=c.schema_id AND schema_digest=c.schema_digest AND variant_key='default' AND effective_at<=instant.at
  ORDER BY effective_at DESC,created_at DESC,id DESC LIMIT 1
 ) p ON true
 ORDER BY m.public_name COLLATE "C",m.id COLLATE "C"`

const activePublicModelAliasesSQL = `SELECT model_id,alias
FROM model_aliases
WHERE state='active' AND model_id=ANY($1::text[])
ORDER BY model_id COLLATE "C",alias COLLATE "C"`

func (s *Store) publicModels(ctx context.Context, filter PublicCatalogFilter, id string) (PublicCatalogPage, error) {
	page := PublicCatalogPage{Data: []PublicModel{}}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := s.Pool.Query(ctx, publicCatalogSQL, literalPublicPrefix(filter.Prefix), filter.Protocol, filter.AfterName, filter.AfterID, id)
	if err != nil {
		return page, ErrPublicCatalogUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var present, pricePresent *bool
		var modelID, name *string
		var body []byte
		var bounded *bool
		var priceID, schemaID, schemaDigest, variantKey, currency *string
		var rates []byte
		var effective *time.Time
		if err = rows.Scan(&page.AsOf, &present, &modelID, &name, &body, &bounded, &pricePresent, &priceID, &schemaID, &schemaDigest, &variantKey, &currency, &rates, &effective); err != nil {
			return PublicCatalogPage{}, ErrPublicCatalogUnavailable
		}
		page.AsOf = page.AsOf.UTC()
		if present == nil {
			continue
		}
		if modelID == nil || name == nil || bounded == nil || !*bounded || !canonicalPublicUUID(*modelID) {
			return PublicCatalogPage{}, ErrPublicCatalogUnavailable
		}
		p, invalid := publicProfile(*name, body)
		if invalid != nil {
			return PublicCatalogPage{}, ErrPublicCatalogUnavailable
		}
		price := PublicPricing{Status: "unavailable", SchemaID: "", SchemaDigest: "", VariantKey: "default", Currency: "COIN", Rates: nil}
		if pricePresent != nil {
			if priceID == nil || !canonicalPublicUUID(*priceID) || schemaID == nil || !canonicalPublicUUID(*schemaID) || schemaDigest == nil || !pricingDigest(*schemaDigest) || variantKey == nil || *variantKey != "default" || currency == nil || *currency != "COIN" || len(rates) == 0 || effective == nil || effective.Year() < 0 || effective.Year() > 9999 {
				return PublicCatalogPage{}, ErrPublicCatalogUnavailable
			}
			at := effective.UTC()
			price.Status, price.PriceVersionID, price.SchemaID, price.SchemaDigest, price.VariantKey, price.Currency, price.Rates, price.EffectiveAt = "available", priceID, *schemaID, *schemaDigest, *variantKey, *currency, json.RawMessage(rates), &at
		} else {
			if schemaID == nil || !canonicalPublicUUID(*schemaID) || schemaDigest == nil || !pricingDigest(*schemaDigest) || variantKey != nil || currency != nil || len(rates) != 0 || effective != nil {
				return PublicCatalogPage{}, ErrPublicCatalogUnavailable
			}
			price.SchemaID, price.SchemaDigest = *schemaID, *schemaDigest
		}
		page.Data = append(page.Data, PublicModel{
			ID: *modelID, PublicName: *name, Protocol: p.ProtocolName(),
			Capabilities: PublicCapabilities{Streaming: !p.InputOnly(), Tools: p.SupportsTools, InputOnly: p.InputOnly(), TextOnly: true},
			Limits:       PublicLimits{ContextTokens: p.ContextLimit, InputTokenUpperBound: p.InputTokenUpperBound, MaxOutputTokens: p.OutputLimit, DefaultOutputTokens: p.DefaultOutputLimit},
			Pricing:      price,
		})
	}
	if rows.Err() != nil || page.AsOf.IsZero() {
		return PublicCatalogPage{}, ErrPublicCatalogUnavailable
	}
	ids := make([]string, 0, len(page.Data))
	for _, model := range page.Data {
		ids = append(ids, model.ID)
	}
	aliases, err := s.activePublicModelAliases(ctx, ids)
	if err != nil {
		return PublicCatalogPage{}, ErrPublicCatalogUnavailable
	}
	for i := range page.Data {
		page.Data[i].Aliases = aliases[page.Data[i].ID]
	}
	page.HasMore = len(page.Data) > 50
	if page.HasMore {
		page.Data = page.Data[:50]
	}
	if err := s.attachPublicDynamicOffers(ctx, page.Data); err != nil {
		return PublicCatalogPage{}, err
	}
	return page, nil
}

// attachPublicDynamicOffers re-verifies each active branded_dynamic disclosure
// against the live route and policies with the same validator used at publish
// time. A withdrawn offer loses the field; a mismatching disclosure fails the
// whole catalog read closed instead of shipping a partial statement.
func (s *Store) attachPublicDynamicOffers(ctx context.Context, models []PublicModel) error {
	if len(models) == 0 {
		return nil
	}
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	rows, err := s.Pool.Query(ctx, `SELECT o.logical_model_id,o.disclosure_version_id,o.task_policy_version_id,o.quality_policy_version_id,o.execution_policy_version_id,o.route_policy_version_id
FROM service_offer_versions o JOIN service_offer_states st ON st.offer_version_id=o.id AND st.state='test_active'
JOIN models m ON m.id=o.logical_model_id
JOIN route_policy_versions p ON p.id=o.route_policy_version_id AND p.model_id=m.id AND p.revision=m.active_revision
WHERE o.kind='branded_dynamic' AND o.logical_model_id=ANY($1)`, ids)
	if err != nil {
		return ErrPublicCatalogUnavailable
	}
	// Release the page cursor before the validator acquires a connection.
	type offerRef struct {
		ModelID, DisclosureID, TaskID, QualityID, ExecutionID, RouteID string
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[offerRef])
	if err != nil {
		return ErrPublicCatalogUnavailable
	}
	offers := map[string]PublicDynamicOffer{}
	for _, ref := range refs {
		d, err := validateK3DynamicDisclosure(ctx, s.Pool, ref.ModelID, ref.DisclosureID, ref.TaskID, ref.QualityID, ref.ExecutionID, ref.RouteID)
		if err != nil {
			return ErrPublicCatalogUnavailable
		}
		offers[ref.ModelID] = publicDynamicOffer(d)
	}
	if len(offers) == 0 {
		return nil
	}
	for i := range models {
		if offer, ok := offers[models[i].ID]; ok {
			models[i].DynamicOffer = &offer
		}
	}
	return nil
}

func publicDynamicOffer(d k3DynamicDisclosure) PublicDynamicOffer {
	offer := PublicDynamicOffer{Product: d.Product, Statement: d.Statement, Scenario: d.Scenario, Settlement: d.Settlement, Cache: d.Cache, MaxOuterAttempts: d.MaxOuterAttempts, Degradation: d.Degradation, Reasoning: d.Reasoning, QualityFloor: d.QualityFloor}
	offer.Candidates = make([]PublicDynamicCandidate, 0, len(d.Candidates))
	for _, candidate := range d.Candidates {
		offer.Candidates = append(offer.Candidates, PublicDynamicCandidate{UpstreamModel: candidate.UpstreamModel, Label: candidate.Label, Note: candidate.Note, Primary: candidate.Primary})
	}
	offer.Rules = make([]PublicDynamicRule, 0, len(d.Rules))
	for _, rule := range d.Rules {
		offer.Rules = append(offer.Rules, PublicDynamicRule{When: rule.When, Target: rule.Target})
	}
	return offer
}

func (s *Store) activePublicModelAliases(ctx context.Context, modelIDs []string) (map[string][]string, error) {
	aliases := make(map[string][]string, len(modelIDs))
	for _, modelID := range modelIDs {
		aliases[modelID] = []string{}
	}
	rows, err := s.Pool.Query(ctx, activePublicModelAliasesSQL, modelIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var modelID, alias string
		if err := rows.Scan(&modelID, &alias); err != nil {
			return nil, err
		}
		aliases[modelID] = append(aliases[modelID], alias)
	}
	return aliases, rows.Err()
}

func (s *Store) PublicModels(ctx context.Context, filter PublicCatalogFilter) (PublicCatalogPage, error) {
	filter, err := normalizePublicFilter(filter)
	if err != nil {
		return PublicCatalogPage{}, err
	}
	return s.publicModels(ctx, filter, "")
}

func (s *Store) PublicModel(ctx context.Context, id string) (PublicModel, time.Time, error) {
	if !canonicalPublicUUID(id) {
		return PublicModel{}, time.Time{}, ErrPublicCatalogInvalid
	}
	page, err := s.publicModels(ctx, PublicCatalogFilter{}, id)
	if err != nil {
		return PublicModel{}, time.Time{}, err
	}
	if len(page.Data) == 0 {
		return PublicModel{}, page.AsOf, pgx.ErrNoRows
	}
	return page.Data[0], page.AsOf, nil
}

func publicActor(ctx context.Context, tx pgx.Tx, actor string) error {
	return publicActorRole(ctx, tx, actor, false)
}

// publicWriterActor keeps publication changes admin-only even though the
// read-only platform_observer may inspect the current publication state.
func publicWriterActor(ctx context.Context, tx pgx.Tx, actor string) error {
	return publicActorRole(ctx, tx, actor, true)
}

func publicActorRole(ctx context.Context, tx pgx.Tx, actor string, write bool) error {
	var role, status string
	if !canonicalPublicUUID(actor) {
		return ErrPublicCatalogForbidden
	}
	err := tx.QueryRow(ctx, `SELECT platform_role,status FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&role, &status)
	allowed := role == "admin" || (!write && role == "platform_observer")
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!allowed || status != "active")) {
		return ErrPublicCatalogForbidden
	}
	return err
}

func publicationRow(ctx context.Context, tx pgx.Tx, id string) (PublicationView, error) {
	var v PublicationView
	err := tx.QueryRow(ctx, `SELECT id,public_name,enabled,public_visible,public_revision::text FROM models WHERE id=$1`, id).Scan(&v.ID, &v.PublicName, &v.Enabled, &v.PublicVisible, &v.PublicRevision)
	return v, err
}

func (s *Store) ModelPublication(ctx context.Context, actor, id string) (PublicationView, error) {
	if !canonicalPublicUUID(id) {
		return PublicationView{}, ErrPublicCatalogInvalid
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return PublicationView{}, err
	}
	defer tx.Rollback(ctx)
	if err = publicActor(ctx, tx, actor); err != nil {
		return PublicationView{}, err
	}
	v, err := publicationRow(ctx, tx, id)
	if err != nil {
		return PublicationView{}, err
	}
	return v, tx.Commit(ctx)
}

func (s *Store) SetModelPublication(ctx context.Context, actor, id string, expected int64, visible bool) (PublicationView, error) {
	if !canonicalPublicUUID(id) || expected <= 0 {
		return PublicationView{}, ErrPublicCatalogInvalid
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return PublicationView{}, err
	}
	defer tx.Rollback(ctx)
	if err = publicWriterActor(ctx, tx, actor); err != nil {
		return PublicationView{}, err
	}
	var revision int64
	var current bool
	if err = tx.QueryRow(ctx, `SELECT public_revision,public_visible FROM models WHERE id=$1 FOR UPDATE`, id).Scan(&revision, &current); err != nil {
		return PublicationView{}, err
	}
	if expected != revision {
		return PublicationView{}, ErrPublicCatalogConflict
	}
	if visible && visible != current {
		// This new statement observes any profile change committed while the
		// model lock was waiting. Oversized profiles stay in PostgreSQL.
		var name string
		var body []byte
		if err = tx.QueryRow(ctx, `SELECT public_name,CASE WHEN octet_length(meter_model_profile(id)::text)<=16384 THEN meter_model_profile(id) END FROM models WHERE id=$1`, id).Scan(&name, &body); err != nil {
			return PublicationView{}, err
		}
		if _, err = publicProfile(name, body); err != nil {
			return PublicationView{}, err
		}
	}
	if visible != current {
		if _, err = tx.Exec(ctx, `UPDATE models SET public_visible=$2 WHERE id=$1`, id, visible); err != nil {
			return PublicationView{}, err
		}
		if err = audit(ctx, tx, actor, "model.publication.update", id); err != nil {
			return PublicationView{}, err
		}
	}
	v, err := publicationRow(ctx, tx, id)
	if err != nil {
		return PublicationView{}, err
	}
	return v, tx.Commit(ctx)
}
