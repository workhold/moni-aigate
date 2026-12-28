package provider

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	zqFixtureKey   = "fixture-key"
	zqFixtureID    = "entry-4828"
	zqFixtureOther = `{"input_price":2000,"output_price":8000,"cache_read_price":40,"cache_write_price":2000,"is_peak":true,"peak_pricing":true,"cache_read_tokens":0,"cache_write_tokens":34,"reasoning_tokens":19,"total_tokens":56}`
	zqFixtureRow   = `{"type":2,"request_id":"entry-4828","model_name":"deepseek-flash","quota":1,"prompt_tokens":34,"completion_tokens":22,"cache_read_tokens":0,"cache_write_tokens":34,"reasoning_tokens":19,"created_at":1798439003,"discard":"private"}`
	zqFixtureCard  = `{"model_name":"deepseek-flash","input_price":1000,"output_price":4000,"cache_read_price":20,"cache_write_price":1000,"peak_input_price":2000,"peak_output_price":8000,"peak_cache_read_price":40,"peak_cache_write_price":2000,"peak_enabled":true,"peak_timezone":"beijing","peak_windows":"12345@09:00-12:00,12345@14:00-18:00"}`
)

func zqFixtureEnvelope(rows string) string { return `{"success":true,"data":[` + rows + `]}` }
func zqFixtureWithOther(other string) string {
	return fmt.Sprintf(`%s,"other":%q}`, zqFixtureRow[:len(zqFixtureRow)-1], other)
}
func zqFixtureEndpoint(t *testing.T, rawURL string) Endpoint {
	ep := fixtureEndpoint(t, rawURL+"/v1")
	ep.ChannelKind, ep.Model, ep.APIKey = "direct", "deepseek-flash", zqFixtureKey
	return ep
}
func TestZQStatementUsesTwoScopedReadsAndProjectsOnlyMatchedDebit(t *testing.T) {
	var n atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != "GET" || r.ContentLength != 0 {
			t.Error("unexpected request method or body")
		}
		switch n.Add(1) {
		case 1:
			if r.RequestURI != "/api/pricing" || len(r.Header.Values("Authorization")) > 0 {
				t.Error("price request must be public")
			}
			fmt.Fprint(w, zqFixtureEnvelope(zqFixtureCard))
		case 2:
			if r.RequestURI != "/api/log/token" || r.Header.Get("Authorization") != "Bearer "+zqFixtureKey {
				t.Error("wrong log request scope")
			}
			fmt.Fprint(w, zqFixtureEnvelope(`{"request_id":"other"},`+zqFixtureWithOther(zqFixtureOther)))
		default:
			t.Error("unexpected additional provider call")
		}
	}))
	defer server.Close()
	got, err := NewClient(ClientOptions{}).ReadZQStatement(t.Context(), zqFixtureEndpoint(t, server.URL), zqFixtureID)
	yes := true
	want := ZQStatement{Quota: 1, Prompt: 34, Completion: 22, CacheWrite: 34, Reasoning: 19, CreatedAt: 1798439003, Peak: &yes, PeakPricing: &yes,
		Rates: &ZQRates{2000, 8000, 40, 2000},
		Card:  &ZQCard{Normal: ZQRates{1000, 4000, 20, 1000}, Peak: ZQRates{2000, 8000, 40, 2000}, Enabled: true, Timezone: "beijing", Windows: "12345@09:00-12:00,12345@14:00-18:00"}}
	if err != nil || n.Load() != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("calls=%d got %+v, want projected debit, err=%v", n.Load(), got, err)
	}
}

func zqReadFixture(t *testing.T, pricing, logs string) (ZQStatement, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/pricing":
			if pricing == "" {
				http.Error(w, "private", 503)
				return
			}
			fmt.Fprint(w, pricing)
		case "/api/log/token":
			fmt.Fprint(w, logs)
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	return NewClient(ClientOptions{}).ReadZQStatement(t.Context(), zqFixtureEndpoint(t, server.URL), zqFixtureID)
}

