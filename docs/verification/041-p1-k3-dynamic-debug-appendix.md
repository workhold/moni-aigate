# 041-P1 诊断附录（临时工具存档，非产品代码）

2026-12-04 存档。041-P1 实施会话于 2026-11-27 因 API 用量上限中断时，工作区留有两件**明确标注「终验前必须还原」的临时诊断工具**，用于定位浏览器 QA / 029 准备期间出现的 `periodic_budget_unavailable` wire 错误的根因。为保持 main 干净，两者未随 P1 代码合入；本文原样保存，供复现诊断时使用。**两者都不得进入最终证据或产品代码。**

## 症状与背景

- 场景：`colima-moni-acceptance-041` 专用库（PG 16.15，`127.0.0.1:55439/moni_test`），浏览器 QA / 029 准备阶段，periodic budget 相关操作返回 `periodic_budget_unavailable`，原因链未定位。
- 已确认的无关基线：billing 四个 lost-commit 故障注入测试（cash_refund / tenant_pricing / voucher / wallet_opening 的 commit-unknown 类）在该 VM 与干净 main `bfa42434` 上同样失败，属既有环境敏感类，与本片变更无关（见[验证记录](041-p1-k3-dynamic.md)基线差异记录）。
- 中断时的监视器名为 "cause-in-code cycle watcher"：当时正在核查错误 unwrap 链是否存在环或异常终止。
- 两件工具的中断时状态：均为未提交的工作区改动；本文内容与当时工作区逐字一致。

## 工具 1：billingError 原因链诊断补丁

对 `internal/server/billing_handlers.go` 的未提交 diff，`git apply` 即可重现：

```diff
--- a/internal/server/billing_handlers.go
+++ b/internal/server/billing_handlers.go
@@ -3,9 +3,11 @@ package server
 import (
 	"encoding/json"
 	"errors"
+	"fmt"
 	"github.com/gin-gonic/gin"
 	"github.com/moni-ai/moni-aigate/internal/billing"
 	"github.com/moni-ai/moni-aigate/internal/strictjson"
+	"github.com/moni-ai/moni-aigate/internal/telemetry"
 	"io"
 	"net/http"
 	"strings"
@@ -16,6 +18,20 @@ func billingError(c *gin.Context, s *Server, e error) bool {
 	if !errors.As(e, &be) {
 		return false
 	}
+	if s.Log != nil {
+		// Temporary 041-P1 diagnostic: capture the wrapped cause chain for
+		// periodic mapping; reverted before final evidence.
+		cause := e
+		for {
+			type unwrapper interface{ Unwrap() error }
+			u, ok := cause.(unwrapper)
+			if !ok {
+				break
+			}
+			cause = u.Unwrap()
+		}
+		s.Log.Write(telemetry.Record{RequestID: c.GetString("request_id"), Stage: "billing-debug", Code: be.Code + "|" + fmt.Sprintf("%v|%T", cause, cause)})
+	}
 	status := http.StatusBadRequest
 	switch be.Code {
 	case "insufficient_balance", "key_budget_exceeded", "periodic_budget_exceeded":
@@ -43,6 +59,21 @@ func billingError(c *gin.Context, s *Server, e error) bool {
 		budgetExceeded(c, status, e)
 		return true
 	}
+	if be.Code == "periodic_budget_unavailable" {
+		// Temporary 041-P1 diagnostic: surface the wrapped cause in the wire
+		// code; reverted before final evidence.
+		cause := e
+		for {
+			type unwrapper interface{ Unwrap() error }
+			u, ok := cause.(unwrapper)
+			if !ok {
+				break
+			}
+			cause = u.Unwrap()
+		}
+		s.fail(c, status, be.Code+"|"+fmt.Sprintf("%T:%v", cause, cause), "操作未完成，请检查权限、余额、状态及 request_id")
+		return true
+	}
 	s.fail(c, status, be.Code, "操作未完成，请检查权限、余额、状态及 request_id")
 	return true
 }
```

用途：在 `billingError` 处把 unwrap 后的最内层 cause 类型/值写进遥测（`Stage=billing-debug`），并在 `periodic_budget_unavailable` 的 wire code 中拼接 cause。注意它向客户端暴露内部错误结构；终验前 `git checkout -- internal/server/billing_handlers.go` 还原。

## 工具 2：cmd/k3probe/main.go

独立探针：`SCHEMA=<schema> go run ./cmd/k3probe`（PG `127.0.0.1:55439/moni_test`）走通 K3 全链——`k3-dynamic` 模型行 → 绑定/凭据 → finance 双审入账 → Reserve（含经济快照）→ 计量 bounds/报价 → RecordAttempt → PrepareDispatch，并打印 PrepareDispatch 错误的逐层 unwrap cause 与 `billing.Error` code。完整源码：

