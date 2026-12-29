package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/moni-ai/moni-aigate/internal/strictjson"
)

// Sub2APIAdminField is a normalized, non-sensitive account/group/proxy field.
// The adapter deliberately drops credentials and the arbitrary extra object.
type Sub2APIAdminField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Sub2APIAdminResource struct {
	Type   string              `json:"type"`
	ID     string              `json:"id"`
	Name   string              `json:"name"`
	Fields []Sub2APIAdminField `json:"fields"`
	Models []string            `json:"models"`
}

type Sub2APIAdminSnapshot struct {
	Resources []Sub2APIAdminResource `json:"resources"`
}

var (
	ErrSub2APIAccess     = errors.New("Sub2API admin read denied")
	ErrSub2APIIncomplete = errors.New("incomplete Sub2API admin snapshot")
)

var sub2APIScopedAdminKey = regexp.MustCompile(`^adm_sc_[0-9a-f]{24}_[0-9a-f]{64}$`)

const (
	sub2APIPageSize = 100
	sub2APIMaxItems = 1000
)

func sub2APIText(value any, max int, token string) (string, bool) {
	text, ok := value.(string)
	if !ok || !SafeAdminText(text, max, token) {
		return "", false
	}
	return text, true
}

func sub2APIID(value any, token string) (string, bool) {
	switch value := value.(type) {
	case json.Number:
		n, err := value.Int64()
		if err != nil || n < 1 {
			return "", false
		}
		return strconv.FormatInt(n, 10), true
	default:
		return "", false
	}
}

func sub2APINumber(value any) (string, bool) {
	number, ok := value.(json.Number)
	if !ok || len(number) > 64 {
		return "", false
	}
	if _, err := strconv.ParseFloat(number.String(), 64); err != nil {
		return "", false
	}
	return number.String(), true
}

func sub2APIBool(value any) (string, bool) {
	boolean, ok := value.(bool)
	if !ok {
		return "", false
	}
	return strconv.FormatBool(boolean), true
}

func sub2APIField(fields *[]Sub2APIAdminField, name string, value any, parser func(any) (string, bool), required bool) bool {
	text, ok := parser(value)
	if !ok {
		return false
	}
	*fields = append(*fields, Sub2APIAdminField{Name: name, Value: text})
	return true
}

func sub2APIStatusFields(raw map[string]any, token string, kind string) ([]Sub2APIAdminField, bool) {
	fields := []Sub2APIAdminField{}
	for _, spec := range []struct {
		name     string
		key      string
		parser   func(any) (string, bool)
		required bool
	}{
		{"platform", "platform", func(v any) (string, bool) { return sub2APIText(v, 64, token) }, kind != "proxy"},
		{"status", "status", func(v any) (string, bool) { return sub2APIText(v, 64, token) }, true},
	} {
		if !sub2APIField(&fields, spec.name, raw[spec.key], spec.parser, spec.required) {
			return nil, false
		}
	}
	return fields, true
}

func parseSub2APIAccount(raw map[string]any, token string) (Sub2APIAdminResource, error) {
	id, ok := sub2APIID(raw["id"], token)
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	name, ok := sub2APIText(raw["name"], 256, token)
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	fields, ok := sub2APIStatusFields(raw, token, "account")
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	for _, spec := range []struct {
		name  string
		key   string
		parse func(any) (string, bool)
	}{
		{"account_type", "type", func(v any) (string, bool) { return sub2APIText(v, 64, token) }},
		{"schedulable", "schedulable", sub2APIBool},
		{"priority", "priority", sub2APINumber},
		{"proxy_id", "proxy_id", func(v any) (string, bool) { return sub2APIID(v, token) }},
	} {
		if value, exists := raw[spec.key]; exists && value != nil {
			if !sub2APIField(&fields, spec.name, value, spec.parse, false) {
				return Sub2APIAdminResource{}, ErrSub2APIIncomplete
			}
		}
	}
	fields = append(fields,
		Sub2APIAdminField{Name: "oauth_status", Value: "not_readable"},
		Sub2APIAdminField{Name: "session_status", Value: "not_readable"},
	)
	return Sub2APIAdminResource{Type: "account", ID: id, Name: name, Fields: fields, Models: []string{}}, nil
}