func TestZQStatementKeepsDebitWhenPricingIsUnknown(t *testing.T) {
	for _, tc := range []struct{ name, pricing, row string }{
		{"no price", "", zqFixtureRow},
		{"bad card", zqFixtureEnvelope(strings.Replace(zqFixtureCard, "beijing", "private", 1)), zqFixtureWithOther(strings.Replace(zqFixtureOther, "2000", "1.5", 1))},
		{"duplicate card", zqFixtureEnvelope(zqFixtureCard + "," + zqFixtureCard), zqFixtureWithOther("{}")},
		{"disabled response", `{"success":false,"data":[` + zqFixtureCard + `]}`, zqFixtureWithOther("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := zqReadFixture(t, tc.pricing, zqFixtureEnvelope(tc.row))
			if err != nil || got.Quota != 1 || got.Card != nil || got.Rates != nil {
				t.Fatalf("unexpected debit or pricing: %+v (%v)", got, err)
			}
		})
	}
}

func TestZQStatementRequiresExactSingleDebitAndValidCounts(t *testing.T) {
	row := func(from, to string) string { return strings.Replace(zqFixtureRow, from, to, 1) }
	other := func(from, to string) string { return zqFixtureWithOther(strings.Replace(zqFixtureOther, from, to, 1)) }
	for name, body := range map[string]string{
		"missing":                  "",
		"absent":                   row(zqFixtureID, "irrelevant"),
		"duplicate":                zqFixtureRow + "," + zqFixtureRow,
		"cross model duplicate":    zqFixtureRow + "," + row("deepseek-flash", "other"),
		"cross model":              row("deepseek-flash", "other"),
		"wrong type":               row(`"type":2`, `"type":1`),
		"bad type duplicate":       zqFixtureRow + "," + row(`"type":2`, `"type":1`),
		"duplicate key":            row(`"quota":1`, `"quota":1,"quota":1`),
		"negative":                 row(`"quota":1`, `"quota":-1`),
		"fractional":               row(`"quota":1`, `"quota":1.2`),
		"string":                   row(`"quota":1`, `"quota":"1"`),
		"overflow":                 row(`"quota":1`, `"quota":9223372036854775808`),
		"bad unix time":            row("1798439003", "0"),
		"cache overlap":            row(`"cache_read_tokens":0`, `"cache_read_tokens":1`),
		"missing cache":            row(`"cache_read_tokens":0,`, ""),
		"excess reasoning":         row(`"reasoning_tokens":19`, `"reasoning_tokens":23`),
		"total overflow":           row(`"completion_tokens":22`, `"completion_tokens":9223372036854775807`),
		"other malformed":          zqFixtureWithOther("{"),
		"other repeated key":       other(`"input_price":2000`, `"input_price":2000,"input_price":2000`),
		"other cache mismatch":     other(`"cache_read_tokens":0`, `"cache_read_tokens":1`),
		"other reasoning mismatch": other(`"reasoning_tokens":19`, `"reasoning_tokens":20`),
		"other total mismatch":     other(`"total_tokens":56`, `"total_tokens":55`),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := zqReadFixture(t, "", zqFixtureEnvelope(body))
			if err != ErrZQStatementUnavailable || got != (ZQStatement{}) {
				t.Fatal("unsafe or ambiguous debit accepted, or error not sanitized")
			}
		})
	}
}

func TestZQStatementBoundsLogWindowAndPreservesIntegerPrecision(t *testing.T) {
	row := strings.Replace(zqFixtureRow, `"quota":1`, `"quota":9007199254740993`, 1)
	unrelated := `{"request_id":"another"},`
	body := zqFixtureEnvelope(strings.Repeat(unrelated, 999) + row)
	got, err := zqReadFixture(t, "", body)
	if err != nil || got.Quota != 9007199254740993 {
		t.Fatal("integer debit at window limit lost")
	}
	for _, bad := range []string{zqFixtureEnvelope(strings.Repeat(unrelated, 1000) + row), body + strings.Repeat(" ", 4<<20), strings.Replace(body, `"success":true`, `"success":false`, 1), body + "{}"} {
		if got, err := zqReadFixture(t, "", bad); err != ErrZQStatementUnavailable || got != (ZQStatement{}) {
			t.Fatal("over-limit or invalid response accepted")
		}
	}
}