```go
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moni-ai/moni-aigate/internal/billing"
	"github.com/moni-ai/moni-aigate/internal/metering"
	"github.com/moni-ai/moni-aigate/internal/routecost"
	"github.com/moni-ai/moni-aigate/internal/routing"
)

func main() {
	schema := os.Getenv("SCHEMA")
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, "postgres://moni_test:moni_test@127.0.0.1:55439/moni_test?sslmode=disable&search_path="+schema)
	if err != nil {
		panic(err)
	}
	defer pool.Close()

	var model string
	var revisionI int64
	var profileVersion string
	var groupID *string
	if err = pool.QueryRow(ctx, `SELECT id, active_revision, profile_version FROM models WHERE public_name='k3-dynamic'`).Scan(&model, &revisionI, &profileVersion); err != nil {
		panic(err)
	}
	var channel, version, credential, upstream, physical, binding string
	if err = pool.QueryRow(ctx, `SELECT b.channel_id,b.channel_version_id,(SELECT p2.credential_id FROM channel_version_credentials p2 WHERE p2.channel_version_id=b.channel_version_id AND p2.channel_id=b.channel_id LIMIT 1),b.upstream_model,b.physical_model_id,b.id FROM model_bindings b JOIN route_policy_versions p ON p.id=b.route_policy_version_id WHERE p.model_id=$1 AND p.revision=$2 ORDER BY b.priority DESC, b.upstream_model LIMIT 1`, model, revisionI).Scan(&channel, &version, &credential, &upstream, &physical, &binding); err != nil {
		panic(err)
	}
	var operator, approver string
	if err = pool.QueryRow(ctx, `SELECT id FROM users WHERE platform_role='finance_operator' AND status='active' ORDER BY created_at DESC LIMIT 1`).Scan(&operator); err != nil {
		panic(err)
	}
	if err = pool.QueryRow(ctx, `SELECT id FROM users WHERE platform_role='finance_approver' AND status='active' ORDER BY created_at DESC LIMIT 1`).Scan(&approver); err != nil {
		panic(err)
	}

	var tenant, user, key string
	if err = pool.QueryRow(ctx, `SELECT t.id, t.price_group_id, (SELECT k.id FROM api_keys k WHERE k.tenant_id=t.id AND k.revoked_at IS NULL ORDER BY k.created_at DESC LIMIT 1) FROM tenants t WHERE t.price_group_id IS NOT NULL ORDER BY t.created_at DESC LIMIT 1`).Scan(&tenant, &groupID, &key); err != nil {
		panic(err)
	}
	if err = pool.QueryRow(ctx, `SELECT owner_id FROM api_keys WHERE id=$1`, key).Scan(&user); err != nil {
		panic(err)
	}
	fmt.Printf("tenant=%s key=%s\n", tenant, key)

	store := billing.New(pool)
	op := uuid.NewString()
	credit, err := store.CreateCredit(ctx, billing.CreditInput{TenantID: tenant, ActorID: operator, BusinessRef: op, ProofRef: "receipt:k3probe", Amount: 1000, BasisKind: "paid", FiatCurrency: "CNY", FiatAmount: 1000, IdempotencyKey: op, RequestHMAC: op})
	if err != nil {
		panic(err)
	}
	if _, err = store.ApproveCredit(ctx, billing.ApprovalInput{TenantID: tenant, OrderID: credit.ID, ActorID: approver}); err != nil {
		panic(err)
	}

	reserve := billing.ReserveInput{
		Principal:       billing.Principal{TenantID: tenant, UserID: user, KeyID: key, ClientIP: "127.0.0.1"},
		RequestID:       uuid.NewString(),
		ModelID:         model,
		RouteRevision:   revisionI,
		IdempotencyKey:  uuid.NewString(),
		RequestHMAC:     "probe-hmac",
		ProfileVersion:  profileVersion,
		InputUpperBound: 100,
		OutputLimit:     8,
		RequestDeadline: time.Now().UTC().Add(300 * time.Second),
		PolicyVersion:   "retail-r3",
	}
	reservation, err := store.Reserve(ctx, reserve)
	if err != nil {
		fmt.Printf("reserve error: %v\n", err)
		return
	}
	fmt.Printf("reserved amount=%d economics=%v\n", reservation.Amount, reservation.Economics != nil)

	var schemaID, schemaDigestHex, variantKey, basis, currency string
	var schemaCanonical []byte
	var versionID *string
	var ratesCanonical, ratesDigest []byte
	if err = pool.QueryRow(ctx, `WITH instant AS MATERIALIZED (SELECT clock_timestamp() AS at) SELECT ms.id,encode(ms.schema_digest,'hex'),s.variant_key,coalesce(c.id,'')::text,coalesce(c.basis,'unknown'),coalesce(c.currency,'CNY'),c.rates_canonical,c.rates_digest,ms.canonical
