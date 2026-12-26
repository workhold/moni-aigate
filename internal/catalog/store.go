package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/routecost"
	"github.com/moni-ai/moni-aigate/internal/routing"
	"github.com/moni-ai/moni-aigate/internal/security"
)

var ErrConflict = errors.New("revision_conflict")
var ErrInvalid = errors.New("invalid_configuration")

type Store struct {
	Pool    *pgxpool.Pool
	Secrets *security.Secrets
}

func New(p *pgxpool.Pool, s *security.Secrets) *Store { return &Store{p, s} }
func audit(ctx context.Context, tx pgx.Tx, actor, action, target string) error {
	_, e := tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target) VALUES($1,$2,$3)`, actor, action, target)
	return e
}

type ModelInput struct {
	PublicName         string            `json:"public_name"`
	Protocol           string            `json:"protocol"`
	ContextLimit       int64             `json:"context_limit"`
	OutputLimit        int64             `json:"output_limit"`
	DefaultOutputLimit int64             `json:"default_output_limit"`
	InputUpperBound    int64             `json:"input_token_upper_bound"`
	SupportsTools      bool              `json:"supports_tools"`
	Profile            *provider.Profile `json:"profile"`
}

const modelNameLockSQL = `SELECT pg_advisory_xact_lock(hashtextextended('model-name:'||$1,0))`

func (s *Store) CreateModel(ctx context.Context, actor string, in ModelInput) (string, error) {
	if len(in.PublicName) < 1 || len(in.PublicName) > 100 || strings.ContainsAny(in.PublicName, " \r\n\t") {
		return "", ErrInvalid
	}
	p := provider.Profile{Version: uuid.NewString(), Model: in.PublicName, Protocol: in.Protocol, ContextLimit: in.ContextLimit, InputTokenUpperBound: in.InputUpperBound, OutputLimit: in.OutputLimit, DefaultOutputLimit: in.DefaultOutputLimit, SupportsTools: in.SupportsTools}
	if in.Profile != nil {
		p = *in.Profile
		p.Version = uuid.NewString()
		p.Model = in.PublicName
		if in.Protocol != "" && p.ProtocolName() != in.Protocol {
			return "", ErrInvalid
		}
	}
	if p.InputTokenUpperBound == 0 {
		p.InputTokenUpperBound = p.ContextLimit
	}
	if p.DefaultOutputLimit == 0 {
		p.DefaultOutputLimit = p.OutputLimit
	}
	if p.OutputLimitField == "" && !p.InputOnly() {
		p.OutputLimitField = "max_tokens"
		if p.ProtocolName() == provider.ProtocolResponses {
			p.OutputLimitField = "max_output_tokens"
		}
		if p.ProtocolName() == provider.ProtocolGemini {
			p.OutputLimitField = "maxOutputTokens"
		}
	}
	if p.ProtocolName() == provider.ProtocolGemini && p.UsageSemantics == "" {
		p.UsageSemantics = "cumulative"
	}
	// The current capability contract stores the effective protocol in the
	// immutable profile itself. This makes the default explicit instead of
	// leaving the JSON and the capability column with different values.
	p.Protocol = p.ProtocolName()
	if p.ContextLimit <= 0 || p.ContextLimit > 10_000_000 {
		return "", ErrInvalid
	}
	if e := p.Validate(); e != nil {
		return "", ErrInvalid
	}
	body, e := json.Marshal(p)
	if e != nil {
		return "", e
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return "", e
	}
	defer tx.Rollback(ctx)
	id := uuid.NewString()
	if p.ChatUsageChannelID != "" {
		var direct bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM channels c JOIN channel_versions v
   ON v.channel_id=c.id AND v.id=c.current_version WHERE c.id=$1 AND v.channel_kind='direct')`, p.ChatUsageChannelID).Scan(&direct); err != nil {
			return "", err
		}
		if !direct {
			return "", ErrInvalid
		}
	}
	// Model names and aliases share a namespace. current_002 owns the
	// trigger-backed database contract; keep application-side lock identity
	// byte-for-byte identical to phase1_model_name_lock(text).
	if _, e = tx.Exec(ctx, modelNameLockSQL, in.PublicName); e != nil {
		return "", e
	}
	var conflict bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM model_aliases WHERE alias=$1)`, in.PublicName).Scan(&conflict); e != nil {
		return "", e
	}
	if conflict {
		return "", ErrModelAliasConflict
	}
	if _, e = tx.Exec(ctx, "SELECT meter_insert_text_model($1,$2,$3,$4)", id, in.PublicName, body, p.Version); e != nil {
		return "", e
	}
	if e = audit(ctx, tx, actor, "model.create", id); e != nil {
		return "", e
	}
	return id, tx.Commit(ctx)
}
func (s *Store) SetModelEnabled(ctx context.Context, actor, id string, enabled bool) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, "UPDATE models SET enabled=$2 WHERE id=$1", id, enabled)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if e = audit(ctx, tx, actor, "model.status", id); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

type ChannelInput struct {
	Name         string   `json:"name"`
	BaseURL      string   `json:"base_url"`
	Secret       string   `json:"secret"`
	Region       string   `json:"data_region"`
	RegionAlias  string   `json:"region"`
	Provider     string   `json:"provider"`
	ChannelKind  string   `json:"channel_kind"`
	AllowedCIDRs []string `json:"allowed_cidrs"`
	Status       string   `json:"status"`
	Enabled      *bool    `json:"enabled"`
}

func validChannelKind(kind string) bool {
	return kind == "" || kind == "direct" || isExternalGatewayKind(kind)
}

func isExternalGatewayKind(kind string) bool {
	return kind == "new_api" || kind == "sub2api" || kind == "openai_compatible_gateway" || kind == "litellm"
}

// integrationModeForKind derives the initial integration mode. Downstream
// gateway channels start as external relays; the later embedded-adapter
// migration is a separate audited route-revision switch, never a silent
// reinterpretation of an existing version.
func integrationModeForKind(kind string) string {
	if isExternalGatewayKind(kind) {
		return "external_relay"
	}
	return "embedded_adapter"
}

func validURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http") && !strings.ContainsAny(raw, "\r\n")
}
func (s *Store) SaveChannel(ctx context.Context, actor, id string, in ChannelInput) (string, error) {
	return s.saveChannel(ctx, actor, id, in, nil)
}

func (s *Store) SaveChannelWithVersion(ctx context.Context, actor, id string, in ChannelInput) (string, string, error) {
	var version string
	savedID, err := s.saveChannel(ctx, actor, id, in, &version)
	return savedID, version, err
}

func (s *Store) saveChannel(ctx context.Context, actor, id string, in ChannelInput, savedVersion *string) (string, error) {
	if in.Provider != "" && in.Provider != "openai" {
		return "", ErrInvalid
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return "", e
	}
	defer tx.Rollback(ctx)
	oldURL, oldRegion, oldProvider, oldKind := "", "global", "openai", ""
	oldVersion, oldName := "", ""
	oldCIDRs := []string{}
	enabled := true
	quarantine := false
	if id != "" {
		if e = tx.QueryRow(ctx, `SELECT c.name,c.enabled,c.quarantined,v.base_url,v.region,v.provider,v.allowed_cidrs,v.id,v.channel_kind FROM channels c JOIN channel_versions v ON v.id=c.current_version WHERE c.id=$1 FOR UPDATE OF c`, id).Scan(&oldName, &enabled, &quarantine, &oldURL, &oldRegion, &oldProvider, &oldCIDRs, &oldVersion, &oldKind); e != nil {
			return "", e
		}
	}
	if in.Name == "" && id != "" {
		in.Name = oldName
	}
	if in.BaseURL == "" {
		in.BaseURL = oldURL
	}
	if in.Region == "" {
		in.Region = in.RegionAlias
	}
	if in.Region == "" {
		in.Region = oldRegion
	}
	if in.AllowedCIDRs == nil {
		in.AllowedCIDRs = oldCIDRs
	}
	if in.Provider == "" {
		in.Provider = oldProvider
	}
	if in.ChannelKind == "" {
		in.ChannelKind = oldKind
	}
	if in.ChannelKind == "" {
		in.ChannelKind = "direct"
	}
	if !validChannelKind(in.ChannelKind) {
		return "", ErrInvalid
	}
	// A channel's topology is fixed for its lifetime. Moving a capability
	// between topologies is a route-revision switch to a different channel,
	// never a silent reinterpretation of an existing relay identity.
	if id != "" && in.ChannelKind != oldKind {
		return "", ErrInvalid
	}
	if len(in.Name) < 1 || len(in.Name) > 200 || len(in.Region) > 80 || !validURL(in.BaseURL) {
		return "", ErrInvalid
	}
	if in.Status != "" {
		if in.Status != "active" && in.Status != "disabled" && in.Status != "quarantined" {
			return "", ErrInvalid
		}
		enabled = in.Status == "active"
		quarantine = in.Status == "quarantined"
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if err := provider.ValidateEndpointConfig(provider.Endpoint{URL: strings.TrimRight(in.BaseURL, "/") + "/chat/completions", Network: NetworkPolicy(in.BaseURL, in.AllowedCIDRs)}); err != nil {
		return "", ErrInvalid
	}
	if in.Secret == "" && id == "" || in.Secret != "" && !validCredentialSecret(in.Secret) {
		return "", ErrInvalid
	}
	version := uuid.NewString()
	members := []CredentialPoolMember{{Position: 1, Label: "primary", Weight: 1, MaxInflight: 1000, Primary: true}}
	if id != "" {
		pool, err := credentialPoolView(ctx, tx, id, oldVersion)
		if err != nil {
			return "", err
		}
		members = pool.Members
	}
	if in.Secret != "" {
		if len(members) != 1 {
			return "", ErrInvalid
		}
		if id != "" {
			credentials, err := channelCredentialsForShare(ctx, tx, id)
			if err != nil {
				return "", err
			}
			historical, err := s.historicalSecrets(credentials)
			if err != nil {
				return "", err
			}
			for _, old := range historical {
				if in.Secret == old {
					return "", ErrInvalid
				}
			}
		}
		members[0].CredentialID = uuid.NewString()
	}
	var ciphertext string
	if in.Secret != "" {
		ciphertext, e = s.Secrets.SealFor(in.Secret, "provider:platform", members[0].CredentialID)
		if e != nil {
			return "", e
		}
	}

	if id == "" {
		id = uuid.NewString()
		_, e = tx.Exec(ctx, "INSERT INTO channels(id,name,current_version,enabled,quarantined) VALUES($1,$2,$3,$4,$5)", id, in.Name, version, enabled, quarantine)
	} else {
		_, e = tx.Exec(ctx, "UPDATE channels SET name=$2,current_version=$3,enabled=$4,quarantined=$5 WHERE id=$1", id, in.Name, version, enabled, quarantine)
	}
	if e != nil {
		return "", e
	}
	if in.Secret != "" {
		if _, e = tx.Exec(ctx, "INSERT INTO channel_credentials(id,channel_id,secret_ciphertext) VALUES($1,$2,$3)", members[0].CredentialID, id, ciphertext); e != nil {
			return "", e
		}
	}
	if _, e = tx.Exec(ctx, "INSERT INTO channel_versions(id,channel_id,base_url,provider,region,allowed_cidrs,credential_id,channel_kind,integration_mode) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", version, id, strings.TrimRight(in.BaseURL, "/"), in.Provider, in.Region, in.AllowedCIDRs, members[0].CredentialID, in.ChannelKind, integrationModeForKind(in.ChannelKind)); e != nil {
		return "", e
	}
	for _, member := range members {
		if e = insertPoolMember(ctx, tx, id, version, member); e != nil {
			return "", e
		}
	}
	if e = audit(ctx, tx, actor, "channel.version", id); e != nil {
		return "", e
	}
	if e = tx.Commit(ctx); e != nil {
		return "", e
	}
	if savedVersion != nil {
		*savedVersion = version
	}
	return id, nil
}

type BindingInput struct {
	ChannelID                string                      `json:"channel_id"`
	ExpectedChannelVersionID string                      `json:"expected_channel_version_id,omitempty"`
	PhysicalModelID          string                      `json:"physical_model_id,omitempty"`
	Capability               *routing.PhysicalCapability `json:"capability,omitempty"`
	ExposeToCustomer         *bool                       `json:"expose_to_customer,omitempty"`
	UpstreamModel            string                      `json:"upstream_model"`
	Priority                 int                         `json:"priority"`
	Weight                   int                         `json:"weight"`
	MaxInflight              int                         `json:"max_inflight"`
	MaxInputCostRate         *string                     `json:"max_input_cost_rate"`
	MaxOutputCostRate        *string                     `json:"max_output_cost_rate"`
	ReleaseEvidenceID        string                      `json:"release_evidence_id,omitempty"`
	QualityEvidenceID        string                      `json:"quality_evidence_id,omitempty"`
}

func (s *Store) Publish(ctx context.Context, actor, model string, expected int64, bindings []BindingInput) (int64, error) {
	return s.PublishWithCostPolicy(ctx, actor, model, expected, bindings, routing.DefaultCostPolicy())
}

func (s *Store) PublishWithCostPolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseTestOnly, routing.DefaultBreakerConfig(), 0)
}

func (s *Store) PublishWithRoutePolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy, breaker routing.BreakerConfig) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseTestOnly, breaker, 0)
}

func (s *Store) PublishWithDataPlanePolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy, breaker routing.BreakerConfig, cacheTTL int) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseTestOnly, breaker, cacheTTL)
}

func (s *Store) PublishCommercialWithCostPolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseCommercial, routing.DefaultBreakerConfig(), 0)
}

func (s *Store) PublishCommercialWithRoutePolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy, breaker routing.BreakerConfig) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseCommercial, breaker, 0)
}

func (s *Store) PublishCommercialWithDataPlanePolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, costPolicy routing.CostPolicy, breaker routing.BreakerConfig, cacheTTL int) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, routing.DynamicPolicy{CostPolicy: costPolicy}, ReleaseCommercial, breaker, cacheTTL)
}

func (s *Store) PublishDynamic(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, policy routing.DynamicPolicy, releaseIntent string) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, policy, releaseIntent, routing.DefaultBreakerConfig(), 0)
}

func (s *Store) PublishDynamicWithDataPlanePolicy(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, policy routing.DynamicPolicy, releaseIntent string, breaker routing.BreakerConfig, cacheTTL int) (int64, error) {
	return s.publishDynamic(ctx, actor, model, expected, bindings, policy, releaseIntent, breaker, cacheTTL)
}

func (s *Store) publishDynamic(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, policy routing.DynamicPolicy, releaseIntent string, breaker routing.BreakerConfig, cacheTTL int) (int64, error) {
	return s.publishDynamicOffer(ctx, actor, model, expected, bindings, policy, releaseIntent, breaker, cacheTTL, nil, false)
}

func (s *Store) publishDynamicOffer(ctx context.Context, actor, model string, expected int64, bindings []BindingInput, policy routing.DynamicPolicy, releaseIntent string, breaker routing.BreakerConfig, cacheTTL int, offer *ServiceOfferInput, preserveExisting bool) (int64, error) {
	if releaseIntent != ReleaseTestOnly && releaseIntent != ReleaseCommercial {
		return 0, ErrInvalid
	}
	if offer != nil && (releaseIntent != ReleaseTestOnly || cacheTTL != 0) {
		return 0, ErrInvalid
	}
	if policy.Validate() != nil || routing.ValidateBreakerConfig(breaker) != nil || cacheTTL != 0 && (cacheTTL < 60 || cacheTTL > 86400) {
		return 0, ErrInvalid
	}
	if len(bindings) == 0 || len(bindings) > 1000 {
		return 0, ErrInvalid
	}
	// 041-P1: a branded_dynamic offer is structurally non-degrading. All
	// candidates share one quality tier (the !Auto path below enforces the
	// tier match), ordering never promotes a lower tier, and a public candidate
	// family needs at least a primary and an alternative.
	if offer != nil && offer.Kind == "branded_dynamic" {
		if policy.Scoring.Auto || policy.Scoring.AllowDegradation || len(bindings) < 2 {
			return 0, ErrInvalid
		}
	}
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].ChannelID < bindings[j].ChannelID })
	seen := map[routeBindingIdentity]bool{}
	bindingIDs := []string{}
	qualityTier := ""
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	var revision int64
	var profileVersion string
	var profileJSON []byte
	if e = tx.QueryRow(ctx, "SELECT active_revision,profile_version,meter_model_profile(id) FROM models WHERE id=$1 FOR UPDATE", model).Scan(&revision, &profileVersion, &profileJSON); e != nil {
		return 0, e
	}
	var profile provider.Profile
	if json.Unmarshal(profileJSON, &profile) != nil {
		return 0, ErrInvalid
	}
	if expected != revision {
		if preserveExisting {
			return 0, ErrRouteEditRevisionChanged
		}
		for _, binding := range bindings {
			if binding.ExpectedChannelVersionID != "" {
				return 0, ErrRouteEditRevisionChanged
			}
		}
		return 0, ErrConflict
	}
	if offer == nil {
		if e = requireOrdinaryRoute(ctx, tx, model); e != nil {
			return 0, e
		}
	}
	var previous routeEditSnapshot
	if preserveExisting {
		previous, e = routeEditBase(ctx, tx, model, revision, profileVersion, policy.CostPolicy)
		if e != nil {
			return 0, e
		}
		policy, releaseIntent, breaker, cacheTTL = previous.policy, previous.releaseIntent, previous.breaker, previous.cacheTTL
	}
	// Activation may legitimately point at an older revision. Allocate from
	// immutable history while holding the model lock, never from that pointer.
	var nextRevision int64
	if e = tx.QueryRow(ctx, "SELECT COALESCE(MAX(revision),0)+1 FROM route_policy_versions WHERE model_id=$1", model).Scan(&nextRevision); e != nil {
		return 0, e
	}
	policyID := uuid.NewString()
	var scoringJSON any
	var stickiness any
	if preserveExisting {
		scoringJSON, stickiness = previous.scoringJSON, previous.stickinessJSON
	} else {
		scoringJSON, _ = json.Marshal(policy.Scoring)
		if policy.Stickiness != nil {
			stickiness, _ = json.Marshal(policy.Stickiness)
		}
	}
	var qualityFloor any
	if policy.QualityFloor != "" {
		qualityFloor = policy.QualityFloor
	}
	var minMargin any
	if policy.MinMarginRate != nil {
		minMargin = *policy.MinMarginRate
	}
	var executionPolicy any
	if offer != nil {
		executionPolicy = offer.ExecutionPolicyVersionID
	}
	if _, e = tx.Exec(ctx, "INSERT INTO route_policy_versions(id,model_id,revision,cost_mode,unknown_cost_policy,release_intent,scoring,quality_floor,min_margin_rate,stickiness,failure_threshold,open_ms,half_open_tokens,cache_ttl_seconds,execution_policy_version_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)", policyID, model, nextRevision, policy.Mode, policy.UnknownCostPolicy, releaseIntent, scoringJSON, qualityFloor, minMargin, stickiness, breaker.FailureThreshold, breaker.OpenDuration.Milliseconds(), breaker.HalfOpenTokens, cacheTTL, executionPolicy); e != nil {
		return 0, e
	}
	for _, b := range bindings {
		if b.ExpectedChannelVersionID != "" && !canonicalPublicUUID(b.ExpectedChannelVersionID) {
			return 0, ErrInvalid
		}
		identity := routeBindingIdentity{channel: b.ChannelID, upstream: b.UpstreamModel}
		if seen[identity] || b.Weight <= 0 || b.Weight > 1_000_000 || b.MaxInflight <= 0 || b.MaxInflight > 1000 || b.UpstreamModel == "" {
			return 0, ErrInvalid
		}
		seen[identity] = true
		existing, retained := previous.bindings[identity]
		if preserveExisting {
			if b.PhysicalModelID != "" || b.Capability != nil || b.ExposeToCustomer != nil || b.ReleaseEvidenceID != "" || b.QualityEvidenceID != "" || (b.MaxInputCostRate == nil) != (b.MaxOutputCostRate == nil) {
				return 0, ErrInvalid
			}
			if retained {
				b.PhysicalModelID, b.ReleaseEvidenceID = existing.physicalID, existing.releaseEvidenceID
			} else if releaseIntent == ReleaseCommercial {
				return 0, ErrRouteEditQualification
			}
		}
		maxInput, err := parseCostRate(b.MaxInputCostRate)
		if err != nil {
			return 0, err
		}
		maxOutput, err := parseCostRate(b.MaxOutputCostRate)
		if err != nil {
			return 0, err
		}
		physicalID, capability, err := ensurePhysicalModel(ctx, tx, model, profile, b)
		if err != nil {
			if retained && errors.Is(err, ErrInvalid) {
				return 0, ErrRouteEditUnsupported
			}
			return 0, err
		}
		if !policy.Scoring.Auto {
			if qualityTier == "" {
				qualityTier = capability.QualityTier
			} else if qualityTier != capability.QualityTier {
				return 0, ErrInvalid
			}
		}
		if profile.ProtocolName() == provider.ProtocolGemini && !provider.ValidGeminiModel(b.UpstreamModel) {
			return 0, ErrInvalid
		}
		if offer == nil && b.QualityEvidenceID != "" || offer != nil && b.QualityEvidenceID == "" {
			return 0, ErrInvalid
		}
		var ver, channelKind string
		var enabled, quarantined bool
		if e = tx.QueryRow(ctx, "SELECT c.current_version,c.enabled,c.quarantined,v.channel_kind FROM channels c JOIN channel_versions v ON v.id=c.current_version AND v.channel_id=c.id WHERE c.id=$1 FOR SHARE OF c", b.ChannelID).Scan(&ver, &enabled, &quarantined, &channelKind); e != nil {
			return 0, e
		}
		if b.ExpectedChannelVersionID != "" && b.ExpectedChannelVersionID != ver {
			return 0, ErrRouteEditChannelChanged
		}
		if retained && existing.channelVersionID != ver {
			if releaseIntent == ReleaseCommercial {
				return 0, ErrRouteEditQualification
			}
			if b.ExpectedChannelVersionID == "" {
				return 0, ErrRouteEditChannelChanged
			}
		}
		if offer != nil && channelKind != "direct" {
			return 0, ErrInvalid
		}
		if !enabled || quarantined {
			return 0, ErrInvalid
		}
		rows, err := tx.Query(ctx, `SELECT k.revoked_at FROM channel_version_credentials p JOIN channel_credentials k ON k.id=p.credential_id WHERE p.channel_version_id=$1 ORDER BY k.id FOR SHARE OF k`, ver)
		if err != nil {
			return 0, err
		}
		live := false
		for rows.Next() {
			var revoked *time.Time
			if err = rows.Scan(&revoked); err != nil {
				rows.Close()
				return 0, err
			}
			live = live || revoked == nil
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, err
		}
		if !live {
			return 0, ErrInvalid
		}
		var isolated bool
		if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM route_binding_isolations WHERE channel_version_id=$1 AND upstream_model=$2)", ver, b.UpstreamModel).Scan(&isolated); e != nil {
			return 0, e
		}
		if isolated {
			return 0, ErrInvalid
		}
		var releaseEvidence any
		if releaseIntent == ReleaseCommercial {
			if err = validateCommercialBinding(ctx, tx, b.ReleaseEvidenceID, model, profileVersion, b.ChannelID, ver, b.UpstreamModel, "default"); err != nil {
				return 0, err
			}
			releaseEvidence = b.ReleaseEvidenceID
		} else if b.ReleaseEvidenceID != "" {
			return 0, ErrInvalid
		}
		var qualityEvidence any
		if offer != nil {
			qualityEvidence = b.QualityEvidenceID
		}
		var bindingID string
		if e = tx.QueryRow(ctx, `INSERT INTO model_bindings(route_policy_version_id,channel_id,channel_version_id,upstream_model,physical_model_id,priority,weight,max_inflight,variant_key,release_evidence_id,quality_evidence_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'default',$9,$10) RETURNING id`, policyID, b.ChannelID, ver, b.UpstreamModel, physicalID, b.Priority, b.Weight, b.MaxInflight, releaseEvidence, qualityEvidence).Scan(&bindingID); e != nil {
			return 0, e
		}
		bindingIDs = append(bindingIDs, bindingID)
		if offer != nil {
			if e = validateServiceOfferEvidenceTx(ctx, tx, *offer, model, profileVersion, profile.ProtocolName(), physicalID, b.ChannelID, ver, b.QualityEvidenceID); e != nil {
				return 0, e
			}
		}
		if maxInput != nil {
			if _, e = tx.Exec(ctx, `SELECT meter_insert_token_cap($1,'text_input_token',$2)`, bindingID, *maxInput); e != nil {
				return 0, e
			}
		}
		if maxOutput != nil {
			if _, e = tx.Exec(ctx, `SELECT meter_insert_token_cap($1,'text_output_token',$2)`, bindingID, *maxOutput); e != nil {
				return 0, e
			}
		}
	}
	if offer != nil {
		if e = insertServiceOfferTx(ctx, tx, actor, model, profileVersion, policyID, *offer, bindingIDs); e != nil {
			return 0, e
		}
	}
	if _, e = tx.Exec(ctx, "UPDATE models SET active_revision=$2 WHERE id=$1", model, nextRevision); e != nil {
		return 0, e
	}
	if e = audit(ctx, tx, actor, "route.publish", model); e != nil {
		return 0, e
	}
	return nextRevision, tx.Commit(ctx)
}

type Model struct {
	ID, Name, ProfileVersion string
	RequestedName            string
	Revision                 int64
	CacheTTLSeconds          int
	Profile                  provider.Profile
}

const authorizedModelSQL = `SELECT m.id,m.public_name,m.profile_version,m.active_revision,meter_model_profile(m.id),coalesce((SELECT p.cache_ttl_seconds FROM route_policy_versions p WHERE p.model_id=m.id AND p.revision=m.active_revision),0)
FROM models m
LEFT JOIN model_aliases a ON a.model_id=m.id AND a.alias=$4 AND a.state='active'
JOIN tenant_model_grants g ON g.model_id=m.id AND g.tenant_id=$1
JOIN memberships mb ON mb.tenant_id=$1 AND mb.user_id=$2
JOIN api_keys k ON k.id=$3 AND k.tenant_id=$1
WHERE (m.public_name=$4 OR a.alias IS NOT NULL)
  AND m.enabled
  AND (mb.allow_all_models OR EXISTS(SELECT 1 FROM member_model_grants mg WHERE mg.tenant_id=$1 AND mg.user_id=$2 AND mg.model_id=m.id))
  AND (m.id=ANY(k.scopes) OR '*'=ANY(k.scopes))
