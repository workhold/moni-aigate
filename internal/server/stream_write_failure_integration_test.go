package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Inject a closed pipe after the first delivered chunk. The upstream has
// buffered follow-up chunks so cancellation and a failed Write can race.
type brokenStreamWriter struct {
	*httptest.ResponseRecorder
	disconnect context.CancelFunc
	writes     int
}

func (w *brokenStreamWriter) Write(data []byte) (int, error) {
	w.writes++
	if w.writes > 1 {
		if w.disconnect != nil {
			w.disconnect()
		}
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(data)
}

func TestGatewayPostgresStreamWriteFailureRetainsProgress(t *testing.T) {
	for _, reason := range []string{"client_cancelled", "platform_error"} {
		t.Run(reason, func(t *testing.T) {
			f := newGatewayFixture(t, []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
				gatewayValidateUpstream(t, r)
				w.Header().Set("Content-Type", "text/event-stream")
				progress := strings.TrimSuffix(gatewayContent, "}") + `,"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`
				for _, s := range []string{progress, progress, gatewayFinish, gatewayUsage, "[DONE]"} {
					fmt.Fprintf(w, "data: %s\n\n", s)
				}
			}, gatewaySuccess(t)}, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, "POST", "/v1/chat/completions", strings.NewReader(`{"model":"retail-model","messages":[{"role":"user","content":"hello"}],"max_tokens":20,"stream":true,"stream_options":{"include_usage":true}}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+f.token)
			req.RemoteAddr = "127.0.0.1:12345"
			w := &brokenStreamWriter{ResponseRecorder: httptest.NewRecorder()}
			if reason == "client_cancelled" {
				w.disconnect = cancel
			}
			f.http.Config.Handler.ServeHTTP(w, req)
			if w.writes < 2 || !strings.Contains(w.Body.String(), "hello") {
				t.Fatalf("did not reach write failure: %d / %d", w.writes, w.Code)
			}
			id := w.Header().Get("X-Request-ID")
			v := f.state(t, id)
			if v.billing != "pending_reconciliation" || v.reason != reason || v.usage != "provisional" || !v.content || v.settlements != 0 || v.attempts != 1 || v.held != 140 || v.spent != 0 || f.posts.Load() != 1 {
				t.Fatalf("lost incomplete observation: %+v", v)
			}
			var protocol string
			err := f.pool.QueryRow(t.Context(), "SELECT protocol_outcome FROM finalization_records WHERE request_id=$1", id).Scan(&protocol)
			if err != nil || protocol != "incomplete" {
				t.Fatalf("protocol %q: %v", protocol, err)
			}
		})
	}
}
