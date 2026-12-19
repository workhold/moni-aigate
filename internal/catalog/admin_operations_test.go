package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func digestOf(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func TestAdminOperationTransitionGraph(t *testing.T) {
	legal := []struct {
		from, to AdminOperationState
	}{
		{AdminOperationPrepared, AdminOperationDispatching},
		{AdminOperationPrepared, AdminOperationUnknown},
		{AdminOperationPrepared, AdminOperationRejected},
		{AdminOperationDispatching, AdminOperationSubmitted},
		{AdminOperationDispatching, AdminOperationUnknown},
		{AdminOperationSubmitted, AdminOperationApplied},
		{AdminOperationSubmitted, AdminOperationRejected},
		{AdminOperationSubmitted, AdminOperationPartialNeedsReview},
		{AdminOperationSubmitted, AdminOperationUnknown},
		{AdminOperationUnknown, AdminOperationApplied},
		{AdminOperationUnknown, AdminOperationRejected},
		{AdminOperationUnknown, AdminOperationPartialNeedsReview},
	}
	for _, edge := range legal {
		if !AdminOperationTransitionAllowed(edge.from, edge.to) {
			t.Fatalf("expected %s -> %s to be legal", edge.from, edge.to)
		}
	}
	// Terminal states never leave. prepared cannot jump straight to applied,
	// and unknown cannot go back to prepared: the original fact must be
	// resolved, not retried under a new intent.
	illegal := []struct {
		from, to AdminOperationState
	}{
		{AdminOperationPrepared, AdminOperationApplied},
		{AdminOperationPrepared, AdminOperationSubmitted},
		{AdminOperationUnknown, AdminOperationPrepared},
		{AdminOperationUnknown, AdminOperationDispatching},
		{AdminOperationUnknown, AdminOperationUnknown},
		{AdminOperationApplied, AdminOperationUnknown},
		{AdminOperationRejected, AdminOperationApplied},
		{AdminOperationPartialNeedsReview, AdminOperationApplied},
	}
	for _, edge := range illegal {
		if AdminOperationTransitionAllowed(edge.from, edge.to) {
			t.Fatalf("expected %s -> %s to be rejected", edge.from, edge.to)
		}
	}
}

func TestCanonicalAdminOperationDigestIsOrderIndependent(t *testing.T) {
	left, leftDigest, err := CanonicalAdminOperation(PrepareAdminOperationInput{
		Kind: "litellm", ResourceType: "deployment", ResourceID: "dep-1",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`{"b":2,"a":1}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	right, rightDigest, err := CanonicalAdminOperation(PrepareAdminOperationInput{
		Kind: "litellm", ResourceType: "deployment", ResourceID: "dep-1",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(` { "a" : 1 , "b" : 2 } `),
	})
	if err != nil {
		t.Fatal(err)
	}
	if leftDigest != rightDigest || string(left.Desired) != string(right.Desired) {
		t.Fatalf("equivalent intents produced different digests: %s vs %s", leftDigest, rightDigest)
	}
	if _, _, err = CanonicalAdminOperation(PrepareAdminOperationInput{
		Kind: "litellm", ResourceType: "deployment", ResourceID: "dep-1",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`[]`),
	}); err == nil {
		t.Fatal("non-object desired accepted")
	}
	if _, _, err = CanonicalAdminOperation(PrepareAdminOperationInput{
		Kind: "LiteLLM", ResourceType: "deployment", ResourceID: "dep-1",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`{"a":1}`),
	}); err == nil {
		t.Fatal("non-canonical kind accepted")
	}
}
