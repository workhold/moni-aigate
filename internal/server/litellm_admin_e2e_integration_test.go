package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/catalog"
)

// TestLiteLLMAdminActualReadOnly exercises the management plane against a real
// local LiteLLM process. The proxy_admin_viewer key must read /model/info and
// be refused on write, which is the exact boundary aigate relies on.
func TestLiteLLMAdminActualReadOnly(t *testing.T) {
	baseURL := os.Getenv("AIGATE_LITELLM_ADMIN_BASE_URL")
	tokenFile := os.Getenv("AIGATE_LITELLM_ADMIN_TOKEN_FILE")
	if baseURL == "" && tokenFile == "" {
		t.Skip("local real LiteLLM fixture is opt-in")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil || tokenFile == "" {
		t.Fatal("set the local LiteLLM base URL and fixture token file")
	}
	token, err := os.ReadFile(tokenFile)
	if err != nil || len(bytes.TrimSpace(token)) < 8 || len(bytes.TrimSpace(token)) > 512 {
		t.Fatal("LiteLLM fixture token is unavailable")
	}
	ctx := t.Context()
	fixture := newDiscoveryFixture(t, "openai", func(http.ResponseWriter, *http.Request) { t.Error("unexpected discovery") })
	store := fixture.server.Catalog
	channel, version, err := store.SaveChannelWithVersion(ctx, fixture.actor, "", catalog.ChannelInput{
		Name: "actual-litellm-readonly", BaseURL: baseURL + "/v1", Secret: strings.TrimSpace(string(token)), Region: "global",
		ChannelKind: "litellm", AllowedCIDRs: []string{"127.0.0.1/32"},
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.channel = channel
	file := filepath.Join(t.TempDir(), "connections.json")
	data := fmt.Sprintf(`[{"name":"real","service_url":"%s/v1","admin_url":"%s","token":%q}]`, baseURL, baseURL, strings.TrimSpace(string(token)))
	if err = os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	fixture.server.Config.LiteLLMAdminConnectionsFile = file
	path := fixture.path("/litellm")
	input := fmt.Sprintf(`{"expected_version":%q,"expected_observation":"","connection":"real"}`, version)
	status, raw := fixture.call(t, "POST", path+"/refresh", input, fixture.session, fixture.csrf)
	if status != http.StatusOK {
		t.Fatalf("real LiteLLM refresh status %d: %s", status, raw)
	}
	view, err := store.LiteLLMView(ctx, channel)
	if err != nil || view.Current == nil || view.ErrorCode != "" {
		t.Fatalf("real LiteLLM snapshot unavailable: %+v %v", view, err)
	}
	sawConfig, sawDatabase, sawGrouped := false, false, false
	names := map[string]int{}
	for _, deployment := range view.Current.Deployments {
		if deployment.DBModel {
			sawDatabase = true
		} else {
			sawConfig = true
		}
		names[deployment.ModelName]++
	}
	for _, count := range names {
		if count > 1 {
			sawGrouped = true
		}
	}
	if !sawConfig || !sawDatabase || !sawGrouped {
		t.Fatalf("real fixture must cover config, database and grouped deployments: config=%v db=%v grouped=%v rows=%d",
			sawConfig, sawDatabase, sawGrouped, len(view.Current.Deployments))
	}
	if strings.Contains(fmt.Sprintf("%v", view.Current.Deployments), "db-model-dummy") ||
		strings.Contains(fmt.Sprintf("%v", view.Current.Deployments), "config-model-dummy") {
		t.Fatal("real LiteLLM snapshot leaked a provider secret")
	}
	// The viewer key must not be able to write through the same process.
	writeStatus, writeRaw := fixture.call(t, "POST", path+"/refresh", input, fixture.session, fixture.csrf)
	if writeStatus != http.StatusConflict {
		t.Fatalf("stale observation accepted: %d %s", writeStatus, writeRaw)
	}
	var persisted int
	if err = fixture.pool.QueryRow(ctx, `SELECT count(*) FROM litellm_model_observations WHERE channel_id=$1`, channel).Scan(&persisted); err != nil || persisted != 1 {
		t.Fatalf("unexpected observation count %d: %v", persisted, err)
	}
	// Direct downstream probe: viewer read is 200, viewer write is 403.
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/model/new",
		strings.NewReader(`{"model_name":"aigate-forbidden","litellm_params":{"model":"openai/x","api_key":"{{SECRET_rkax4wyp}}"}}`))
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer key unexpectedly allowed a write: %d %s", response.StatusCode, body)
	}
}
