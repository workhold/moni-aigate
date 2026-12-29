package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moni-ai/moni-aigate/internal/adminconnector"
)

func TestAdminConnectorEmptyConnections(t *testing.T) {
	for _, scenario := range []struct {
		reason  string
		enabled bool
		config  string
	}{
		{"no_connection", true, ""},
		{"config_invalid", true, filepath.Join(t.TempDir(), "missing")},
		{"channel_disabled", false, ""},
	} {
		config := func() string { return scenario.config }
		for _, connector := range []adminconnector.Connector{
			newAPIConnector{connectionsFile: config}, liteLLMConnector{connectionsFile: config},
			sub2APIConnector{connectionsFile: config},
		} {
			t.Run(connector.Kind()+"/"+scenario.reason, func(t *testing.T) {
				caps, err := connector.Capabilities(t.Context(), adminconnector.Target{Enabled: scenario.enabled})
				if err != nil || caps.BlockedReason != scenario.reason || caps.Write {
					t.Fatal("wrong blocked capability")
				}
				raw, err := json.Marshal(caps)
				if err != nil || !strings.Contains(string(raw), `"connections":[]`) {
					t.Error("no connections must serialize as an empty array")
				}
			})
		}
	}
}

func TestAdminConnectionsRejectOtherTokenInPublicMetadata(t *testing.T) {
	for _, kind := range []string{"new_api", "litellm", "sub2api"} {
		for _, field := range []string{"name", "admin_url"} {
			t.Run(kind+"/"+field, func(t *testing.T) {
				const service = "https://gateway.invalid/v1"
				one, two := "opaque-reader-one", "opaque-reader-two"
				if kind == "new_api" {
					one, two = "nap_"+strings.Repeat("a", 43), "nap_"+strings.Repeat("b", 43)
				} else if kind == "sub2api" {
					one, two = "adm_sc_"+strings.Repeat("a", 24)+"_"+strings.Repeat("b", 64), "adm_sc_"+strings.Repeat("c", 24)+"_"+strings.Repeat("d", 64)
				}
				entries := []map[string]string{
					{"name": "reader", "service_url": service, "admin_url": "https://management.invalid", "token": one},
					{"name": "other", "service_url": "https://other.invalid/v1", "admin_url": "https://other.invalid", "token": two},
				}
				entries[0][field] = "https://" + two + ".invalid"
				raw, err := json.Marshal(entries)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(t.TempDir(), "connections.json")
				if err = os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
				var valid bool
				if kind == "new_api" {
					_, valid = loadNewAPIConnections(path, service, nil)
				} else if kind == "litellm" {
					_, valid = loadLiteLLMConnections(path, service, nil)
				} else {
					_, valid = loadSub2APIConnections(path, service, nil)
				}
				if valid {
					t.Error("credential from another connection was accepted in public metadata")
				}
			})
		}
	}
}
