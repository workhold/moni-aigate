package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/provider"
)

type requestObservation struct {
	reason            impactMetric
	attempt           bool
	calls             int
	notSent           int
	cacheHit          bool
	protocolCompleted bool
}

func isTextEntry(c *gin.Context) bool {
	if c.Request.Method != http.MethodPost {
		return false
	}
	switch c.FullPath() {
	case "/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1/embeddings", "/v1/rerank", "/v1beta/models/*action":
		return true
	}
	return false
}

func textObservation(c *gin.Context) *requestObservation {
	if value, ok := c.Get("request_impact"); ok {
		return value.(*requestObservation)
	}
	return &requestObservation{}
}

func (observation *requestObservation) localWrite(stage string) {
	if stage == "complete_local_write" {
		observation.reason = impactCompleted
	} else if stage == "write_failed" {
		observation.reason = impactWriteFailed
	}
}

func (observation *requestObservation) upstreamError(err error) {
	if observation.calls == 0 || observation.reason != impactInProgress {
		return
	}
	var failure *provider.Error
	observation.reason = impactUpstreamFailed
	if errors.As(err, &failure) {
		switch {
		case failure.Class == provider.ClassTimeout:
			observation.reason = impactTimeout
		case failure.Consumption == provider.ConsumptionNotSent || failure.Class == provider.ClassConfiguration:
			observation.reason = impactPlatformFailed
		}
	}
}

func (observation requestObservation) outcome(status int, termination error) impactMetric {
	switch {
	case observation.reason == impactCompleted:
		return impactCompleted
	case termination == context.Canceled:
		return impactCancelled
	case termination == context.DeadlineExceeded || status == http.StatusGatewayTimeout:
		return impactTimeout
	case observation.reason != impactInProgress:
		return observation.reason
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return impactAuthRejected
	case status == http.StatusTooManyRequests:
		return impactLimited
	case status == http.StatusPaymentRequired:
		return impactBudgetRejected
	case status >= 500:
		return impactPlatformFailed
	case status >= 400:
		return impactInvalidRequest
	default:
		return impactUnknown
	}
}
