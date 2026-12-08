package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/moni-ai/moni-aigate/internal/billing"
)

func (s *Server) registerOrderTerminations(routes *gin.RouterGroup, path, kind string) {
	routes.POST(path+"/:id/reject", s.terminateWalletOrder(kind, "reject"))
	routes.POST(path+"/:id/withdraw", s.terminateWalletOrder(kind, "withdraw"))
	routes.GET(path+"/:id/termination", s.orderTermination(kind))
}

func (s *Server) terminateWalletOrder(kind, action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := sessionOf(c).User
		if action == "reject" {
			if actor.PlatformRole != "finance_approver" {
				s.fail(c, http.StatusForbidden, "forbidden", "需要独立财务审批权限")
				return
			}
		} else if !s.walletFinancial(c, false) {
			return
		}
		if !s.financialKey(c) {
			return
		}
		var input struct {
			Reason string `json:"reason"`
		}
		id := c.Param("id")
		if !canonicalUUID(id) || !decodeCanonicalJSON(c.Request.Body, &input, 2048, "reason") {
			s.fail(c, http.StatusBadRequest, "invalid_wallet_order_termination", "无效单据或终止原因")
			return
		}
		result, err := s.Billing.TerminateWalletOrder(c.Request.Context(), billing.OrderTerminationInput{
			OrderKind: kind, OrderID: id, ActorID: actor.ID, Action: action,
			KeyDigest: s.orderTerminationKey(c), Reason: input.Reason,
		})
		if err != nil {
			s.error(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		s.ok(c, result)
	}
}

func (s *Server) orderTermination(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.financialKey(c) {
			return
		}
		id := c.Param("id")
		if !canonicalUUID(id) {
			s.fail(c, http.StatusBadRequest, "invalid_wallet_order_termination", "无效单据")
			return
		}
		c.Header("Cache-Control", "no-store")
		result, err := s.Billing.OrderTermination(c.Request.Context(), kind, id, sessionOf(c).User.ID, s.orderTerminationKey(c))
		if err != nil {
			s.error(c, err)
			return
		}
		s.ok(c, result)
	}
}

func (s *Server) orderTerminationKey(c *gin.Context) string {
	return s.Config.Secrets.Digest("wallet.order.termination:" + c.GetHeader("Idempotency-Key"))
}
