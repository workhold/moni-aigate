package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/moni-ai/moni-aigate/internal/strictjson"
)

var ErrZQStatementUnavailable = errors.New("ZQ statement unavailable")

// ZQStatement is the allowlisted debit for one attempt. An absent price or
// schedule conveys no information about the amount actually debited.
type ZQStatement struct {
	Quota, Prompt, Completion, CacheRead, CacheWrite, Reasoning, CreatedAt int64
	Peak, PeakPricing                                                      *bool
	Rates                                                                  *ZQRates
	Card                                                                   *ZQCard
}

// ZQRates are integer credits per million tokens.
type ZQRates struct{ Input, Output, Read, Write int64 }

type ZQCard struct {
	Normal, Peak      ZQRates
	Enabled           bool
	Timezone, Windows string
}

const (
	zqModel     = "deepseek-flash"
	zqPageLimit = 4 << 20
	zqLogWindow = 1000
)

// ReadZQStatement performs only two bounded reads on the execution origin. The
// downstream ID stays local. A missing catalogue never supplies a price or
// prevents an independently verifiable debit from being reported.
func (client *Client) ReadZQStatement(ctx context.Context, endpoint Endpoint, downstreamID string) (ZQStatement, error) {
	base, allow, err := validateEndpoint(endpoint)
	if err != nil || endpoint.ChannelKind != "direct" || endpoint.Model != zqModel ||
		(base.Path != "/v1" && base.Path != "/v1/") || base.RawPath != "" || base.ForceQuery || strings.Contains(endpoint.URL, "#") ||
		len(endpoint.APIKey) == 0 || len(endpoint.APIKey) > 4096 || strings.ContainsFunc(endpoint.APIKey, unicode.IsControl) || strings.ContainsFunc(endpoint.APIKey, unicode.IsSpace) ||
		downstreamID == "missing" || downstreamID == "unknown" || !downstreamRequestIDPattern.MatchString(downstreamID) || !SafeAdminText(downstreamID, 128, endpoint.APIKey) {
		return ZQStatement{}, ErrZQStatementUnavailable
	}
	if base.Scheme == "http" {
		ip, err := netip.ParseAddr(base.Hostname())
		if err != nil || !ip.IsLoopback() || !permittedIP(ip, allow) {
			return ZQStatement{}, ErrZQStatementUnavailable
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var written atomic.Bool
	transport := client.transport(endpoint, base, allow, &written)
	defer transport.CloseIdleConnections()
	httpClient := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	priceCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	priceRows := zqRows(priceCtx, &httpClient, *base, "/api/pricing", "")
	stop()
	card := zqPriceCard(priceRows)
	logs := zqRows(ctx, &httpClient, *base, "/api/log/token", endpoint.APIKey)
	if len(logs) > zqLogWindow {
		return ZQStatement{}, ErrZQStatementUnavailable
	}
	row := zqSingleRow(logs, "request_id", downstreamID)
	debit, ok := zqDebit(row)
	if !ok {
		return ZQStatement{}, ErrZQStatementUnavailable
	}
	debit.Card = card
	return debit, nil
}

// No URL, provider error, headers, raw body or unrelated consumption records
// are returned to the caller. In particular, never follow pagination links.
func zqRows(ctx context.Context, client *http.Client, base url.URL, path, token string) []any {
	base.Path = path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || res.StatusCode != http.StatusOK || res.ContentLength > zqPageLimit {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, zqPageLimit+1))
	if err != nil {
		return nil
	}
	raw, err := strictjson.Parse(body, zqPageLimit)
	envelope, _ := raw.(map[string]any)
	if err != nil || envelope["success"] != true {
		return nil
	}
	rows, _ := envelope["data"].([]any)
	return rows
}

// Establish uniqueness before checking type and model. A second entry with
// the same ID but a different model is ambiguous too.
func zqSingleRow(rows []any, field, expected string) map[string]any {
	var match map[string]any
	for _, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			return nil
		}
		id, ok := row[field].(string)
		if !ok {
			return nil
		}
		if id == expected {
			if match != nil {
				return nil
			}
			match = row
		}
	}
	return match
}

