package server

import (
	"errors"
	"io"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/moni-ai/moni-aigate/internal/strictjson"
	"golang.org/x/time/rate"
)

func zqReader(c *gin.Context) bool {
	role := sessionOf(c).User.PlatformRole
	return role == "admin" || role == "finance_operator"
}

func (s *Server) platformZQCredit(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	user := sessionOf(c).User
	if !zqReader(c) {
		s.fail(c, 403, "forbidden", "需要平台管理员或财务操作员权限")
		return
	}
	if !s.financialKey(c) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1025))
	input, parseErr := strictjson.Parse(raw, 1024)
	params, _ := input.(map[string]any)
	tenant, _ := params["tenant_id"].(string)
	attempt, _ := params["attempt_id"].(string)
	target := zqTarget{tenant, c.Param("id"), attempt}
	if err != nil || parseErr != nil || len(params) != 2 || c.Request.URL.RawQuery != "" || len(c.Request.Header.Values("Idempotency-Key")) != 1 ||
		!canonicalRequestLookupID(target.request) || !canonicalRequestLookupID(tenant) || !canonicalRequestLookupID(attempt) {
		s.fail(c, 400, "invalid_request", "请指定请求、客户和尝试 ID")
		return
	}
	operation := s.Config.Secrets.Digest("zq.credit.observe:" + user.ID + ":" + c.GetHeader("Idempotency-Key"))
	ctx := c.Request.Context()
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		s.zqError(c, err)
		return
	}
	defer tx.Rollback(ctx)
	read, err := target.read(ctx, tx, false)
	if err == nil {
		err = target.checkOperation(ctx, tx, operation)
	}
	if err != nil {
		s.zqError(c, err)
		return
	}
	if read.view.Statement != nil {
		s.ok(c, read.view)
		return
	}
	if !read.view.CanFetch {
		s.zqError(c, errZQConflict)
		return
	}
	if !s.checkRate(c, "zq-credit:"+user.ID, rate.Every(5*time.Second), 5) {
		return
	}
	endpoint, err := s.zqEndpoint(ctx, tx, read)
	if err != nil {
		s.zqError(c, errZQConflict)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		s.zqError(c, err)
		return
	}
	// No database connection spans supplier I/O. This call only performs GETs.
	statement, err := s.Provider.ReadZQStatement(ctx, endpoint, read.downstream)
	if err != nil {
		s.fail(c, 502, "zq_statement_unavailable", "未取得唯一可核对的供应商账单，保留待核对")
		return
	}
	v, err := s.saveZQDebit(ctx, target, read, user.ID, operation, statement)
	if err != nil {
		s.zqError(c, err)
		return
	}
	s.ok(c, v)
}

func (s *Server) zqError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		s.fail(c, 404, "zq_target_not_found", "未找到符合条件的 ZQ 直连尝试")
	case errors.Is(err, errZQConflict):
		s.fail(c, 409, "zq_credit_conflict", "账单关联存在冲突或渠道当前不可用，请刷新核对")
	default:
		s.fail(c, 503, "zq_credit_unavailable", "账单核对暂时不可用")
	}
}
