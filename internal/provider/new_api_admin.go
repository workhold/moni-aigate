package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type NewAPIChannel struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Status   int               `json:"status"`
	Models   []string          `json:"models"`
	Mapping  map[string]string `json:"mapping"`
	Priority string            `json:"priority"`
	Weight   string            `json:"weight"`
}

var ErrNewAPIAccess = errors.New("New API channel read denied")
var ErrNewAPIIncomplete = errors.New("incomplete New API channel list")
var newAPISecret = regexp.MustCompile(`(?i)(nap_|sk-|mg_|bearer\s)[a-z0-9_-]{8,}`)

func safeNewAPIText(value string, limit int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl) && !newAPISecret.MatchString(value)
}

func newAPIInteger(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	integer, err := number.Int64()
	return integer, err == nil
}

func parseNewAPIChannel(raw map[string]any) (NewAPIChannel, error) {
	var channel NewAPIChannel
	id, validID := newAPIInteger(raw["id"])
	status, validStatus := newAPIInteger(raw["status"])
	name, _ := raw["name"].(string)
	models, validModels := raw["models"].(string)
	if !validID || id < 1 || !validStatus || status < 1 || status > 3 || !safeNewAPIText(name, 256) || !validModels {
		return channel, ErrNewAPIIncomplete
	}
	channel.ID = strconv.FormatInt(id, 10)
	channel.Name = name
	channel.Status = int(status)
	channel.Models = []string{}
	if models != "" {
		for _, model := range strings.Split(models, ",") {
			model = strings.TrimSpace(model)
			if !safeNewAPIText(model, 256) || len(channel.Models) >= discoveryMaxModels {
				return channel, ErrNewAPIIncomplete
			}
			channel.Models = append(channel.Models, model)
		}
		slices.Sort(channel.Models)
		channel.Models = slices.Compact(channel.Models)
	}
	channel.Mapping = map[string]string{}
	mapping, present := raw["model_mapping"]
	if !present {
		return channel, ErrNewAPIIncomplete
	}
	if mapping != nil && mapping != "" {
		encoded, _ := mapping.(string)
		value, err := strictjson.Parse([]byte(encoded), 128<<10)
		entries, ok := value.(map[string]any)
		if err != nil || !ok || len(entries) > discoveryMaxModels {
			return channel, ErrNewAPIIncomplete
		}
		for model, entry := range entries {
			mapped, _ := entry.(string)
			if !safeNewAPIText(model, 256) || !safeNewAPIText(mapped, 256) {
				return channel, ErrNewAPIIncomplete
			}
			channel.Mapping[model] = mapped
		}
	}
	for field, target := range map[string]*string{"priority": &channel.Priority, "weight": &channel.Weight} {
		value, exists := raw[field]
		if exists && value == nil {
			continue
		}
		integer, ok := newAPIInteger(value)
		if !ok || field == "weight" && integer < 0 {
			return channel, ErrNewAPIIncomplete
		}
		*target = strconv.FormatInt(integer, 10)
	}
	return channel, nil
}

const newAPIPageSize = 50

func newAPIPage(body []byte, page, expected int) ([]any, int, error) {
	value, err := strictjson.Parse(body, discoveryPageBytes)
	result, _ := value.(map[string]any)
	data, _ := result["data"].(map[string]any)
	items, validItems := data["items"].([]any)
	actual, _ := newAPIInteger(data["page"])
	size, _ := newAPIInteger(data["page_size"])
	total, validTotal := newAPIInteger(data["total"])
	if err != nil || result["success"] != true || !validItems || actual != int64(page) || size != newAPIPageSize ||
		!validTotal || total < 0 || total > discoveryMaxPages*newAPIPageSize || expected >= 0 && int(total) != expected ||
		len(items) != min(newAPIPageSize, int(total)-(page-1)*newAPIPageSize) {
		return nil, 0, ErrNewAPIIncomplete
	}
	return items, int(total), nil
}

func (client *Client) ReadNewAPIChannels(ctx context.Context, endpoint Endpoint) ([]NewAPIChannel, error) {
	base, allow, err := validateEndpoint(endpoint)
	if err != nil || base.Path != "" || base.ForceQuery || !strings.HasPrefix(endpoint.APIKey, "nap_") {
		return nil, ErrNewAPIIncomplete
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var written atomic.Bool
	transport := client.transport(endpoint, base, allow, &written)
	defer transport.CloseIdleConnections()
	httpClient := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base.Path = "/api/channel/"
	channels := []NewAPIChannel{}
	seen := map[string]bool{}
	remaining, total := discoveryTotalBytes, -1
	for page := 1; page <= discoveryMaxPages && remaining > 0; page++ {
		base.RawQuery = fmt.Sprintf("p=%d&page_size=%d", page, newAPIPageSize)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
		if err != nil {
			return nil, ErrNewAPIIncomplete
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("Authorization", "Bearer "+endpoint.APIKey)
		response, err := httpClient.Do(request)
		if err != nil {
			return nil, errors.New("New API connection failed")
		}
		body, err := readDiscoveryPage(response, remaining)
		_ = response.Body.Close()
		if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusUnauthorized {
			return nil, ErrNewAPIAccess
		}
		if err != nil {
			return nil, ErrNewAPIIncomplete
		}
		remaining -= len(body)
		items, count, err := newAPIPage(body, page, total)
		if err != nil {
			return nil, err
		}
		total = count
		for _, item := range items {
			raw, _ := item.(map[string]any)
			channel, err := parseNewAPIChannel(raw)
			if err != nil || seen[channel.ID] {
				return nil, ErrNewAPIIncomplete
			}
			seen[channel.ID] = true
			channels = append(channels, channel)
		}
		if len(channels) == total {
			return channels, nil
		}
	}
	return nil, ErrNewAPIIncomplete
}