// Negative and non-integer values, strings and missing fields are never read
// as zero. Strict JSON decoding preserves integers above JS's safe range.
func zqInteger(value any) int64 {
	number, ok := value.(json.Number)
	if !ok {
		return -1
	}
	n, err := number.Int64()
	if err != nil || n < 0 {
		return -1
	}
	return n
}

func zqDebit(row map[string]any) (ZQStatement, bool) {
	if row["model_name"] != zqModel || zqInteger(row["type"]) != 2 {
		return ZQStatement{}, false
	}
	s := ZQStatement{
		Quota: zqInteger(row["quota"]), Prompt: zqInteger(row["prompt_tokens"]), Completion: zqInteger(row["completion_tokens"]),
		CacheRead: zqInteger(row["cache_read_tokens"]), CacheWrite: zqInteger(row["cache_write_tokens"]),
		Reasoning: zqInteger(row["reasoning_tokens"]), CreatedAt: zqInteger(row["created_at"]),
	}
	if min(s.Quota, s.Prompt, s.Completion, s.CacheRead, s.CacheWrite, s.Reasoning) < 0 || s.CreatedAt <= 0 || s.CreatedAt > 253402300799 ||
		s.CacheRead > s.Prompt || s.CacheWrite > s.Prompt-s.CacheRead || s.Reasoning > s.Completion || s.Prompt > math.MaxInt64-s.Completion {
		return ZQStatement{}, false
	}

	other := map[string]any{}
	if encoded, present := row["other"]; present && encoded != "" {
		str, ok := encoded.(string)
		if !ok {
			return ZQStatement{}, false
		}
		raw, err := strictjson.Parse([]byte(str), 64<<10)
		other, ok = raw.(map[string]any)
		if err != nil || !ok {
			return ZQStatement{}, false
		}
	}
	for key, want := range map[string]int64{
		"prompt_tokens": s.Prompt, "completion_tokens": s.Completion,
		"cache_read_tokens": s.CacheRead, "cache_write_tokens": s.CacheWrite,
		"reasoning_tokens": s.Reasoning, "total_tokens": s.Prompt + s.Completion,
	} {
		if v, present := other[key]; present && zqInteger(v) != want {
			return ZQStatement{}, false
		}
	}
	if total, present := row["total_tokens"]; present && zqInteger(total) != s.Prompt+s.Completion {
		return ZQStatement{}, false
	}
	s.Rates = zqRates(other, "")
	if v, ok := other["is_peak"].(bool); ok {
		s.Peak = &v
	}
	if v, ok := other["peak_pricing"].(bool); ok {
		s.PeakPricing = &v
	}
	return s, true
}

func zqRates(values map[string]any, prefix string) *ZQRates {
	rates := ZQRates{Input: zqInteger(values[prefix+"input_price"]), Output: zqInteger(values[prefix+"output_price"]),
		Read: zqInteger(values[prefix+"cache_read_price"]), Write: zqInteger(values[prefix+"cache_write_price"])}
	if min(rates.Input, rates.Output, rates.Read, rates.Write) < 0 {
		return nil
	}
	return &rates
}

var zqWindow = regexp.MustCompile(`^[1-7]{1,7}@([01][0-9]|2[0-3]):[0-5][0-9]-([01][0-9]|2[0-3]):[0-5][0-9]$`)

func zqPriceCard(rows []any) *ZQCard {
	row := zqSingleRow(rows, "model_name", zqModel)
	normal, peak := zqRates(row, ""), zqRates(row, "peak_")
	enabled, ok := row["peak_enabled"].(bool)
	windows, _ := row["peak_windows"].(string)
	if normal == nil || peak == nil || !ok || row["peak_timezone"] != "beijing" || len(windows) > 256 {
		return nil
	}
	for _, window := range strings.Split(windows, ",") {
		if !zqWindow.MatchString(window) {
			return nil
		}
		_, interval, _ := strings.Cut(window, "@")
		start, end, _ := strings.Cut(interval, "-")
		if start >= end {
			return nil
		}
	}
	return &ZQCard{Normal: *normal, Peak: *peak, Enabled: enabled, Timezone: "beijing", Windows: windows}
}
