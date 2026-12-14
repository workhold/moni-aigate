package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type shortFrameWriter struct{ *httptest.ResponseRecorder }

func (writer shortFrameWriter) Write(frame []byte) (int, error) {
	return writer.ResponseRecorder.Write(frame[:len(frame)-1])
}

func TestRequestImpactPartialTerminalFrame(t *testing.T) {
	writer := shortFrameWriter{httptest.NewRecorder()}
	ctx, _ := gin.CreateTestContext(writer)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	if _, err := writeEvent(ctx, []byte("[DONE]")); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("incomplete local terminal frame reported %v", err)
	}
}

func TestRequestImpactEntryScope(t *testing.T) {
	server := &Server{}
	engine := server.Engine()
	for _, path := range []string{"/v1/chat/completions", "/v1/messages", "/v1/embeddings", "/v1/responses", "/v1/rerank", "/v1beta/models/test:generateContent", "/v1/tasks", "/v1/images/generations", "/v1/audio/speech", "/v1/other", "/v1/chat/completions/extra"} {
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, path, nil))
	}
	for _, path := range []string{"/v1/models", "/v1/chat/completions", "/health/live", "/v1/realtime"} {
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	counts := server.impact.snapshot(time.Now(), "24h").Summary
	if counts["total"] != 6 || counts["platform_failed"] != 6 || counts["without_attempt"] != 6 {
		t.Fatalf("pre-guard text POSTs: %v", counts)
	}
}

func TestRequestImpactWindow(t *testing.T) {
	start := time.Date(2026, 12, 14, 10, 20, 12, 0, time.UTC)
	monitor := requestImpact{startedAt: start}
	first := monitor.begin(start)
	for index := range 100 {
		minute := monitor.begin(start.Add(2 * time.Minute))
		if index < 90 {
			monitor.finish(minute, impactNoChannel, requestObservation{})
		} else {
			monitor.finish(minute, impactCompleted, requestObservation{attempt: true, calls: 1})
		}
	}
	now := start.Add(3 * time.Minute)
	reading := monitor.snapshot(now, "15m")
	if len(reading.Series) != 4 || reading.From != start || reading.Series[0].From != start || reading.Series[3].To != now || reading.Series[1].Total != 0 || reading.Series[0].InProgress != 1 {
		t.Fatalf("arrival window: %+v", reading)
	}
	for field, expected := range map[string]uint64{"total": 101, "completed": 10, "no_channel": 90, "failed": 90, "without_attempt": 90, "in_progress": 1} {
		if reading.Summary[field] != expected {
			t.Fatalf("%s: %v", field, reading.Summary)
		}
	}
	monitor.finish(first, impactCancelled, requestObservation{})
	reading = monitor.snapshot(now, "15m")
	if reading.Series[0].Cancelled != 1 || reading.Series[0].InProgress != 0 || reading.Series[2].Total != 100 {
		t.Fatalf("late completion moved the request: %+v", reading.Series)
	}
	old := monitor.begin(now)
	week := now.Add(7 * 24 * time.Hour)
	lastMinute := monitor.snapshot(week.Add(-time.Minute), "7d")
	if lastMinute.Summary["total"] != 1 || lastMinute.Series[0].InProgress != 1 {
		t.Fatalf("oldest retained minute: %v", lastMinute.Summary)
	}
	monitor.begin(week)
	monitor.finish(old, impactCompleted, requestObservation{cacheHit: true})
	for window, length := range map[string]int{"15m": 15, "1h": 12, "24h": 24, "7d": 28} {
		reading = monitor.snapshot(week, window)
		if reading.Summary["in_progress"] != 1 || reading.Summary["completed"] != 0 || len(reading.Series) != length || reading.Series[length-1].Total != 1 {
			t.Fatalf("slot reuse in %s: %v", window, reading.Summary)
		}
	}
}

func TestRequestImpactConcurrentRead(t *testing.T) {
	now := time.Now().UTC()
	monitor := requestImpact{startedAt: now}
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			for range 50 {
				minute := monitor.begin(now)
				counts := monitor.snapshot(now.Add(time.Second), "15m").Summary
				if counts["total"] != counts["in_progress"]+counts["completed"] || counts["fallback_completed"] != counts["completed"] {
					t.Errorf("torn observation: %v", counts)
				}
				monitor.finish(minute, impactCompleted, requestObservation{calls: 2, attempt: true})
			}
		})
	}
	workers.Wait()
	if counts := monitor.snapshot(now.Add(time.Second), "15m").Summary; counts["total"] != 600 || counts["completed"] != 600 {
		t.Fatalf("lost concurrent outcomes: %v", counts)
	}
}