func parseSub2APIGroup(raw map[string]any, token string) (Sub2APIAdminResource, error) {
	id, ok := sub2APIID(raw["id"], token)
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	name, ok := sub2APIText(raw["name"], 256, token)
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	fields, ok := sub2APIStatusFields(raw, token, "group")
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	models := []string{}
	if allowlist, exists := raw["model_allowlist"]; exists && allowlist != nil {
		object, valid := allowlist.(map[string]any)
		if !valid {
			return Sub2APIAdminResource{}, ErrSub2APIIncomplete
		}
		if enabled, present := object["enabled"]; present {
			if !sub2APIField(&fields, "model_allowlist_enabled", enabled, sub2APIBool, true) {
				return Sub2APIAdminResource{}, ErrSub2APIIncomplete
			}
		}
		if entries, present := object["models"]; present && entries != nil {
			list, valid := entries.([]any)
			if !valid || len(list) > sub2APIMaxItems {
				return Sub2APIAdminResource{}, ErrSub2APIIncomplete
			}
			for _, entry := range list {
				model, valid := sub2APIText(entry, 256, token)
				if !valid {
					return Sub2APIAdminResource{}, ErrSub2APIIncomplete
				}
				models = append(models, model)
			}
		}
	}
	slices.Sort(models)
	return Sub2APIAdminResource{Type: "group", ID: id, Name: name, Fields: fields, Models: slices.Compact(models)}, nil
}

func parseSub2APIProxy(raw map[string]any, token string) (Sub2APIAdminResource, error) {
	id, ok := sub2APIID(raw["id"], token)
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	name, ok := sub2APIText(raw["name"], 256, token)
	if !ok {
		return Sub2APIAdminResource{}, ErrSub2APIIncomplete
	}
	fields := []Sub2APIAdminField{}
	for _, spec := range []struct {
		name  string
		key   string
		parse func(any) (string, bool)
	}{
		{"protocol", "protocol", func(v any) (string, bool) { return sub2APIText(v, 32, token) }},
		{"host", "host", func(v any) (string, bool) { return sub2APIText(v, 256, token) }},
		{"port", "port", sub2APINumber},
		{"status", "status", func(v any) (string, bool) { return sub2APIText(v, 64, token) }},
	} {
		if !sub2APIField(&fields, spec.name, raw[spec.key], spec.parse, true) {
			return Sub2APIAdminResource{}, ErrSub2APIIncomplete
		}
	}
	if value, exists := raw["expires_at"]; exists && value != nil {
		if !sub2APIField(&fields, "expires_at", value, func(v any) (string, bool) { return sub2APIText(v, 64, token) }, false) {
			return Sub2APIAdminResource{}, ErrSub2APIIncomplete
		}
	}
	return Sub2APIAdminResource{Type: "proxy", ID: id, Name: name, Fields: fields, Models: []string{}}, nil
}

