package provider

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const zqTestChannel = "d87b13e3-6e36-4f8e-8463-939b731a74ad"
const zqFinal = `{"prompt_tokens":265,"total_tokens":301,"completion_tokens":36,"prompt_tokens_details":{"cached_tokens":128,"created_cache_tokens":128,"multimodal_tokens":null},"completion_tokens_details":{"reasoning_tokens":14}}`

func TestZQDirectUsageViaHTTP(t *testing.T) {
	for _, tt := range []struct {
		name, kind, channel, model string
		enabled, ok                bool
	}{
		{"direct", "direct", zqTestChannel, "deepseek-flash", true, true},
		{"default", "direct", zqTestChannel, "deepseek-flash", false, false},
		{"other_channel", "direct", "another", "deepseek-flash", true, false},
		{"other_model", "direct", zqTestChannel, "other", true, false},
		{"unknown_kind", "", zqTestChannel, "deepseek-flash", true, false},
		{"gateway", "new_api", zqTestChannel, "deepseek-flash", true, false},
	} {
		for _, stream := range []bool{false, true} {
			name := "json"
			if stream {
				name = "sse"
			}
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				p := fixtureProfile()
				if tt.enabled {
					p.ChatUsageContract = ChatUsageZQFlashV1
					p.ChatUsageChannelID = zqTestChannel
				}
				body := `{"model":"public-model","messages":[{"role":"user","content":"hello"}]`
				if stream {
					body += `,"stream":true,"stream_options":{"include_usage":true}`
				}
				req, err := ParseChat([]byte(body+"}"), p)
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						data := sse(`{"choices":[],"usage":`+zqFinal+`}`, "\n")
						io.WriteString(w, sse(contentJSON, "\n")+sse(finishJSON, "\n")+data+data+sse("[DONE]", "\n"))
					} else {
						w.Header().Set("Content-Type", "application/json")
						io.WriteString(w, `{"id":"x","model":"upstream","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":`+zqFinal+`}`)
					}
				}))
				defer srv.Close()
				ep := fixtureEndpoint(t, srv.URL)
				ep.Model = tt.model
				ep.ChannelKind = tt.kind
				ep.ChannelID = tt.channel
				ctx, cancel := testContext(t)
				defer cancel()
				r, err := NewClient(ClientOptions{}).Do(ctx, ep, req)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				if stream {
					for {
						_, err = r.ReadEvent()
						if errors.Is(err, io.EOF) {
							break
						}
						if err != nil {
							t.Fatal(err)
						}
					}
				} else if _, err = r.DecodeJSON(); err != nil {
					t.Fatal(err)
				}
				u := r.Usage
				if !tt.ok {
					if u.Status != UsageConflicting {
						t.Fatalf("unexpected opt-in: %+v", u)
					}
					return
				}
				if u.Status != UsageConfirmed || u.InputTokens != 265 || u.OutputTokens != 36 || u.CachedTokens != 128 || u.ReasoningTokens != 14 || u.TotalTokens != 301 {
					t.Fatalf("wrong totals: %+v", u)
				}
				b, err := UsageJSON(u)
				if err != nil || strings.Contains(string(b), "created_cache") || strings.Contains(string(b), "multimodal") {
					t.Fatal("unexpected detail exposure")
				}
			})
		}
	}
}

func TestZQDirectUsageContractBounds(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		valid          bool
	}{
		{"valid", "128", "128", true}, {"zero_mm", "null", "0", true}, {"unknown_mm", "null", "1", false},
		{"object", "null", "{}", false}, {"list", "null", "[]", false}, {"null_created", "created_cache_tokens\":128", "created_cache_tokens\":null", false},
		{"cache_overlap", "created_cache_tokens\":128", "created_cache_tokens\":138", false},
		{"negative", "created_cache_tokens\":128", "created_cache_tokens\":-1", false},
		{"fraction", "created_cache_tokens\":128", "created_cache_tokens\":128.0", false},
		{"negative_cache", "cached_tokens\":128", "cached_tokens\":-1", false},
		{"no_cache", "\"cached_tokens\":128,", "", false}, {"extra", "null", "null,\"audio_tokens\":1", false},
		{"duplicate", "null", "null,\"multimodal_tokens\":null", false}, {"total", "301", "302", false},
		{"overflow", "created_cache_tokens\":128", "created_cache_tokens\":9223372036854775807", false},
		{"top_level", "\"total_tokens\":301", "\"total_tokens\":301,\"multimodal_tokens\":null", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := usageTracker{zqFlash: true}
			tr.observe([]byte(strings.Replace(zqFinal, tc.from, tc.to, 1)))
			if !tc.valid {
				tr.observe([]byte(zqFinal))
			}
			want := UsageConflicting
			if tc.valid {
				want = UsageConfirmed
			}
			if got := tr.finalize(); got.Status != want {
				t.Fatalf("%+v want %s", got, want)
			}
		})
	}
	tr := usageTracker{zqFlash: true}
	tr.observe([]byte(zqFinal))
	tr.observe([]byte(strings.Replace(zqFinal, `"created_cache_tokens":128`, `"created_cache_tokens":127`, 1)))
	if u := tr.finalize(); u.Status != UsageConflicting {
		t.Fatal("conflicting repeated usage accepted")
	}
}

