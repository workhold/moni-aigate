package alerts

const channelSourceSQL = `-- channel；LEFT JOIN即使源缺失也返回一行，NULL不当false。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of)
SELECT (c.id IS NOT NULL) AS source_exists,o.as_of,c.enabled,c.quarantined
FROM observed o LEFT JOIN channels c ON c.id=$1;`

const budgetSourceSQL = `-- 019登记采购预算；可负available，非供应商账户现金观察。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of)
SELECT (a.id IS NOT NULL) AS source_exists,o.as_of,a.state,a.limit_amount::text,
 a.held_amount::text,a.spent_amount::text,
 (a.limit_amount::numeric-a.held_amount-a.spent_amount)::text AS available_amount
FROM observed o LEFT JOIN procurement_accounts a ON a.id=$1;`

const customerSourceSQL = `-- 客户未决创建年龄；$2为已经验证的600..604800秒整数，不是SQL片段。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of),
eligible AS MATERIALIZED (
 SELECT r.created_at,r.request_id AS reference_id
 FROM reservations r
 WHERE r.tenant_id=$1 AND r.status='pending_reconciliation'
  AND r.created_at<=(SELECT as_of FROM observed)-$2::bigint*interval '1 second'
 ORDER BY r.created_at ASC,r.request_id COLLATE "C" ASC LIMIT 1001
), measured AS (
 SELECT count(*) AS observed_count FROM eligible
), oldest AS (
 SELECT created_at,reference_id FROM eligible
 ORDER BY created_at ASC,reference_id COLLATE "C" ASC LIMIT 1
)
SELECT EXISTS(SELECT 1 FROM tenants WHERE id=$1) AS source_exists,o.as_of,
 m.observed_count::text,(m.observed_count=1001) AS count_is_lower_bound,
 oldest.created_at,oldest.reference_id
FROM observed o CROSS JOIN measured m LEFT JOIN oldest ON true;`

const noChannelSourceSQL = `-- 无可用渠道：只读当前实例在完整分钟内的持久计数。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of),
bounds AS (
  SELECT o.as_of,date_trunc('minute',o.as_of) AS upper_minute,$2::timestamptz AS started_at FROM observed o
), totals AS (
  SELECT coalesce(sum(m.count),0)::text AS observed_count
  FROM gateway_no_channel_minutes m
  WHERE m.instance_id=$1 AND m.minute >= (SELECT upper_minute FROM bounds)-$3::bigint*interval '1 second'
    AND m.minute < (SELECT upper_minute FROM bounds)
)
SELECT true,b.as_of,t.observed_count,b.started_at,
  floor(extract(epoch FROM (b.as_of-b.started_at)))::text AS coverage_seconds
FROM bounds b CROSS JOIN totals t;`

const procurementSourceSQL = `-- 采购未决创建年龄；独立于客户24h释放。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of),
eligible AS MATERIALIZED (
 SELECT r.created_at,r.attempt_id AS reference_id
 FROM procurement_reservations r
 WHERE r.account_id=$1 AND r.state IN ('unknown','disputed')
  AND r.created_at<=(SELECT as_of FROM observed)-$2::bigint*interval '1 second'
 ORDER BY r.created_at ASC,r.attempt_id COLLATE "C" ASC LIMIT 1001
), measured AS (
 SELECT count(*) AS observed_count FROM eligible
), oldest AS (
 SELECT created_at,reference_id FROM eligible
 ORDER BY created_at ASC,reference_id COLLATE "C" ASC LIMIT 1
)
SELECT EXISTS(SELECT 1 FROM procurement_accounts WHERE id=$1) AS source_exists,o.as_of,
 m.observed_count::text,(m.observed_count=1001) AS count_is_lower_bound,
 oldest.created_at,oldest.reference_id
FROM observed o CROSS JOIN measured m LEFT JOIN oldest ON true;`

