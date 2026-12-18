package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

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

var liteLLMSecret = regexp.MustCompile(`(?i)(sk-|bearer\s)[a-z0-9_-]{8,}`)

func safeLiteLLMText(value string, limit int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl) && !liteLLMSecret.MatchString(value)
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

func parseLiteLLMDeployment(raw map[string]any) (LiteLLMDeployment, error) {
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
	apiBase, _ := params["api_base"].(string)
	if !safeLiteLLMText(id, 256) || !safeLiteLLMText(modelName, 256) || !safeLiteLLMText(litellmModel, 256) {
		return deployment, ErrLiteLLMIncomplete
	}
	if customProvider != "" && !safeLiteLLMText(customProvider, 64) {
		return deployment, ErrLiteLLMIncomplete
	}
	if apiBase != "" && (len(apiBase) > 512 || strings.ContainsFunc(apiBase, unicode.IsControl) || liteLLMSecret.MatchString(apiBase)) {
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
		deployment, err := parseLiteLLMDeployment(raw)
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