FROM request_meter_snapshots s JOIN meter_schemas ms ON ms.id=s.schema_id AND ms.schema_digest=s.schema_digest
CROSS JOIN instant
LEFT JOIN LATERAL (SELECT cv.id,cv.basis,cv.currency,cv.rates_canonical,cv.rates_digest FROM cost_versions cv
 WHERE cv.channel_id=$1 AND cv.upstream_model=$2 AND cv.schema_id=s.schema_id AND cv.schema_digest=s.schema_digest AND cv.variant_key=s.variant_key AND cv.effective_at<=instant.at
 ORDER BY cv.effective_at DESC,cv.created_at DESC,cv.id DESC LIMIT 1) c ON true
WHERE s.tenant_id=$3 AND s.request_id=$4`, channel, upstream, tenant, reservation.RequestID).Scan(&schemaID, &schemaDigestHex, &variantKey, &versionID, &basis, &currency, &ratesCanonical, &ratesDigest, &schemaCanonical); err != nil {
		panic(err)
	}
	digestBytes, _ := hex.DecodeString(schemaDigestHex)
	quote, err := routecost.ParseStoredQuote(routecost.StoredInput{ChannelID: channel, UpstreamModel: upstream, SchemaCanonical: schemaCanonical, SchemaDigest: digestBytes, VariantKey: variantKey, VersionID: valueOrEmpty(versionID), Basis: basis, Currency: currency, RatesCanonical: ratesCanonical, RatesDigest: ratesDigest})
	if err != nil {
		panic(err)
	}
	bounds, err := metering.ManagementTokenBounds(quote.Schema(), metering.Supplier, 100, 8)
	if err != nil {
		panic(err)
	}
	rates, err := quote.Rates()
	if err != nil {
		panic(err)
	}
	amount, err := metering.ReservationAmount(bounds, rates)
	if err != nil {
		panic(err)
	}
	upper := new(big.Int).SetInt64(amount).String()
	var inputBound, outputBound int64
	if err = pool.QueryRow(ctx, `SELECT input_bound, output_bound FROM request_meter_snapshots WHERE tenant_id=$1 AND request_id=$2`, tenant, reservation.RequestID).Scan(&inputBound, &outputBound); err != nil {
		panic(err)
	}
	fmt.Printf("bounds input=%d output=%d upper=%s\n", inputBound, outputBound, upper)

	candidate := routing.CandidateDecision{
		BindingID: binding, ChannelID: channel, ChannelVersionID: version, PhysicalModelID: physical, UpstreamModel: upstream,
		Weight: 1, Reason: "selected",
		CostSnapshot: routing.CostSnapshot{VersionID: valueOrEmpty(versionID), Basis: basis, Currency: currency, UpperAmount: &upper, Rates: []routing.CostRateSnapshot{}},
	}
	raw, _ := json.Marshal([]routing.CandidateDecision{candidate})
	digest := sha256.Sum256(raw)
	decision := &routing.RouteDecision{
		ID: uuid.NewString(), TenantID: tenant, RequestID: reservation.RequestID, Sequence: 1,
		SelectedBindingID: binding, SelectedPhysicalModelID: physical,
		Degradation: "none", AlgorithmVersion: routing.DynamicAlgorithmVersion,
		Candidates: []routing.CandidateDecision{candidate}, CandidatesDigest: hex.EncodeToString(digest[:]),
	}
	attempt, err := store.RecordAttempt(ctx, billing.AttemptInput{
		TenantID: tenant, RequestID: reservation.RequestID, ChannelID: channel, ChannelVersionID: version,
		CredentialID: credential, UpstreamModel: upstream, BindingID: binding, PhysicalModelID: physical,
		Sequence: 1, RouteDecision: decision, CostQuote: &quote,
	})
	if err != nil {
		fmt.Printf("record error: %v\n", err)
		return
	}
	fmt.Printf("attempt=%s\n", attempt.ID)
	err = store.PrepareDispatch(ctx, billing.DispatchInput{TenantID: tenant, AttemptID: attempt.ID})
	fmt.Printf("prepare error: %v\n", err)
	for unwrap := err; unwrap != nil; {
		fmt.Printf("  cause: %v\n", unwrap)
		type unwrapper interface{ Unwrap() error }
		u, ok := unwrap.(unwrapper)
		if !ok {
			break
		}
		unwrap = u.Unwrap()
	}
	if be, ok := err.(*billing.Error); ok {
		fmt.Printf("code=%s\n", be.Code)
	}
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
```
