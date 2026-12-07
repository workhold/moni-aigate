package catalog

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type GatewayOnboardingProbeInput struct {
	ExpectedVersion  string `json:"expected_version"`
	DiscoveryID      string `json:"discovery_id"`
	UpstreamModel    string `json:"upstream_model"`
	OutputLimitField string `json:"output_limit_field"`
}

type GatewayOnboardingProbeResult struct {
	ProtocolSuccess bool                 `json:"protocol_success"`
	UsageStatus     provider.UsageStatus `json:"usage_status"`
	Consumption     string               `json:"consumption"`
	ErrorCode       string               `json:"error_code,omitempty"`
	LatencyMS       int64                `json:"latency_ms"`
}

type GatewayOnboardingProbe struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	OK            bool   `json:"ok"`
	UpstreamModel string `json:"upstream_model"`
	CostStatus    string `json:"cost_status"`
	GatewayOnboardingProbeResult
}

func (s *Store) ReadGatewayOnboardingProbe(ctx context.Context, channel string, input GatewayOnboardingProbeInput) (GatewayOnboardingProbe, error) {
	result := GatewayOnboardingProbe{
		Status: "pending", UpstreamModel: input.UpstreamModel, CostStatus: "unknown",
		GatewayOnboardingProbeResult: GatewayOnboardingProbeResult{UsageStatus: provider.UsageMissing, Consumption: string(provider.ConsumptionUnknown)},
	}
	var outputLimitField string
	var completed bool
	err := s.Pool.QueryRow(ctx, `
SELECT p.id,p.output_limit_field,r.probe_id IS NOT NULL,
       coalesce(r.protocol_success,false),coalesce(r.usage_status,'missing'),
       coalesce(r.consumption,'unknown'),coalesce(r.error_code,''),coalesce(r.latency_ms,0)
FROM gateway_onboarding_probes p
JOIN channel_model_discoveries d ON d.id=p.discovery_id
LEFT JOIN gateway_onboarding_probe_results r ON r.probe_id=p.id
WHERE d.id=$1 AND d.channel_id=$2 AND d.channel_version_id=$3 AND p.upstream_model=$4`, input.DiscoveryID, channel, input.ExpectedVersion, input.UpstreamModel).Scan(
		&result.ID, &outputLimitField, &completed, &result.ProtocolSuccess, &result.UsageStatus, &result.Consumption, &result.ErrorCode, &result.LatencyMS,
	)
	if err != nil {
		return result, err
	}
	if outputLimitField != input.OutputLimitField {
		return result, ErrConflict
	}
	if completed {
		result.Status = "failed"
		result.OK = result.ErrorCode == ""
		if result.OK {
			result.Status = "passed"
		}
	}
	return result, nil
}

func (s *Store) BeginGatewayOnboardingProbe(ctx context.Context, actor, channel string, input GatewayOnboardingProbeInput) (string, provider.Endpoint, error) {
	var endpoint provider.Endpoint
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", endpoint, err
	}
	defer tx.Rollback(ctx)
	var baseURL, credential, ciphertext string
	var cidrs []string
	err = tx.QueryRow(ctx, `
SELECT v.base_url,v.allowed_cidrs,k.id,k.secret_ciphertext
FROM channel_model_discoveries d
JOIN channel_model_discovery_results r ON r.discovery_id=d.id
JOIN channels c ON c.id=d.channel_id
JOIN channel_versions v ON v.id=d.channel_version_id
JOIN channel_version_credentials p ON p.channel_version_id=v.id AND p.channel_id=c.id AND p.credential_id=d.credential_id
JOIN channel_credentials k ON k.id=p.credential_id AND k.channel_id=c.id
WHERE d.id=$1 AND c.id=$2 AND v.id=$3 AND c.current_version=v.id AND c.enabled AND NOT c.quarantined
  AND v.channel_kind <> 'direct' AND v.integration_mode='external_relay' AND k.revoked_at IS NULL
  AND d.format='openai' AND r.status='completed' AND r.model_ids ? $4::text
  AND NOT EXISTS(SELECT 1 FROM route_binding_isolations i WHERE i.channel_version_id=v.id AND i.upstream_model=$4)
FOR SHARE OF c,k`, input.DiscoveryID, channel, input.ExpectedVersion, input.UpstreamModel).Scan(&baseURL, &cidrs, &credential, &ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", endpoint, ErrConflict
	}
	if err != nil {
		return "", endpoint, err
	}
	secret, err := s.Secrets.OpenFor(ciphertext, "provider:platform", credential)
	if err != nil {
		return "", endpoint, err
	}
	id := uuid.NewString()
	if err = tx.QueryRow(ctx, `
INSERT INTO gateway_onboarding_probes(id,actor,discovery_id,upstream_model,output_limit_field)
VALUES($1,$2,$3,$4,$5) ON CONFLICT (discovery_id,upstream_model) DO NOTHING RETURNING id`,
		id, actor, input.DiscoveryID, input.UpstreamModel, input.OutputLimitField).Scan(&id); err != nil {
		return "", endpoint, err
	}
	if err = audit(ctx, tx, actor, "channel.onboarding_probe.start", id); err != nil {
		return "", endpoint, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", endpoint, err
	}
	return id, provider.Endpoint{URL: baseURL + "/chat/completions", Model: input.UpstreamModel, APIKey: secret, Network: NetworkPolicy(baseURL, cidrs)}, nil
}

func (s *Store) RecheckGatewayOnboardingProbe(ctx context.Context, id string) error {
	var valid bool
	err := s.Pool.QueryRow(ctx, `
SELECT c.enabled AND NOT c.quarantined AND c.current_version=d.channel_version_id AND k.revoked_at IS NULL
       AND NOT EXISTS(SELECT 1 FROM route_binding_isolations i WHERE i.channel_version_id=d.channel_version_id AND i.upstream_model=p.upstream_model)
FROM gateway_onboarding_probes p
JOIN channel_model_discoveries d ON d.id=p.discovery_id
JOIN channels c ON c.id=d.channel_id
JOIN channel_credentials k ON k.id=d.credential_id
WHERE p.id=$1`, id).Scan(&valid)
	if err == nil && !valid {
		return ErrConflict
	}
	return err
}

func (s *Store) FinishGatewayOnboardingProbe(ctx context.Context, actor, id string, result GatewayOnboardingProbeResult) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
INSERT INTO gateway_onboarding_probe_results(probe_id,protocol_success,usage_status,consumption,error_code,latency_ms)
VALUES($1,$2,$3,$4,$5,$6)`, id, result.ProtocolSuccess, result.UsageStatus, result.Consumption, result.ErrorCode, result.LatencyMS)
	if err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "channel.onboarding_probe.finish", id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
