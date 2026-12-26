package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/moni-ai/moni-aigate/internal/strictjson"
)

// LiteLLMDeployment is the whitelisted projection of one /model/info entry.
// LiteLLM groups deployments by public model_name; the deployment itself
// carries the provider model, so both are kept.
type LiteLLMDeployment struct {
	ID                 string  `json:"id"`
	ModelName          string  `json:"model_name"`
	LitellmModel       string  `json:"litellm_model"`
	CustomLLMProvider  string  `json:"custom_llm_provider"`
	APIBase            string  `json:"api_base"`
	DBModel            bool    `json:"db_model"`
	InputCostPerToken  *string `json:"input_cost_per_token"`
	OutputCostPerToken *string `json:"output_cost_per_token"`
}

var (
	ErrLiteLLMAccess     = errors.New("LiteLLM model read denied")
	ErrLiteLLMIncomplete = errors.New("incomplete LiteLLM model list")
)

var liteLLMHostname = regexp.MustCompile(`^[a-z0-9_-]+([.][a-z0-9_-]+)*[.]?$`)

// LiteLLMOrigin projects a display-only HTTP(S) origin. Never retain the
// rest of a deployment URL, which may hold signed paths or credentials.
func LiteLLMOrigin(raw string, keys ...string) (string, bool) {
	if raw == "" {
		return "", true
	}
	// Inspect the raw host before lowercasing it, and the final origin too.
	for _, key := range keys {
		if key != "" && strings.Contains(raw, key) {
			return "", false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.Host == "" ||
		strings.HasSuffix(u.Host, ":") || strings.ContainsAny(raw, " \\") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() || addr.Zone() != "" {
			return "", false
		}
		host = "[" + addr.String() + "]"
	} else if !liteLLMHostname.MatchString(host) {
		return "", false
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return "", false
		}
		if !(u.Scheme == "http" && port == 80 || u.Scheme == "https" && port == 443) {
			host += ":" + strconv.FormatUint(port, 10)
		}
	}
	origin := u.Scheme + "://" + host
	if !SafeAdminText(origin, 512, keys...) {
		return "", false
	}
	return origin, true
}

// optionalLiteLLMCost keeps the exact decimal string. A pointer distinguishes
// "LiteLLM did not price this" from zero, which aigate must never conflate.
func optionalLiteLLMCost(value any) (*string, bool) {
	if value == nil {
		return nil, true
	}
	number, ok := value.(json.Number)
	if !ok {
		return nil, false
	}
	text := number.String()
	if _, err := strconv.ParseFloat(text, 64); err != nil || strings.ContainsAny(text, "nN") {
		return nil, false
	}
	return &text, true
}

func parseLiteLLMDeployment(raw map[string]any, token string) (LiteLLMDeployment, error) {
	var deployment LiteLLMDeployment
	params, paramsOK := raw["litellm_params"].(map[string]any)
	info, infoOK := raw["model_info"].(map[string]any)
	if !paramsOK || !infoOK {
		return deployment, ErrLiteLLMIncomplete
	}
	id, _ := info["id"].(string)
	modelName, _ := raw["model_name"].(string)
	litellmModel, _ := params["model"].(string)
	customProvider, _ := params["custom_llm_provider"].(string)
	rawBase, isString := params["api_base"].(string)
	if !SafeAdminText(id, 256, token) || !SafeAdminText(modelName, 256, token) || !SafeAdminText(litellmModel, 256, token) {
		return deployment, ErrLiteLLMIncomplete
	}
	if customProvider != "" && !SafeAdminText(customProvider, 64, token) {
		return deployment, ErrLiteLLMIncomplete
	}
	apiBase, valid := LiteLLMOrigin(rawBase, token)
	if params["api_base"] != nil && !isString || !valid {
		return deployment, ErrLiteLLMIncomplete
	}
	dbModel, dbModelOK := info["db_model"].(bool)
	if !dbModelOK {
		return deployment, ErrLiteLLMIncomplete
	}
	inputCost, inputOK := optionalLiteLLMCost(info["input_cost_per_token"])
	outputCost, outputOK := optionalLiteLLMCost(info["output_cost_per_token"])
	if !inputOK || !outputOK {
		return deployment, ErrLiteLLMIncomplete
	}
	deployment = LiteLLMDeployment{
		ID: id, ModelName: modelName, LitellmModel: litellmModel, CustomLLMProvider: customProvider,
		APIBase: apiBase, DBModel: dbModel, InputCostPerToken: inputCost, OutputCostPerToken: outputCost,
	}
	return deployment, nil
}

func (client *Client) ReadLiteLLMModels(ctx context.Context, endpoint Endpoint) ([]LiteLLMDeployment, error) {
	base, allow, err := validateEndpoint(endpoint)
	if err != nil || base.Path != "" || base.ForceQuery || endpoint.APIKey == "" || len(endpoint.APIKey) > 512 {
		return nil, ErrLiteLLMIncomplete
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var written atomic.Bool
	transport := client.transport(endpoint, base, allow, &written)
	defer transport.CloseIdleConnections()
	httpClient := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base.Path = "/model/info"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, ErrLiteLLMIncomplete
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+endpoint.APIKey)
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, errors.New("LiteLLM connection failed")
	}
	body, err := readDiscoveryPage(response, discoveryTotalBytes)
	_ = response.Body.Close()
	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusUnauthorized {
		return nil, ErrLiteLLMAccess
	}
	if err != nil {
		return nil, ErrLiteLLMIncomplete
	}
	value, err := strictjson.Parse(body, discoveryTotalBytes)
	if err != nil {
		return nil, ErrLiteLLMIncomplete
	}
	result, _ := value.(map[string]any)
	items, validItems := result["data"].([]any)
	if !validItems || len(items) > 500 {
		return nil, ErrLiteLLMIncomplete
	}
	deployments := []LiteLLMDeployment{}
	seen := map[string]bool{}
	for _, item := range items {
		raw, _ := item.(map[string]any)
		deployment, err := parseLiteLLMDeployment(raw, endpoint.APIKey)
		if err != nil || seen[deployment.ID] {
			return nil, ErrLiteLLMIncomplete
		}
		seen[deployment.ID] = true
		deployments = append(deployments, deployment)
	}
	slices.SortFunc(deployments, func(a, b LiteLLMDeployment) int {
		if a.ModelName != b.ModelName {
			return strings.Compare(a.ModelName, b.ModelName)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return deployments, nil
}