func (client *Client) ReadSub2APIAdminSnapshot(ctx context.Context, endpoint Endpoint) (Sub2APIAdminSnapshot, error) {
	if endpoint.ChannelKind != "sub2api" || !sub2APIScopedAdminKey.MatchString(endpoint.APIKey) {
		return Sub2APIAdminSnapshot{}, ErrSub2APIIncomplete
	}
	base, allow, err := validateEndpoint(endpoint)
	if err != nil || base.Path != "" || base.ForceQuery {
		return Sub2APIAdminSnapshot{}, ErrSub2APIIncomplete
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var written atomic.Bool
	transport := client.transport(endpoint, base, allow, &written)
	defer transport.CloseIdleConnections()
	httpClient := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resources := []Sub2APIAdminResource{}
	for _, collection := range []struct {
		path  string
		kind  string
		parse func(map[string]any, string) (Sub2APIAdminResource, error)
	}{
		{"/api/v1/admin/accounts", "account", parseSub2APIAccount},
		{"/api/v1/admin/groups", "group", parseSub2APIGroup},
		{"/api/v1/admin/proxies", "proxy", parseSub2APIProxy},
	} {
		items, err := readSub2APICollection(ctx, &httpClient, base, collection.path, endpoint.APIKey)
		if err != nil {
			return Sub2APIAdminSnapshot{}, err
		}
		for _, item := range items {
			resource, err := collection.parse(item, endpoint.APIKey)
			if err != nil {
				return Sub2APIAdminSnapshot{}, err
			}
			if resource.Type != collection.kind {
				return Sub2APIAdminSnapshot{}, ErrSub2APIIncomplete
			}
			resources = append(resources, resource)
		}
	}
	slices.SortFunc(resources, func(a, b Sub2APIAdminResource) int {
		if a.Type != b.Type {
			return strings.Compare(a.Type, b.Type)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return Sub2APIAdminSnapshot{Resources: resources}, nil
}

func readSub2APICollection(ctx context.Context, httpClient *http.Client, baseURL *url.URL, path, token string) ([]map[string]any, error) {
	items := []map[string]any{}
	seen := map[string]bool{}
	for page := 1; page <= sub2APIMaxItems/sub2APIPageSize && len(items) < sub2APIMaxItems; page++ {
		requestURL := *baseURL
		requestURL.Path = path
		query := requestURL.Query()
		query.Set("page", strconv.Itoa(page))
		query.Set("page_size", strconv.Itoa(sub2APIPageSize))
		requestURL.RawQuery = query.Encode()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL.String(), nil)
		if err != nil {
			return nil, ErrSub2APIIncomplete
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("x-api-key", token)
		response, err := httpClient.Do(request)
		if err != nil {
			return nil, errors.New("Sub2API connection failed")
		}
		body, readErr := readDiscoveryPage(response, discoveryTotalBytes)
		_ = response.Body.Close()
		if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusUnauthorized {
			return nil, ErrSub2APIAccess
		}
		if response.StatusCode != http.StatusOK {
			return nil, ErrSub2APIIncomplete
		}
		if readErr != nil {
			return nil, ErrSub2APIIncomplete
		}
		value, parseErr := strictjson.Parse(body, discoveryTotalBytes)
		result, resultOK := value.(map[string]any)
		if parseErr != nil || !resultOK || result["code"] != json.Number("0") {
			return nil, ErrSub2APIIncomplete
		}
		data, dataOK := result["data"].(map[string]any)
		pageItems, itemsOK := data["items"].([]any)
		actualPage, pageOK := data["page"].(json.Number)
		pageSize, sizeOK := data["page_size"].(json.Number)
		total, totalOK := data["total"].(json.Number)
		pageNumber, pageErr := actualPage.Int64()
		pageLength, sizeErr := pageSize.Int64()
		totalNumber, totalErr := total.Int64()
		if !dataOK || !itemsOK || !pageOK || !sizeOK || !totalOK || pageErr != nil || sizeErr != nil || totalErr != nil ||
			pageNumber != int64(page) || pageLength != sub2APIPageSize || totalNumber < 0 || totalNumber > sub2APIMaxItems ||
			len(pageItems) > sub2APIPageSize || int64(len(pageItems)) > totalNumber-int64((page-1)*sub2APIPageSize) {
			return nil, ErrSub2APIIncomplete
		}
		for _, item := range pageItems {
			object, ok := item.(map[string]any)
			if !ok {
				return nil, ErrSub2APIIncomplete
			}
			id, idOK := sub2APIID(object["id"], token)
			if !idOK || seen[id] {
				return nil, ErrSub2APIIncomplete
			}
			seen[id] = true
			items = append(items, object)
		}
		if len(items) >= int(totalNumber) || len(pageItems) == 0 {
			if len(items) != int(totalNumber) {
				return nil, ErrSub2APIIncomplete
			}
			return items, nil
		}
	}
	return nil, ErrSub2APIIncomplete
}