const cashRefundSourceSQL = `-- 现金退款批准后待处理年龄；approved_at不可回改，终态不参与。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of),
eligible AS MATERIALIZED (
 SELECT r.approved_at,r.id AS reference_id
 FROM cash_refund_orders r
 WHERE r.tenant_id=$1 AND r.state IN ('approved','transfer_executed')
  AND r.approved_at<=(SELECT as_of FROM observed)-$2::bigint*interval '1 second'
 ORDER BY r.approved_at ASC,r.id COLLATE "C" ASC LIMIT 1001
), measured AS (
 SELECT count(*) AS observed_count FROM eligible
), oldest AS (
 SELECT approved_at,reference_id FROM eligible
 ORDER BY approved_at ASC,reference_id COLLATE "C" ASC LIMIT 1
)
SELECT EXISTS(SELECT 1 FROM tenants WHERE id=$1) AS source_exists,o.as_of,
 m.observed_count::text,(m.observed_count=1001) AS count_is_lower_bound,
 oldest.approved_at,oldest.reference_id
FROM observed o CROSS JOIN measured m LEFT JOIN oldest ON true;`

const qualitySourceSQL = `-- 上游质量告警源；口径与 server.upstreamQualitySQL 保持一致。
WITH observed AS MATERIALIZED (SELECT clock_timestamp()::timestamptz(6) AS as_of),
samples AS MATERIALIZED (
 SELECT a.request_id,
  CASE WHEN f.transport_end_reason='client_cancelled' OR f.protocol_outcome='cancelled' THEN 'cancelled'
       WHEN f.transport_end_reason='not_sent' THEN 'not_sent'
       WHEN a.delivery_state='failed' OR f.protocol_outcome IN ('failed','incomplete') THEN 'failed'
       WHEN f.protocol_outcome='completed' THEN 'completed' ELSE 'unknown' END AS outcome,
  CASE WHEN r.streaming AND a.completed_at IS NOT NULL AND f.content_written
       AND a.first_content_at>=a.created_at THEN extract(epoch FROM (a.first_content_at-a.created_at))*1000 END AS latency_ms,
  usage.input_tokens IS NULL AND usage.output_tokens IS NULL AS usage_missing,
  (a.completed_at IS NOT NULL OR a.delivery_state IN ('failed','completed','unknown'))
   AND coalesce(f.transport_end_reason,'') NOT IN ('not_sent','rejected_no_consumption') AS possibly_consumed
 FROM upstream_attempts a
 JOIN request_records r ON r.id=a.request_id AND r.tenant_id=a.tenant_id
 JOIN channel_versions v ON v.id=a.channel_version_id AND v.channel_id=a.channel_id
 LEFT JOIN LATERAL (
  SELECT x.protocol_outcome,x.transport_end_reason,x.content_written,x.supplier_usage_state,x.supplier_quantities_canonical
  FROM finalization_records x WHERE x.tenant_id=a.tenant_id AND x.request_id=a.request_id AND x.attempt_id=a.id
  ORDER BY x.created_at DESC,x.id COLLATE "C" DESC LIMIT 1
 ) f ON true
 LEFT JOIN LATERAL (
  SELECT sum((q->>'quantity')::numeric) FILTER (WHERE q->>'dimension'='text_input_token') AS input_tokens,
         sum((q->>'quantity')::numeric) FILTER (WHERE q->>'dimension'='text_output_token') AS output_tokens
  FROM jsonb_array_elements(convert_from(f.supplier_quantities_canonical,'UTF8')::jsonb->'quantities') q
  WHERE q->>'unit'='token'
 ) usage ON f.supplier_usage_state='confirmed_final'
 WHERE a.channel_version_id=$1 AND a.upstream_model COLLATE "C"=$2
  AND a.created_at >= (SELECT as_of FROM observed)-$3::bigint * interval '1 second'
  AND a.created_at < (SELECT as_of FROM observed)
), aggregated AS (
 SELECT count(*) AS attempts,
  count(*) FILTER (WHERE outcome='completed') AS completed,
  count(*) FILTER (WHERE outcome IN ('completed','failed')) AS decided,
  count(latency_ms) AS latency_samples,
  CASE WHEN count(latency_ms)>=50 THEN percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms) END AS p95_ms,
  count(*) FILTER (WHERE possibly_consumed AND usage_missing) AS gaps,
  count(*) FILTER (WHERE possibly_consumed) AS consumable
 FROM samples
)
SELECT (v.id IS NOT NULL) AS source_exists,o.as_of,a.attempts::text,a.completed::text,a.decided::text,
 a.latency_samples::text,a.gaps::text,a.consumable::text,a.p95_ms
FROM observed o
LEFT JOIN channel_versions v ON v.id=$1
CROSS JOIN aggregated a;`
