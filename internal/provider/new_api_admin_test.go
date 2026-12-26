package provider

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNewAPIChannelPages(t *testing.T) {
	for _, scenario := range []string{"complete", "duplicate", "changed total", "short page", "invalid mapping", "echo in mapping", "redirect"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				page := int(calls.Add(1))
				if request.Method != http.MethodGet || request.URL.RequestURI() != fmt.Sprintf("/api/channel/?p=%d&page_size=50", page) {
					t.Error("unexpected request or redirect")
				}
				if scenario == "redirect" {
					http.Redirect(writer, request, "/api/channel/test", http.StatusFound)
					return
				}
				items := []map[string]any{}
				total := 51
				for id := (page-1)*50 + 1; id <= min(page*50, total); id++ {
					items = append(items, map[string]any{"id": id, "name": "test", "status": 1, "priority": nil, "weight": 0,
						"models": "z,b,z", "model_mapping": nil, "header_override": "untrusted"})
				}
				if page == 2 {
					switch scenario {
					case "short page":
						items = items[:0]
					case "duplicate":
						items[0]["id"] = 1
					case "changed total":
						total = 52
					case "echo in mapping":
						items[0]["model_mapping"] = `{"public":"prefix-nap_short"}`
					case "invalid mapping":
						items[0]["model_mapping"] = `{"b":"one","b":"two"}`
					}
				}
				writer.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(writer).Encode(map[string]any{"success": true, "data": map[string]any{"page": page, "page_size": 50, "total": total, "items": items}}); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(upstream.Close)
			port := uint16(upstream.Listener.Addr().(*net.TCPAddr).Port)
			endpoint := Endpoint{URL: upstream.URL, APIKey: "nap_" + strings.Repeat("a", 43), Network: NetworkPolicy{AllowHTTP: true, AllowedCIDRs: []string{"127.0.0.0/8"}, AllowedPorts: []uint16{port}}}
			if scenario == "echo in mapping" {
				endpoint.APIKey = "nap_short"
			}
			rows, err := NewClient(ClientOptions{}).ReadNewAPIChannels(t.Context(), endpoint)
			if scenario == "complete" {
				if err != nil || len(rows) != 51 || rows[50].Weight != "0" || rows[50].Priority != "" || strings.Join(rows[50].Models, ",") != "b,z" {
					t.Fatalf("wrong paginated result: %d, %v", len(rows), err)
				}
			} else if err == nil || rows != nil || scenario == "redirect" && calls.Load() != 1 {
				t.Fatalf("invalid page accepted or request repeated: %d, %v", calls.Load(), err)
			}
		})
	}
}
