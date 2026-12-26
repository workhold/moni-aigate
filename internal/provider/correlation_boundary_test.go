package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownstreamCorrelationExcludesCredentialEcho(t *testing.T) {
	const key = "caseBoundaryMarker917"
	for _, tc := range []struct {
		name            string
		ids             []string
		alternate, want string
	}{
		{"request", []string{"req.92:a-b_c"}, "", "req.92:a-b_c"},
		{"oneapi", nil, "20261226_a", "20261226_a"},
		{"echo", []string{key}, "", ""},
		{"embedded", []string{"req-" + key}, "", ""},
		{"alternate_echo", nil, key, ""},
		{"credential_shape", []string{"sk-unrelatedExample234567"}, "", ""},
		{"ambiguous", []string{"req-1", "req-2"}, "", ""},
		{"safe_alternate", []string{key}, "req-3", "req-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for _, id := range tc.ids {
					w.Header().Add("X-Request-Id", id)
				}
				if tc.alternate != "" {
					w.Header().Set("X-Oneapi-Request-Id", tc.alternate)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()
			ctx, cancel := testContext(t)
			defer cancel()
			endpoint := fixtureEndpoint(t, upstream.URL)
			endpoint.APIKey = key
			response, err := NewClient(ClientOptions{}).Do(ctx, endpoint, nativeRequest(t, ProtocolResponses, false))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Close()
			if response.DownstreamRequestID != tc.want {
				t.Error("incorrect correlation projection")
			}
		})
	}
}