func TestZQStatementRejectsInvalidScopesBeforeIO(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	resolver := &fixtureResolver{answers: [][]net.IPAddr{resolveTo("127.0.0.1")}}
	client := NewClient(ClientOptions{Resolver: resolver})
	invalid := func(ep Endpoint, id string) {
		t.Helper()
		if got, err := client.ReadZQStatement(t.Context(), ep, id); err != ErrZQStatementUnavailable || got != (ZQStatement{}) || requests.Load() != 0 || resolver.calls != 0 {
			t.Fatal("unsafe scope reached transport or returned unsanitized result")
		}
	}
	ep := zqFixtureEndpoint(t, server.URL)
	for _, id := range []string{"", "missing", "unknown", "a/b", zqFixtureKey, strings.Repeat("x", 129)} {
		invalid(ep, id)
	}
	for _, path := range []string{"/", "/api", "/%761", "/bad/../v1", "/v1?", "/v1?x=1", "/v1#anchor", "/v1/chat/completions"} {
		mod := ep
		mod.URL = server.URL + path
		invalid(mod, zqFixtureID)
	}
	for _, modify := range []func(*Endpoint){
		func(e *Endpoint) { e.ChannelKind = "new_api" },
		func(e *Endpoint) { e.Model = "other" },
		func(e *Endpoint) { e.APIKey = "" },
		func(e *Endpoint) { e.APIKey = "token\nprivate" },
		func(e *Endpoint) { e.Network.AllowedCIDRs = nil },
		func(e *Endpoint) { e.Network.AllowedPorts = nil },
		func(e *Endpoint) { e.Network.AllowHTTP = false },
		func(e *Endpoint) { e.URL = strings.Replace(e.URL, "127.0.0.1", "not-loopback.invalid", 1) },
		func(e *Endpoint) { e.URL = strings.Replace(e.URL, "127.0.0.1", "user@127.0.0.1", 1) },
	} {
		mod := ep
		modify(&mod)
		invalid(mod, zqFixtureID)
	}
}

func TestZQStatementHTTPSRevalidatesCredentialDestination(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.TLS.ServerName != "example.com" {
			t.Error("invalid TLS identity")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/pricing" {
			fmt.Fprint(w, zqFixtureEnvelope(zqFixtureCard))
			return
		}
		fmt.Fprint(w, zqFixtureEnvelope(zqFixtureRow))
	}))
	defer server.Close()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	ep := zqFixtureEndpoint(t, server.URL)
	ep.URL = strings.Replace(ep.URL, "127.0.0.1", "example.com", 1)
	resolver := &fixtureResolver{answers: [][]net.IPAddr{resolveTo("127.0.0.1"), resolveTo("127.0.0.1", "169.254.169.254"), resolveTo("127.0.0.1")}}
	client := NewClient(ClientOptions{RootCAs: pool, Resolver: resolver})
	if _, err := client.ReadZQStatement(t.Context(), ep, zqFixtureID); err != ErrZQStatementUnavailable || requests.Load() != 1 {
		t.Fatal("mixed DNS answer did not block the authenticated request")
	}
	if got, err := client.ReadZQStatement(t.Context(), ep, zqFixtureID); err != nil || got.Quota != 1 || requests.Load() != 3 {
		t.Fatal("trusted HTTPS statement rejected")
	}
}

func TestZQStatementNoRedirectOrRetry(t *testing.T) {
	var requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, target.URL+"/private", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	client := NewClient(ClientOptions{})
	ep := zqFixtureEndpoint(t, origin.URL)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.ReadZQStatement(ctx, ep, zqFixtureID); err != ErrZQStatementUnavailable || requests.Load() != 0 {
		t.Fatal("ignored cancellation")
	}
	if _, err := client.ReadZQStatement(t.Context(), ep, zqFixtureID); err != ErrZQStatementUnavailable || requests.Load() != 2 {
		t.Fatal("redirect accepted or request retried")
	}
}

func TestZQStatementRejectsIllTypedIDsAndWithholdsUnsafePriceFields(t *testing.T) {
	got, err := zqReadFixture(t, "", zqFixtureEnvelope(zqFixtureRow+`,{"request_id":1}`))
	if err != ErrZQStatementUnavailable || got != (ZQStatement{}) {
		t.Error("ill-typed identifier alongside match accepted")
	}
	for _, bad := range []string{"private", "12345@19:00-18:00", "12345@00:00-00:00", "12345@09:00-99:00"} {
		card := strings.Replace(zqFixtureCard, "12345@09:00-12:00", bad, 1)
		got, err = zqReadFixture(t, zqFixtureEnvelope(card), zqFixtureEnvelope(zqFixtureWithOther(`{"is_peak":"true","peak_pricing":1}`)))
		if err != nil || got.Card != nil || got.Peak != nil || got.PeakPricing != nil || got.Quota != 1 {
			t.Errorf("unsafe schedule or peak flags accepted: %q", bad)
		}
	}
}
