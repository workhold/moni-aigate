package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestConsoleSameOriginPolicy(t *testing.T) {
	s := &Server{assets: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}}}
	engine := s.Engine()
	for _, path := range []string{"/platform/channels", "/api/platform/admin-operations"} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if path == "/platform/channels" && w.Code != 200 {
			t.Fatalf("missing console document: %d", w.Code)
		}
		if strings.HasPrefix(path, "/api/") && w.Header().Get("Cache-Control") != "no-store" {
			t.Error("cacheable API")
		}
		if w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Error("missing referrer protection")
		}
		directives := map[string]string{}
		for _, d := range strings.Split(w.Header().Get("Content-Security-Policy"), ";") {
			key, value, ok := strings.Cut(strings.TrimSpace(d), " ")
			if ok {
				directives[key] = value
			}
		}
		for _, k := range []string{"connect-src", "form-action", "base-uri", "default-src", "script-src"} {
			if directives[k] != "'self'" {
				t.Errorf("%s: %s not restricted to same origin", path, k)
			}
		}
		for _, k := range []string{"frame-src", "frame-ancestors", "object-src"} {
			if directives[k] != "'none'" {
				t.Errorf("%s: %s allows embedding", path, k)
			}
		}
	}
}

// A service credential reflected by the upstream must not become a permanent
// identifier, even when the inference itself succeeded and is exportable.
func TestChannelCredentialEchoExcludedFromEvidenceAndExport(t *testing.T) {
	success := gatewaySuccess(t)
	fixture := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Oneapi-Request-Id", strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		success(w, r)
	}}, nil)
	resp := fixture.request(t, t.Context(), false, false)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inference HTTP %d", resp.StatusCode)
	}
	id := resp.Header.Get("X-Request-ID")
	// The two observations are appended independently. The adapter has
	// no safe correlation value, and finalization never infers one.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count, safe int
		if err := fixture.pool.QueryRow(t.Context(), `SELECT COUNT(*),COUNT(*) FILTER (WHERE
			(e.source_event_id=a.id||':execution' AND e.evidence->>'downstream_request_id'='missing') OR
			(e.source_event_id=a.id||':finalization' AND e.evidence->>'downstream_request_id'='unknown'))
			FROM execution_evidence e JOIN upstream_attempts a ON a.id=e.outer_attempt_id WHERE a.request_id=$1`, id).Scan(&count, &safe); err != nil {
			t.Fatal(err)
		}
		if safe != count {
			t.Fatal("unsafe correlation evidence")
		}
		if count == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing execution observations")
		}
		time.Sleep(20 * time.Millisecond)
	}
	session, _ := probeAdmin(t, fixture)
	now := time.Now().UTC()
	params := "?from=" + now.Add(-time.Hour).Format(time.RFC3339) + "&to=" + now.Add(time.Hour).Format(time.RFC3339)
	for _, path := range []string{"/api/platform/requests/" + id, "/api/platform/reports/operations.csv" + params} {
		w := authHTTP(t, fixture.server, http.MethodGet, path, session, "", "", nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), id) {
			t.Fatalf("missing original request on read, HTTP %d", w.Code)
		}
		for _, secret := range []string{"local-fixture-secret", fixture.token, session} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("credential leaked on request or export")
			}
		}
	}
}