func TestZQDirectProfileOptIn(t *testing.T) {
	p := fixtureProfile()
	original, _ := json.Marshal(p)
	if strings.Contains(string(original), "chat_usage") {
		t.Fatal("changed old profile")
	}
	p.ChatUsageContract = ChatUsageZQFlashV1
	p.ChatUsageChannelID = zqTestChannel
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Profile){
		func(v *Profile) { v.ChatUsageContract = "" }, func(v *Profile) { v.ChatUsageContract = "other" },
		func(v *Profile) { v.ChatUsageChannelID = "bad" }, func(v *Profile) { v.ChatUsageChannelID = "" },
		func(v *Profile) { v.Protocol = ProtocolMessages }, func(v *Profile) { v.UsageSemantics = "cumulative" },
	} {
		q := p
		change(&q)
		if q.Validate() == nil {
			t.Fatal("accepted invalid opt-in")
		}
	}
}

func TestZQStreamingProgress(t *testing.T) {
	const start = `{"prompt_tokens":34,"total_tokens":34,"completion_tokens":0,"prompt_tokens_details":{"cached_tokens":0,"created_cache_tokens":0,"multimodal_tokens":null},"completion_tokens_details":{"reasoning_tokens":0}}`
	const progress = `{"prompt_tokens":34,"total_tokens":38,"completion_tokens":4,"completion_tokens_details":{"reasoning_tokens":4}}`
	const end = `{"prompt_tokens":34,"total_tokens":43,"completion_tokens":9,"prompt_tokens_details":{"cached_tokens":0,"created_cache_tokens":0},"completion_tokens_details":{"reasoning_tokens":6}}`
	chunk := func(u string) string { return sse(strings.TrimSuffix(contentJSON, "}")+`,"usage":`+u+"}", "\n") }
	final := func(u string) string { return sse(`{"choices":[],"usage":`+u+`}`, "\n") }
	finish := sse(finishJSON, "\n")
	for _, tt := range []struct {
		name, wire string
		confirmed  bool
	}{
		{"progress", chunk(start) + chunk(progress) + finish + final(end) + final(end), true},
		{"missing_end", chunk(start) + chunk(progress) + finish, false},
		{"out_of_order", chunk(progress) + chunk(start) + finish + final(end), false},
		{"input_changed", chunk(progress) + finish + final(strings.NewReplacer(":34", ":35", ":43", ":44").Replace(end)), false},
		{"cache_changed", chunk(start) + finish + final(strings.Replace(end, `"cached_tokens":0`, `"cached_tokens":1`, 1)), false},
		{"cache_lost", chunk(start) + finish + final(progress), false},
		{"early", chunk(start) + final(end) + finish, false},
		{"conflict", chunk(strings.Replace(start, "null", "1", 1)) + finish + final(end), false},
		{"terminal_conflict", chunk(progress) + finish + final(end) + final(progress), false},
		{"progress_only_null", chunk(start) + finish + final("null"), false},
		{"incomplete", chunk(`{"prompt_tokens":34}`) + finish + final(end), false},
		{"progress_after_final", chunk(start) + finish + final(end) + sse(strings.TrimSuffix(finishJSON, "}")+`,"usage":`+end+"}", "\n"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := fixtureProfile()
			p.ChatUsageContract = ChatUsageZQFlashV1
			p.ChatUsageChannelID = zqTestChannel
			req, err := ParseChat([]byte(`{"model":"public-model","messages":[{"role":"user","content":"hello"}],"stream":true,"stream_options":{"include_usage":true}}`), p)
			if err != nil {
				t.Fatal(err)
			}
			srv := serveStream(t, tt.wire+sse("[DONE]", "\n"), false)
			defer srv.Close()
			ep := fixtureEndpoint(t, srv.URL)
			ep.Model, ep.ChannelKind, ep.ChannelID = "deepseek-flash", "direct", zqTestChannel
			ctx, cancel := testContext(t)
			defer cancel()
			r, err := NewClient(ClientOptions{}).Do(ctx, ep, req)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			for {
				ev, err := r.ReadEvent()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if ev.Kind != "done" && ev.Usage.Status == UsageConfirmed {
					t.Fatal("premature final usage")
				}
			}
			if (r.Usage.Status == UsageConfirmed) != tt.confirmed || (tt.confirmed && (r.Usage.InputTokens != 34 || r.Usage.OutputTokens != 9 || r.Usage.ReasoningTokens != 6)) {
				t.Fatalf("usage: %+v", r.Usage)
			}
		})
	}
}