func TestRequestImpactDispatchEvidence(t *testing.T) {
	now := time.Now().UTC()
	monitor := requestImpact{startedAt: now}
	for _, sample := range []struct {
		calls   int
		unsent  int
		failure provider.Error
	}{
		{1, 1, provider.Error{Consumption: provider.ConsumptionNotSent, Class: provider.ClassConfiguration}},
		{1, 0, provider.Error{Consumption: provider.ConsumptionRejected, HTTPStatus: 429}},
		{2, 1, provider.Error{Consumption: provider.ConsumptionNotSent, Class: provider.ClassTimeout}},
	} {
		observed := requestObservation{attempt: true, calls: sample.calls, notSent: sample.unsent}
		observed.upstreamError(&sample.failure)
		monitor.finish(monitor.begin(now), observed.outcome(sample.failure.HTTPStatus, nil), observed)
	}
	monitor.finish(monitor.begin(now), impactPlatformFailed, requestObservation{attempt: true})
	counts := monitor.snapshot(now.Add(time.Second), "15m").Summary
	if counts["failed"] != 4 || counts["not_sent"] != 2 || counts["upstream_failed"] != 1 || counts["timeout"] != 1 || counts["platform_failed"] != 2 || counts["limited"] != 0 {
		t.Fatalf("dispatch attribution: %v", counts)
	}
}

func TestRequestImpactOutcome(t *testing.T) {
	for _, sample := range []struct {
		observation requestObservation
		status      int
		termination error
		want        impactMetric
	}{
		{requestObservation{}, 200, nil, impactUnknown},
		{requestObservation{}, 402, nil, impactBudgetRejected},
		{requestObservation{}, 403, nil, impactAuthRejected},
		{requestObservation{}, 429, nil, impactLimited},
		{requestObservation{reason: impactUpstreamFailed}, 429, nil, impactUpstreamFailed},
		{requestObservation{reason: impactStreamFailed}, 200, nil, impactStreamFailed},
		{requestObservation{reason: impactBillingPending, protocolCompleted: true}, 200, nil, impactBillingPending},
		{requestObservation{reason: impactWriteFailed}, 200, nil, impactWriteFailed},
		{requestObservation{reason: impactCompleted}, 200, context.Canceled, impactCompleted},
		{requestObservation{reason: impactWriteFailed}, 200, context.Canceled, impactCancelled},
		{requestObservation{}, 200, context.DeadlineExceeded, impactTimeout},
	} {
		if got := sample.observation.outcome(sample.status, sample.termination); got != sample.want {
			t.Errorf("%+v: outcome %v", sample, got)
		}
	}
}

type impactStreamWriter struct {
	*httptest.ResponseRecorder
	failOn string
	cancel context.CancelFunc
}

func (writer *impactStreamWriter) FlushError() error {
	if writer.cancel != nil {
		writer.cancel()
	}
	if writer.failOn != "" && strings.Contains(writer.Body.String(), writer.failOn) {
		return io.ErrClosedPipe
	}
	writer.Flush()
	return nil
}

func TestRequestImpactStreamDeliveryPostgres(t *testing.T) {
	fixture := newGatewayFixture(t, []http.HandlerFunc{gatewayStream(t, true)}, nil)
	for _, sample := range []struct {
		failOn                            string
		cancel                            bool
		completed, writeFailed, cancelled uint64
	}{
		{"[DONE]", false, 0, 1, 0},
		{`"usage"`, false, 0, 2, 0},
		{"", true, 0, 2, 1},
		{"", false, 1, 2, 1},
	} {
		writer := &impactStreamWriter{ResponseRecorder: httptest.NewRecorder(), failOn: sample.failOn}
		ctx, cancel := context.WithCancel(context.Background())
		if sample.cancel {
			writer.cancel = cancel
		}
		request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"retail-model","messages":[{"role":"user","content":"hello"}],"max_tokens":20,"stream":true,"stream_options":{"include_usage":true}}`))
		request.Header.Set("Authorization", "Bearer "+fixture.token)
		request.Header.Set("Content-Type", "application/json")
		fixture.http.Config.Handler.ServeHTTP(writer, request)
		cancel()
		counts := fixture.server.impact.snapshot(time.Now(), "15m").Summary
		if writer.Code != 200 || counts["completed"] != sample.completed || counts["write_failed"] != sample.writeFailed || counts["cancelled"] != sample.cancelled || counts["in_progress"] != 0 {
			t.Fatalf("local stream %+v: HTTP %d, %v", sample, writer.Code, counts)
		}
		if sample.failOn != "" {
			state := fixture.state(t, writer.Header().Get("X-Request-ID"))
			if state.settlements != 1 || state.charge != 20 || counts["protocol_completed"] != sample.writeFailed {
				t.Fatalf("write failed after settlement: %+v, %v", state, counts)
			}
		}
	}
	if fixture.posts.Load() != 4 {
		t.Fatalf("expected one call per stream, saw %d", fixture.posts.Load())
	}
}