ORDER BY CASE WHEN m.public_name=$4 THEN 0 ELSE 1 END
LIMIT 1`

func (s *Store) AuthorizedModel(ctx context.Context, tenant, user, key, name string) (Model, error) {
	m := Model{}
	var raw []byte
	e := s.Pool.QueryRow(ctx, authorizedModelSQL, tenant, user, key, name).Scan(&m.ID, &m.Name, &m.ProfileVersion, &m.Revision, &raw, &m.CacheTTLSeconds)
	if e == nil {
		m.RequestedName = name
		e = json.Unmarshal(raw, &m.Profile)
	}
	return m, e
}

type Candidate struct {
	BindingID, ChannelID, VersionID, CredentialID, UpstreamModel, URL, Region, Secret string
	ChannelKind, IntegrationMode                                                      string
	QualityEvidenceID, QualityExclusionReason                                         string
	Quality                                                                           routing.QualityEvidenceSnapshot
	PolicyVersionID, PhysicalModelID                                                  string
	ExclusionReason                                                                   string
	AllowedCIDRs                                                                      []string
	Priority, Weight, MaxInflight                                                     int
	CredentialWeight, CredentialMaxInflight                                           int
	CostPolicy                                                                        routing.CostPolicy
	DynamicPolicy                                                                     routing.DynamicPolicy
	Physical                                                                          routing.PhysicalCapability
	Stats                                                                             routing.StatsSnapshot
	Breaker                                                                           routing.BreakerConfig
	CostQuote                                                                         routecost.Quote
	CostLimits                                                                        routecost.Limits
	ProcurementManaged                                                                bool
	ProcurementState, ProcurementAvailable                                            string
}

func (s *Store) Candidates(ctx context.Context, model string, revision int64) ([]Candidate, error) {
	all, err := s.CandidateSnapshot(ctx, model, revision)
	if err != nil {
		return nil, err
	}
	available := make([]Candidate, 0, len(all))
	for _, candidate := range all {
		if candidate.ExclusionReason == "" {
			available = append(available, candidate)
		}
	}
	return available, nil
}

// CandidateSnapshot preserves exclusion metadata for explaining an admitted
// choice. Unavailable credentials are never decrypted or made dispatchable.
func (s *Store) CandidateSnapshot(ctx context.Context, model string, revision int64) ([]Candidate, error) {
	rows, e := s.Pool.Query(ctx, `WITH quote_clock AS MATERIALIZED (SELECT clock_timestamp() AS at) SELECT p.id,b.id,coalesce(b.quality_evidence_id,''),b.channel_id,b.channel_version_id,cp.credential_id,b.upstream_model,b.physical_model_id,pm.capability,pm.state,v.base_url,v.region,v.allowed_cidrs,v.channel_kind,v.integration_mode,b.priority,b.weight,b.max_inflight,cp.weight,cp.max_inflight,k.secret_ciphertext,CASE WHEN NOT c.enabled THEN 'disabled' WHEN c.quarantined THEN 'channel_quarantined' WHEN k.revoked_at IS NOT NULL THEN 'credential_revoked' WHEN EXISTS(SELECT 1 FROM route_binding_isolations i WHERE i.channel_version_id=b.channel_version_id AND i.upstream_model=b.upstream_model) THEN 'binding_isolated' ELSE '' END,p.cost_mode,p.unknown_cost_policy,p.failure_threshold,p.open_ms,p.half_open_tokens,p.scoring,p.quality_floor,p.min_margin_rate,p.stickiness,COALESCE((SELECT jsonb_agg(jsonb_build_object('dimension',l.dimension,'unit',l.unit,'numerator',l.numerator::text,'denominator',l.denominator::text) ORDER BY l.dimension COLLATE "C") FROM binding_cost_rate_limits l WHERE l.binding_id=b.id),'[]'::jsonb),ms.canonical,ms.schema_digest,b.variant_key,coalesce(q.id,''),coalesce(q.basis,'unknown'),coalesce(q.currency,'CNY'),q.rates_canonical,q.rates_digest,(pb.id IS NOT NULL),CASE WHEN EXISTS(SELECT 1 FROM procurement_reservations pr WHERE pr.account_id=pa.id AND pr.anomaly AND pr.state IN ('unknown','disputed')) THEN 'paused' ELSE coalesce(pa.state,'') END,coalesce((pa.limit_amount::numeric-pa.spent_amount-pa.held_amount)::text,'') FROM route_policy_versions p JOIN model_capability_versions profile ON profile.id=p.profile_version AND profile.model_id=p.model_id JOIN meter_schemas ms ON ms.id=profile.schema_id AND ms.schema_digest=profile.schema_digest JOIN model_bindings b ON b.route_policy_version_id=p.id JOIN physical_models pm ON pm.id=b.physical_model_id AND pm.logical_model_id=p.model_id AND pm.upstream_model=b.upstream_model JOIN channels c ON c.id=b.channel_id JOIN channel_versions v ON v.id=b.channel_version_id JOIN channel_version_credentials cp ON cp.channel_version_id=v.id JOIN channel_credentials k ON k.id=cp.credential_id LEFT JOIN credential_procurement_bindings pb ON pb.credential_id=k.id LEFT JOIN procurement_accounts pa ON pa.id=pb.account_id CROSS JOIN quote_clock clock LEFT JOIN LATERAL (SELECT cv.id,cv.basis,cv.currency,cv.rates_canonical,cv.rates_digest FROM cost_versions cv WHERE cv.channel_id=b.channel_id AND cv.upstream_model=b.upstream_model AND cv.schema_id=profile.schema_id AND cv.schema_digest=profile.schema_digest AND cv.variant_key=b.variant_key AND cv.effective_at<=clock.at ORDER BY cv.effective_at DESC,cv.created_at DESC,cv.id DESC LIMIT 1) q ON true WHERE p.model_id=$1 AND p.revision=$2 ORDER BY b.channel_id,b.id,cp.position`, model, revision)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	all := []Candidate{}
	for rows.Next() {
		v := Candidate{}
		var ciphertext string
		var caps, scoring, stickiness, physicalRaw []byte
		var physicalState string
		var qualityFloor *string
		var openMS int
		quote := routecost.StoredInput{}
		if e = rows.Scan(&v.PolicyVersionID, &v.BindingID, &v.QualityEvidenceID, &v.ChannelID, &v.VersionID, &v.CredentialID, &v.UpstreamModel, &v.PhysicalModelID, &physicalRaw, &physicalState, &v.URL, &v.Region, &v.AllowedCIDRs, &v.ChannelKind, &v.IntegrationMode, &v.Priority, &v.Weight, &v.MaxInflight, &v.CredentialWeight, &v.CredentialMaxInflight, &ciphertext, &v.ExclusionReason, &v.CostPolicy.Mode, &v.CostPolicy.UnknownCostPolicy, &v.Breaker.FailureThreshold, &openMS, &v.Breaker.HalfOpenTokens, &scoring, &qualityFloor, &v.DynamicPolicy.MinMarginRate, &stickiness, &caps, &quote.SchemaCanonical, &quote.SchemaDigest, &quote.VariantKey, &quote.VersionID, &quote.Basis, &quote.Currency, &quote.RatesCanonical, &quote.RatesDigest, &v.ProcurementManaged, &v.ProcurementState, &v.ProcurementAvailable); e != nil {
			return nil, e
		}
		if json.Unmarshal(physicalRaw, &v.Physical) != nil || v.Physical.Validate() != nil || len(scoring) > 0 && json.Unmarshal(scoring, &v.DynamicPolicy.Scoring) != nil || len(stickiness) > 0 && json.Unmarshal(stickiness, &v.DynamicPolicy.Stickiness) != nil {
			return nil, ErrInvalid
		}
		v.DynamicPolicy.CostPolicy = v.CostPolicy
		if qualityFloor != nil {
			v.DynamicPolicy.QualityFloor = *qualityFloor
		}
		if v.DynamicPolicy.Validate() != nil {
			return nil, ErrInvalid
		}
		if physicalState == "retired" && v.ExclusionReason == "" {
			v.ExclusionReason = "disabled"
		}
		v.Breaker.OpenDuration = time.Duration(openMS) * time.Millisecond
		quote.ChannelID, quote.UpstreamModel = v.ChannelID, v.UpstreamModel
		v.CostQuote, e = routecost.ParseStoredQuote(quote)
		if e != nil {
			return nil, e
		}
		v.CostLimits, e = routecost.ParseLimits(v.CostQuote.Schema(), caps)
		if e != nil {
			return nil, e
		}
		if v.ExclusionReason == "" {
			v.Secret, e = s.Secrets.OpenFor(ciphertext, "provider:platform", v.CredentialID)
			if e != nil {
				return nil, e
			}
		}
		all = append(all, v)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	rows.Close()
	if e = s.attachRouteStats(ctx, model, all); e != nil {
		return nil, e
	}
	if e = s.attachOfferCandidates(ctx, model, revision, all); e != nil {
		return nil, e
	}
	return all, nil
}

func NetworkPolicy(raw string, cidrs []string) provider.NetworkPolicy {
	p := provider.NetworkPolicy{AllowedCIDRs: cidrs}
	u, e := url.Parse(raw)
	if e == nil && len(cidrs) > 0 {
		p.AllowHTTP = u.Scheme == "http"
		if n, e := strconv.ParseUint(u.Port(), 10, 16); e == nil && n > 0 {
			p.AllowedPorts = []uint16{uint16(n)}
		}
	}
	return p
}
