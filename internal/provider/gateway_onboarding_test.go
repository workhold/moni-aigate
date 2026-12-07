package provider

import (
	"fmt"
	"testing"
)

func TestGatewayOnboardingChatUsageCompletesOnlyRedundantTextSplit(t *testing.T) {
	for _, scenario := range []struct {
		name, details string
		onboarding    bool
		want          UsageStatus
	}{
		{"production_remains_strict", `"text_tokens":8,"reasoning_tokens":0`, false, UsageConflicting},
		{"redundant_text", `"text_tokens":8,"reasoning_tokens":0`, true, UsageConfirmed},
		{"nonzero_reasoning", `"text_tokens":6,"reasoning_tokens":2`, true, UsageConfirmed},
		{"missing_reasoning", `"text_tokens":8`, true, UsageConflicting},
		{"negative_text", `"text_tokens":-1,"reasoning_tokens":9`, true, UsageConflicting},
		{"null_text", `"text_tokens":null,"reasoning_tokens":8`, true, UsageConflicting},
		{"fractional_text", `"text_tokens":8.0,"reasoning_tokens":0`, true, UsageConflicting},
		{"wrong_partition", `"text_tokens":7,"reasoning_tokens":0`, true, UsageConflicting},
		{"negative_reasoning", `"text_tokens":8,"reasoning_tokens":-1`, true, UsageConflicting},
		{"other_charged_dimension", `"text_tokens":8,"reasoning_tokens":0,"audio_tokens":1`, true, UsageConflicting},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			raw := []byte(`{"model":"public-model","messages":[{"role":"user","content":"ping"}],"stream":true,"stream_options":{"include_usage":true}}`)
			parse := ParseChat
			if scenario.onboarding {
				parse = ParseGatewayOnboardingChat
			}
			request, err := parse(raw, fixtureProfile())
			if err != nil {
				t.Fatal(err)
			}
			usage := fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":4,"completion_tokens":8,"total_tokens":12,"completion_tokens_details":{%s}}}`, scenario.details)
			wire := sse(contentJSON, "\n") + sse(finishJSON, "\n") + sse(usage, "\n") + sse("[DONE]", "\n")
			upstream := serveStream(t, wire, false)
			defer upstream.Close()
			ctx, cancel := testContext(t)
			defer cancel()
			response, err := NewClient(ClientOptions{}).Do(ctx, fixtureEndpoint(t, upstream.URL), request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Close()
			for {
				event, err := response.ReadEvent()
				if err != nil {
					t.Fatal(err)
				}
				if event.Kind != "done" {
					continue
				}
				if event.Usage.Status != scenario.want ||
					(scenario.want == UsageConfirmed && (event.Usage.InputTokens != 4 || event.Usage.OutputTokens != 8 || event.Usage.TotalTokens != 12)) {
					t.Fatalf("usage=%+v want status=%s", event.Usage, scenario.want)
				}
				break
			}
		})
	}
}
