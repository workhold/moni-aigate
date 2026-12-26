package provider

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLiteLLMModelInfo(t *testing.T) {
	entry := func(id, modelName, provider string, dbModel bool, cost any) map[string]any {
		return map[string]any{
			"model_name": modelName,
			"litellm_params": map[string]any{
				"model": provider + "/upstream-" + id, "api_base": "https://upstream.invalid/v1",
				"api_key": "sk-private-value", "custom_llm_provider": provider,
			},
			"model_info": map[string]any{"id": id, "db_model": dbModel, "input_cost_per_token": cost},
		}
	}
	for _, scenario := range []string{"complete", "raw key", "missing id", "duplicate", "config and db", "unpriced", "redirect", "forbidden"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				if request.Method != http.MethodGet || request.URL.RequestURI() != "/model/info" || request.Header.Get("Authorization") == "" {
					t.Error("unexpected request")
				}
				if scenario == "redirect" {
					http.Redirect(writer, request, "/other", http.StatusFound)
					return
				}
				if scenario == "forbidden" {
					writer.WriteHeader(http.StatusForbidden)
					return
				}
				items := []map[string]any{}
				switch scenario {
				case "complete":
					items = append(items, entry("a", "public", "openai", true, json.Number("0.000001")))
					items = append(items, entry("b", "public", "anthropic", true, json.Number("0")))
				case "raw key":
					// A misbehaving proxy returns the raw provider secret. The
					// projection must drop it rather than reject the whole list.
					row := entry("a", "public", "openai", true, json.Number("0.000001"))
					row["litellm_params"].(map[string]any)["api_key"] = "sk-" + strings.Repeat("r", 20)
					items = append(items, row)
				case "missing id":
					row := entry("", "public", "openai", true, json.Number("0.5"))
					items = append(items, row)
				case "duplicate":
					items = append(items, entry("a", "public", "openai", true, json.Number("0.5")))
					items = append(items, entry("a", "public", "openai", true, json.Number("0.5")))
				case "config and db":
					items = append(items, entry("cfg", "yaml-model", "openai", false, nil))
					items = append(items, entry("db", "yaml-model", "openai", true, json.Number("0.5")))
				case "unpriced":
					items = append(items, entry("a", "public", "openai", true, nil))
				}
				writer.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(writer).Encode(map[string]any{"data": items}); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(upstream.Close)
			port := uint16(upstream.Listener.Addr().(*net.TCPAddr).Port)
			endpoint := Endpoint{URL: upstream.URL, APIKey: "sk-admin-" + strings.Repeat("a", 40), Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}}}
			rows, err := NewClient(ClientOptions{}).ReadLiteLLMModels(t.Context(), endpoint)
			switch scenario {
			case "complete":
				if err != nil || len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" || !rows[0].DBModel ||
					rows[0].InputCostPerToken == nil || *rows[0].InputCostPerToken != "0.000001" || *rows[1].InputCostPerToken != "0" {
					t.Fatalf("wrong projection: %+v %v", rows, err)
				}
				encoded, _ := json.Marshal(rows)
				if strings.Contains(string(encoded), "sk-private-value") {
					t.Fatal("provider secret leaked through projection")
				}
			case "raw key":
				if err != nil || len(rows) != 1 {
					t.Fatalf("raw key response rejected: %+v %v", rows, err)
				}
				encoded, _ := json.Marshal(rows)
				if strings.Contains(string(encoded), "sk-rrrr") || strings.Contains(string(encoded), "api_key") {
					t.Fatal("raw provider secret leaked through projection")
				}
			case "config and db":
				if err != nil || len(rows) != 2 || rows[0].DBModel || !rows[1].DBModel || rows[0].InputCostPerToken != nil {
					t.Fatalf("config/db distinction lost: %+v %v", rows, err)
				}
			case "unpriced":
				if err != nil || len(rows) != 1 || rows[0].InputCostPerToken != nil || rows[0].OutputCostPerToken != nil {
					t.Fatalf("missing price became a number: %+v %v", rows, err)
				}
			case "forbidden":
				if !errors.Is(err, ErrLiteLLMAccess) || rows != nil {
					t.Fatalf("forbidden not classified: %v", err)
				}
			default:
				if !errors.Is(err, ErrLiteLLMIncomplete) || rows != nil {
					t.Fatalf("invalid response accepted: %+v %v", rows, err)
				}
			}
			if scenario != "redirect" && calls.Load() != 1 {
				t.Fatalf("unexpected call count %d", calls.Load())
			}
		})
	}
	if _, err := NewClient(ClientOptions{}).ReadLiteLLMModels(t.Context(), Endpoint{URL: "http://127.0.0.1:1"}); err == nil {
		t.Fatal("empty key accepted")
	}
}

func TestLiteLLMDeploymentProjectsOnlyOrigin(t *testing.T) {
	for _, test := range []struct {
		name  string
		base  any
		want  string
		valid bool
	}{
		{"empty", "", "", true},
		{"sensitive suffix", "https://HOST.invalid:444/v1/signed?token=opaque#private", "https://host.invalid:444", true},
		{"default port", "http://gateway.invalid:80/v1", "http://gateway.invalid", true},
		{"local IPv6", "http://[::1]:4321/v1", "http://[::1]:4321", true},
		{"userinfo", "https://name:private@api.invalid/v1", "", false},
		{"missing host", "https:///v1", "", false},
		{"unsupported scheme", "ftp://example.invalid", "", false},
		{"non string", 42, "", false},
		{"invalid port", "https://example.invalid:65536", "", false},
		{"invalid IPv6", "https://[invalid]:444", "", false},
		{"malformed URL", "https://example.invalid/%", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			deployment, err := parseLiteLLMDeployment(map[string]any{
				"model_name":     "public",
				"litellm_params": map[string]any{"model": "upstream", "api_base": test.base},
				"model_info":     map[string]any{"id": "dep-1", "db_model": true},
			}, "test-credential")
			if test.valid {
				if err != nil || deployment.APIBase != test.want {
					t.Error("deployment did not project the expected origin")
				}
			} else if !errors.Is(err, ErrLiteLLMIncomplete) || deployment.APIBase != "" {
				t.Error("invalid deployment URL was accepted")
			}
		})
	}
}

func TestLiteLLMRejectsOpaqueManagementTokenEcho(t *testing.T) {
	for _, field := range []string{"id", "model_name", "model", "custom_llm_provider", "api_base"} {
		t.Run(field, func(t *testing.T) {
			const access = "opaque.mock.credential"
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				params := map[string]any{"model": "upstream"}
				info := map[string]any{"id": "dep-1", "db_model": true}
				row := map[string]any{"model_name": "public", "litellm_params": params, "model_info": info}
				switch field {
				case "id":
					info["id"] = "id-" + access
				case "model_name":
					row["model_name"] = "model-" + access
				case "api_base":
					params["api_base"] = "https://example.invalid/v1?key=" + access
				default:
					params[field] = "value-" + access
				}
				writer.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(writer).Encode(map[string]any{"data": []any{row}}); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(upstream.Close)
			port := uint16(upstream.Listener.Addr().(*net.TCPAddr).Port)
			endpoint := Endpoint{URL: upstream.URL, APIKey: access, Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}}}
			rows, err := NewClient(ClientOptions{}).ReadLiteLLMModels(t.Context(), endpoint)
			if !errors.Is(err, ErrLiteLLMIncomplete) || rows != nil {
				t.Error("management token echo must discard the whole snapshot")
			}
		})
	}
}
