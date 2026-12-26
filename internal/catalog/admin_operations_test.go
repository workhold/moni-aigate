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
		Kind: "new_api", ResourceType: "channel", ResourceID: "42",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`{"weight":2,"priority":-1}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	right, rightDigest, err := CanonicalAdminOperation(PrepareAdminOperationInput{
		Kind: "new_api", ResourceType: "channel", ResourceID: "42",
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(` { "priority" : -1 , "weight" : 2 } `),
	})
	if err != nil {
		t.Fatal(err)
	}
	if leftDigest != digestOf(`{"priority":-1,"weight":2}`) || leftDigest != rightDigest || string(left.Desired) != string(right.Desired) {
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
		BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(`{"blocked":true}`),
	}); err == nil {
		t.Fatal("non-canonical kind accepted")
	}
}

func TestCanonicalAdminOperationOnlyTypedIntent(t *testing.T) {
	for i, tc := range []struct {
		kind, typ, id, desired string
		valid                  bool
	}{
		{"new_api", "channel", "42", `{"priority":-3}`, true},
		{"new_api", "channel", "42", `{"weight":0}`, true},
		{"litellm", "deployment", "dep-1", `{"blocked":false}`, true},
		{"litellm", "deployment", "shared", `{"blocked":true}`, true},
		{"custom", "channel", "42", `{"weight":1}`, false},
		{"new_api", "deployment", "42", `{"weight":1}`, false},
		{"new_api", "channel", "042", `{"weight":1}`, false},
		{"new_api", "channel", "0", `{"weight":1}`, false},
		{"new_api", "channel", "1", `{"weight":-1}`, false},
		{"new_api", "channel", "1", `{"priority":1.5}`, false},
		{"new_api", "channel", "1", `{"priority":9223372036854775808}`, false},
		{"new_api", "channel", "1", `{"weight":"2"}`, false},
		{"new_api", "channel", "1", `{"weight":1,"weight":2}`, false},
		{"new_api", "channel", "1", `{"weight":1}{}`, false},
		{"new_api", "channel", "1", `{"blocked":false}`, false},
		{"litellm", "deployment", "dep-1", `{"blocked":null}`, false},
		{"litellm", "deployment", "dep-1", `{"blocked":0}`, false},
		{"litellm", "deployment", "dep-1", `{"blocked":"true"}`, false},
		{"litellm", "deployment", "dep-1", `{"blocked":{"token":"sentinel"}}`, false},
		{"litellm", "deployment", "dep-1", `{"blocked":false,"api_key":"sentinel"}`, false},
		{"litellm", "deployment", "dep-1", `{"blocked":true,"b\u006cocked":false}`, false},
		{"litellm", "deployment", "https://fixture.invalid", `{"blocked":false}`, false},
		{"litellm", "deployment", "dep-sk-sentinel", `{"blocked":false}`, false},
		{"litellm", "deployment", "NAP_sentinel", `{"blocked":false}`, false},
		{"litellm", "deployment", "mg_live_sentinel", `{"blocked":false}`, false},
	} {
		_, _, err := CanonicalAdminOperation(PrepareAdminOperationInput{
			Kind: tc.kind, ResourceType: tc.typ, ResourceID: tc.id, BaselineDigest: digestOf("baseline"), Desired: json.RawMessage(tc.desired),
		})
		if (err == nil) != tc.valid {
			t.Errorf("typed intent case %d valid=%t, err=%v", i, tc.valid, err)
		}
	}
}
