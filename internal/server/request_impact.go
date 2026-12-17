package server

import (
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type impactMetric int

const (
	impactInProgress impactMetric = iota
	impactCompleted
	impactCancelled
	impactUnknown
	impactAuthRejected
	impactLimited
	impactBudgetRejected
	impactInvalidRequest
	impactNoChannel
	impactTimeout
	impactWriteFailed
	impactStreamFailed
	impactBillingPending
	impactUpstreamFailed
	impactPlatformFailed
	impactWithoutAttempt
	impactNotSent
	impactCacheHits
	impactFallbackCompleted
	impactProtocolCompleted
	impactMetricCount
)

type impactCounts [impactMetricCount]uint64

func (counts *impactCounts) add(other impactCounts) {
	for index, value := range other {
		counts[index] += value
	}
}

type impactPoint struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Total      uint64    `json:"total"`
	InProgress uint64    `json:"in_progress"`
	Completed  uint64    `json:"completed"`
	Rejected   uint64    `json:"rejected"`
	Failed     uint64    `json:"failed"`
	Cancelled  uint64    `json:"cancelled"`
	Unknown    uint64    `json:"unknown"`
}

func (counts impactCounts) point(from, to time.Time) impactPoint {
	point := impactPoint{
		From: from, To: to, InProgress: counts[impactInProgress], Completed: counts[impactCompleted],
		Cancelled: counts[impactCancelled], Unknown: counts[impactUnknown],
		Rejected: counts[impactAuthRejected] + counts[impactLimited] + counts[impactBudgetRejected] + counts[impactInvalidRequest],
		Failed: counts[impactNoChannel] + counts[impactTimeout] + counts[impactWriteFailed] + counts[impactStreamFailed] +
			counts[impactBillingPending] + counts[impactUpstreamFailed] + counts[impactPlatformFailed],
	}
	point.Total = point.InProgress + point.Completed + point.Rejected + point.Failed + point.Cancelled + point.Unknown
	return point
}

func (counts impactCounts) summary() map[string]uint64 {
	totals := counts.point(time.Time{}, time.Time{})
	return map[string]uint64{
		"total": totals.Total, "in_progress": totals.InProgress, "completed": totals.Completed,
		"rejected": totals.Rejected, "failed": totals.Failed, "cancelled": totals.Cancelled, "unknown": totals.Unknown,
		"auth_rejected": counts[impactAuthRejected], "limited": counts[impactLimited],
		"budget_rejected": counts[impactBudgetRejected], "invalid_request": counts[impactInvalidRequest],
		"no_channel": counts[impactNoChannel], "timeout": counts[impactTimeout], "write_failed": counts[impactWriteFailed],
		"stream_failed": counts[impactStreamFailed], "billing_pending": counts[impactBillingPending],
		"upstream_failed": counts[impactUpstreamFailed], "platform_failed": counts[impactPlatformFailed],
		"without_attempt": counts[impactWithoutAttempt], "not_sent": counts[impactNotSent], "cache_hits": counts[impactCacheHits],
		"fallback_completed": counts[impactFallbackCompleted], "protocol_completed": counts[impactProtocolCompleted],
	}
}

const impactRetention = 7 * 24 * 60

type impactMinute struct {
	minute int64
	counts impactCounts
}

type requestImpact struct {
	mu        sync.Mutex
	startedAt time.Time
	minutes   [impactRetention]*impactMinute
}

func (monitor *requestImpact) begin(arrival time.Time) *impactMinute {
	minute := arrival.Unix() / 60
	index := minute % impactRetention
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	if monitor.startedAt.IsZero() {
		monitor.startedAt = arrival.UTC()
	}
	slot := monitor.minutes[index]
	if slot == nil || slot.minute != minute {
		slot = &impactMinute{minute: minute}
		monitor.minutes[index] = slot
	}
	slot.counts[impactInProgress]++
	return slot
}

func (monitor *requestImpact) finish(slot *impactMinute, result impactMetric, observation requestObservation) {
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	slot.counts[impactInProgress]--
	slot.counts[result]++
	switch {
	case observation.cacheHit:
		slot.counts[impactCacheHits]++
	case !observation.attempt:
		slot.counts[impactWithoutAttempt]++
	case observation.calls == observation.notSent:
		slot.counts[impactNotSent]++
	}
	if result == impactCompleted && observation.calls > 1 {
		slot.counts[impactFallbackCompleted]++
	}
	if observation.protocolCompleted {
		slot.counts[impactProtocolCompleted]++
	}
}

var impactWindows = map[string]struct{ minutes, step int64 }{
	"15m": {15, 1}, "1h": {60, 5}, "24h": {1440, 60}, "7d": {impactRetention, 360},
}

type impactSnapshot struct {
	Window        string            `json:"window"`
	ObservedAt    time.Time         `json:"observed_at"`
	StartedAt     time.Time         `json:"started_at"`
	From          time.Time         `json:"from"`
	BucketSeconds int64             `json:"bucket_seconds"`
	Summary       map[string]uint64 `json:"summary"`
	Series        []impactPoint     `json:"series"`
}

func (monitor *requestImpact) snapshot(observed time.Time, window string) impactSnapshot {
	span := impactWindows[window]
	end := observed.Unix()/60 + 1
	start := end - span.minutes
	buckets := make([]impactCounts, span.minutes/span.step)
	monitor.mu.Lock()
	started := monitor.startedAt
	for minute := max(start, started.Unix()/60); minute < end; minute++ {
		if slot := monitor.minutes[minute%impactRetention]; slot != nil && slot.minute == minute {
			buckets[(minute-start)/span.step].add(slot.counts)
		}
	}
	monitor.mu.Unlock()
	reading := impactSnapshot{Window: window, StartedAt: started, ObservedAt: observed.UTC(), BucketSeconds: span.step * 60}
	reading.From = time.Unix(start*60, 0).UTC()
	if started.After(reading.From) {
		reading.From = started
	}
	var summary impactCounts
	from := reading.From
	for index, counts := range buckets {
		to := time.Unix((start+int64(index+1)*span.step)*60, 0).UTC()
		if !to.After(from) {
			continue
		}
		if to.After(observed) {
			to = reading.ObservedAt
		}
		reading.Series = append(reading.Series, counts.point(from, to))
		summary.add(counts)
		from = to
	}
	reading.Summary = summary.summary()
	return reading
}

func (s *Server) gatewayRequestImpact(c *gin.Context) {
	if !s.observer(c) {
		return
	}
	raw := c.Request.URL.RawQuery
	if len(raw) > 64 {
		s.fail(c, http.StatusBadRequest, "invalid_request", "请选择有效的统计窗口")
		return
	}
	query, err := url.ParseQuery(raw)
	window := query.Get("window")
	if raw == "" {
		window = "24h"
	}
	if _, ok := impactWindows[window]; !ok || err != nil || len(query) > 1 || len(query["window"]) > 1 {
		s.fail(c, http.StatusBadRequest, "invalid_request", "请选择有效的统计窗口")
		return
	}
	s.ok(c, s.impact.snapshot(time.Now(), window))
}
