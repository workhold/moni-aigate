package main

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/provider"
)

func testManifest(t *testing.T) Manifest {
	t.Helper()
	m := Manifest{SchemaVersion: 1, ChannelKind: "new_api", IntegrationMode: "external_relay", PoolVersion: "pool-v1", ExpectedModel: "deepseek-chat", RetryGeneration: "retry-v1", Members: []Member{{ChannelID: "12", Model: "deepseek-chat", Mapping: map[string]string{"deepseek-chat": "deepseek-chat"}}}}
	raw, err := canonicalManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	m.PoolDigest = hex.EncodeToString(sum[:])
	return m
}

func TestFixedPoolObservationNeedsInnerDispatchEvidence(t *testing.T) {
	m := testManifest(t)
	o := Observation{Channels: []provider.NewAPIChannel{{ID: "12", Name: "fixed", Status: 1, Models: []string{"deepseek-chat"}, Mapping: map[string]string{"deepseek-chat": "deepseek-chat"}}}}
	got := audit(m, o, nil)
	if got.Status != "unproven" || got.CommercialEligible || got.PoolStatus != "match" || got.DispatchStatus != "missing" {
		t.Fatalf("missing inner evidence was accepted: %+v", got)
	}
}

func TestFixedPoolEvidenceMatchesOnlySameGenerationAndModel(t *testing.T) {
	m := testManifest(t)
	o := Observation{Channels: []provider.NewAPIChannel{{ID: "12", Name: "fixed", Status: 1, Models: []string{"deepseek-chat"}, Mapping: map[string]string{"deepseek-chat": "deepseek-chat"}}}}
	d := []Dispatch{{OuterRequestID: "outer-1", InnerRequestID: "inner-1", ChannelID: "12", ActualModel: "deepseek-chat", AccountAlias: "acct-a", PoolVersion: m.PoolVersion, PoolDigest: m.PoolDigest, RetryGeneration: m.RetryGeneration, Terminal: true}}
	got := audit(m, o, d)
	if got.Status != "proven" || !got.CommercialEligible || got.PoolStatus != "match" || got.DispatchStatus != "match" {
		t.Fatalf("valid evidence rejected: %+v", got)
	}
	d[0].ActualModel = "other-model"
	got = audit(m, o, d)
	if got.Status != "unproven" || got.CommercialEligible {
		t.Fatalf("actual model mismatch accepted: %+v", got)
	}
}

func TestFixedPoolRejectsInactiveMemberAndDuplicateOuterDispatch(t *testing.T) {
	m := testManifest(t)
	o := Observation{Channels: []provider.NewAPIChannel{{ID: "12", Name: "fixed", Status: 2, Models: []string{"deepseek-chat"}, Mapping: map[string]string{"deepseek-chat": "deepseek-chat"}}}}
	d := []Dispatch{
		{OuterRequestID: "outer-1", InnerRequestID: "inner-1", ChannelID: "12", ActualModel: "deepseek-chat", AccountAlias: "acct-a", PoolVersion: m.PoolVersion, PoolDigest: m.PoolDigest, RetryGeneration: m.RetryGeneration, Terminal: true},
		{OuterRequestID: "outer-1", InnerRequestID: "inner-2", ChannelID: "12", ActualModel: "deepseek-chat", AccountAlias: "acct-b", PoolVersion: m.PoolVersion, PoolDigest: m.PoolDigest, RetryGeneration: m.RetryGeneration, Terminal: true},
	}
	got := audit(m, o, d)
	if got.Status != "unproven" || got.CommercialEligible || got.PoolStatus != "mismatch" || got.DispatchStatus != "mismatch" {
		t.Fatalf("unsafe pool evidence accepted: %+v", got)
	}
}

func TestFixedPoolRejectsDispatchOutsidePoolOrPlaceholderAlias(t *testing.T) {
	m := testManifest(t)
	o := Observation{Channels: []provider.NewAPIChannel{{ID: "12", Name: "fixed", Status: 1, Models: []string{"deepseek-chat"}, Mapping: map[string]string{"deepseek-chat": "deepseek-chat"}}}}
	d := []Dispatch{{OuterRequestID: "outer-1", InnerRequestID: "inner-1", ChannelID: "99", ActualModel: "deepseek-chat", AccountAlias: "unknown", PoolVersion: m.PoolVersion, PoolDigest: m.PoolDigest, RetryGeneration: m.RetryGeneration, Terminal: true}}
	got := audit(m, o, d)
	if got.Status != "unproven" || got.CommercialEligible || got.DispatchStatus != "mismatch" {
		t.Fatalf("out-of-pool dispatch was accepted: %+v", got)
	}
}

func TestFixedPoolRejectsCaseInsensitivePlaceholderAlias(t *testing.T) {
	m := testManifest(t)
	o := Observation{Channels: []provider.NewAPIChannel{{ID: "12", Name: "fixed", Status: 1, Models: []string{"deepseek-chat"}, Mapping: map[string]string{"deepseek-chat": "deepseek-chat"}}}}
	d := []Dispatch{{OuterRequestID: "outer-1", InnerRequestID: "inner-1", ChannelID: "12", ActualModel: "deepseek-chat", AccountAlias: "Unknown", PoolVersion: m.PoolVersion, PoolDigest: m.PoolDigest, RetryGeneration: m.RetryGeneration, Terminal: true}}
	got := audit(m, o, d)
	if got.Status != "unproven" || got.CommercialEligible || got.DispatchStatus != "mismatch" {
		t.Fatalf("case-insensitive placeholder alias was accepted: %+v", got)
	}
}

func TestFixedPoolRejectsAdditionalObservedMapping(t *testing.T) {
	m := testManifest(t)
	o := Observation{Channels: []provider.NewAPIChannel{{ID: "12", Name: "fixed", Status: 1, Models: []string{"deepseek-chat"}, Mapping: map[string]string{"deepseek-chat": "deepseek-chat", "extra": "other"}}}}
	got := audit(m, o, nil)
	if got.Status != "unproven" || got.CommercialEligible || got.PoolStatus != "mismatch" {
		t.Fatalf("additional observed mapping was accepted: %+v", got)
	}
}
