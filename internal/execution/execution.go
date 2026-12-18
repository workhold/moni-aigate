// Package execution is the thin one-shot seam in front of provider.Client.
// It never changes selection, first-event, cancellation, retry or settlement
// behaviour; it only records execution evidence for an admitted attempt.
package execution

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

const (
	AdapterKind    = "passthrough"
	AdapterVersion = "v1"
	Source         = "execution"

	StatusMissing = "missing"
	StatusUnknown = "unknown"
)

// ErrPolicyMismatch is returned before any upstream I/O when a frozen
// execution policy does not satisfy the first-slice contract.
var ErrPolicyMismatch = errors.New("execution policy is outside the supported first slice")

// Evidence is the safe projection of one outer attempt. It is append-only and
// never a settlement, usage or cost authority.
type Evidence struct {
	AdapterKind         string `json:"adapter_kind"`
	AdapterVersion      string `json:"adapter_version"`
	OuterRequestID      string `json:"outer_request_id"`
	OuterAttemptID      string `json:"outer_attempt_id"`
	ChannelID           string `json:"channel_id"`
	ChannelVersionID    string `json:"channel_version_id"`
	BindingID           string `json:"binding_id"`
	PhysicalModelID     string `json:"physical_model_id"`
	UpstreamModel       string `json:"upstream_model"`
	ExecutionPolicyID   string `json:"execution_policy_id"`
	InnerPoolVersion    string `json:"inner_pool_version"`
	InnerPoolDigest     string `json:"inner_pool_digest"`
	DownstreamRequestID string `json:"downstream_request_id"`
	FinalAccountAlias   string `json:"final_account_alias"`
	ActualModel         string `json:"actual_model"`
	ProtocolOutcome     string `json:"protocol_outcome"`
	TransportEndReason  string `json:"transport_end_reason"`
	FirstContentStatus  string `json:"first_content_status"`
	Committed           bool   `json:"committed"`
	UsageStatus         string `json:"usage_status"`
	CostStatus          string `json:"cost_status"`
	ChildDispatchCount  int64  `json:"child_dispatch_count"`
	ObservedAt          string `json:"observed_at"`
	EvidenceDigest      string `json:"evidence_digest"`
}

// Adapter performs one upstream call and returns its evidence.
type Adapter interface {
	Do(ctx context.Context, frozen *routing.FrozenExecution, endpoint provider.Endpoint, request *provider.Request) (*provider.Response, Evidence, error)
}

type passthrough struct {
	client *provider.Client
}

// NewPassthrough wraps an existing provider client without changing its
// transport, timeout or redaction behaviour.
func NewPassthrough(client *provider.Client) Adapter { return passthrough{client: client} }

func (adapter passthrough) Do(ctx context.Context, frozen *routing.FrozenExecution, endpoint provider.Endpoint, request *provider.Request) (*provider.Response, Evidence, error) {
	evidence := Evidence{
		AdapterKind: AdapterKind, AdapterVersion: AdapterVersion,
		FinalAccountAlias: StatusUnknown, ActualModel: StatusUnknown,
		FirstContentStatus: StatusMissing, UsageStatus: StatusUnknown, CostStatus: StatusUnknown,
		DownstreamRequestID: StatusMissing,
	}
	if frozen == nil {
		evidence.ExecutionPolicyID = "policy_unbound"
		evidence.InnerPoolVersion = StatusUnknown
		evidence.InnerPoolDigest = StatusUnknown
	} else {
		if err := frozen.ExecutionPolicy.Validate(); err != nil {
			return nil, evidence, ErrPolicyMismatch
		}
		evidence.OuterRequestID = frozen.RequestID
		evidence.OuterAttemptID = frozen.OuterAttemptID
		evidence.ChannelID = frozen.ChannelID
		evidence.ChannelVersionID = frozen.ChannelVersionID
		evidence.BindingID = frozen.BindingID
		evidence.PhysicalModelID = frozen.PhysicalModelID
		evidence.ExecutionPolicyID = frozen.ExecutionPolicy.ID
		evidence.InnerPoolVersion = optional(frozen.InnerPoolVersion)
		evidence.InnerPoolDigest = optional(frozen.InnerPoolDigest)
	}
	if request != nil {
		evidence.UpstreamModel = request.Model
	}
	response, err := adapter.client.Do(ctx, endpoint, request)
	if response != nil && response.DownstreamRequestID != "" {
		evidence.DownstreamRequestID = response.DownstreamRequestID
	}
	evidence.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	evidence.EvidenceDigest = digest(evidence)
	return response, evidence, err
}

func optional(value string) string {
	if value == "" {
		return StatusUnknown
	}
	return value
}

// DigestOf recomputes the canonical evidence digest after any late field is
// filled by the caller.
func DigestOf(evidence Evidence) string { return digest(evidence) }

func digest(evidence Evidence) string {
	evidence.EvidenceDigest = ""
	raw, _ := json.Marshal(evidence)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
