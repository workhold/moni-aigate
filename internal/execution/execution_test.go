package execution

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/moni-ai/moni-aigate/internal/economics"
	"github.com/moni-ai/moni-aigate/internal/provider"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

const policyID = "9e5b0f36-3d1f-4f52-96d9-0e6b0f4d1f10"

func validPolicy() economics.ExecutionPolicy {
	policy := economics.P0ExecutionPolicy(policyID)
	policy.CreatedBy = "3de122cf-35eb-4322-b0dd-b363fe7eab00"
	policy.CreatedAt = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	return policy
}

func frozen(policy economics.ExecutionPolicy) *routing.FrozenExecution {
	return &routing.FrozenExecution{
		RequestID: "3de122cf-35eb-4322-b0dd-b363fe7eab00", OuterAttemptID: "5ac1d1b8-76ba-4421-b467-e6b1cf54719a",
		ChannelID: "c", ChannelVersionID: "v", BindingID: "b", PhysicalModelID: "p", ExecutionPolicy: policy,
	}
}

func chatRequest(t *testing.T) *provider.Request {
	t.Helper()
	request, err := provider.ParseChat([]byte(`{"model":"public-model","messages":[{"role":"user","content":"hi"}]}`),
		provider.Profile{Version: "p1", Model: "public-model", InputTokenUpperBound: 8192, ContextLimit: 10240, OutputLimit: 2048, DefaultOutputLimit: 128})
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func localEndpoint(t *testing.T, raw string) provider.Endpoint {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	return provider.Endpoint{URL: raw, APIKey: "test-key", Network: provider.NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{uint16(port)}}}
}

func TestPassthroughRecordsAllowlistedDownstreamRequestID(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Oneapi-Request-Id", "gateway-42")
		writer.Header().Set("X-Private-Account", "secret-alias")
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer upstream.Close()
	adapter := NewPassthrough(provider.NewClient(provider.ClientOptions{}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, evidence, callErr := adapter.Do(ctx, frozen(validPolicy()), localEndpoint(t, upstream.URL), chatRequest(t))
	if callErr != nil {
		t.Fatal(callErr)
	}
	defer response.Close()
	if evidence.DownstreamRequestID != "gateway-42" {
		t.Fatalf("downstream request id not captured: %+v", evidence)
	}
	if evidence.FinalAccountAlias != StatusUnknown || evidence.ActualModel != StatusUnknown {
		t.Fatalf("unobserved identity must stay unknown: %+v", evidence)
	}
	if evidence.EvidenceDigest == "" || evidence.ChildDispatchCount != 0 {
		t.Fatalf("evidence digest or child dispatch missing: %+v", evidence)
	}
}

func TestPassthroughRejectsUnsupportedPolicyBeforeUpstreamCall(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{}`))
	}))
	defer upstream.Close()
	adapter := NewPassthrough(provider.NewClient(provider.ClientOptions{}))
	policy := validPolicy()
	policy.MaxRelayDepth = 1
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, callErr := adapter.Do(ctx, frozen(policy), localEndpoint(t, upstream.URL), chatRequest(t))
	if callErr != ErrPolicyMismatch {
		t.Fatalf("expected policy mismatch, got %v", callErr)
	}
	if calls != 0 {
		t.Fatal("unsupported policy reached the upstream")
	}
}

func TestPassthroughWithoutFrozenPolicyStaysTransparent(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer upstream.Close()
	adapter := NewPassthrough(provider.NewClient(provider.ClientOptions{}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, evidence, callErr := adapter.Do(ctx, nil, localEndpoint(t, upstream.URL), chatRequest(t))
	if callErr != nil {
		t.Fatal(callErr)
	}
	defer response.Close()
	if evidence.ExecutionPolicyID != "policy_unbound" || evidence.OuterAttemptID != "" || evidence.UpstreamModel != "public-model" {
		t.Fatalf("unbound evidence shape is wrong: %+v", evidence)
	}
}

func TestEvidenceDigestIsStableAndExcludesItself(t *testing.T) {
	first := Evidence{AdapterKind: AdapterKind, AdapterVersion: AdapterVersion, OuterAttemptID: "a", ObservedAt: "2026-12-18T00:00:00Z"}
	second := first
	first.EvidenceDigest = digest(first)
	second.EvidenceDigest = digest(second)
	if first.EvidenceDigest != second.EvidenceDigest || len(first.EvidenceDigest) != 64 {
		t.Fatalf("digest is not stable: %s vs %s", first.EvidenceDigest, second.EvidenceDigest)
	}
	third := first
	third.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if digest(third) == first.EvidenceDigest {
		t.Fatal("digest ignored a field change")
	}
}
