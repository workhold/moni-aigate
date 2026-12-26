package server

const attemptFailureSQL = `(a.delivery_state='failed' OR f.protocol_outcome IN ('failed','incomplete'))`

const qualityOutcomeSQL = `CASE
    WHEN f.transport_end_reason='client_cancelled' OR f.protocol_outcome='cancelled' THEN 'cancelled'
    WHEN f.transport_end_reason='not_sent' THEN 'not_sent'
    WHEN ` + attemptFailureSQL + ` THEN 'failed'
    WHEN f.protocol_outcome='completed' THEN 'completed'
    ELSE 'unknown' END`

const attemptPendingSQL = `(r.billing_status='pending_reconciliation' OR a.delivery_state='unknown'
    OR (a.delivery_state IN ('completed','failed') AND a.cost_status='unknown'))`

const latestInnerCostsSQL = `SELECT DISTINCT ON (item.component_id) item.currency,item.basis,item.amount_micro
    FROM attempt_cost_components item
    WHERE item.tenant_id=a.tenant_id AND item.attempt_id=a.id AND item.layer='inner'
    ORDER BY item.component_id,item.revision DESC`

const qualityLatencySQL = `CASE WHEN r.streaming AND a.completed_at IS NOT NULL AND f.content_written
    AND a.first_content_at>=a.created_at THEN extract(epoch FROM (a.first_content_at-a.created_at))*1000 END`

const qualityPercentileSQL = `CASE WHEN count(latency_ms)>=50 THEN
    percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms) END`

const qualityAttemptsSQL = `SELECT a.channel_version_id,a.upstream_model,a.request_id,r.streaming,
    ` + qualityOutcomeSQL + ` AS outcome,
    ` + qualityLatencySQL + ` AS latency_ms,
    ` + attemptPendingSQL + ` OR spend.inner_gaps>0 AS pending,
    r.status='succeeded' AND EXISTS (
        SELECT 1 FROM upstream_attempts later WHERE later.tenant_id=a.tenant_id
        AND later.request_id=a.request_id AND later.sequence>a.sequence AND later.delivery_state='completed'
    ) AS recovered,
    usage.input_tokens,usage.output_tokens,
    (a.completed_at IS NOT NULL OR a.delivery_state IN ('failed','completed','unknown'))
        AND coalesce(f.transport_end_reason,'') NOT IN ('not_sent','rejected_no_consumption')
        AND usage.input_tokens IS NULL AND usage.output_tokens IS NULL AS usage_gap,
    spend.cny,spend.usd,spend.unknown_costs
FROM upstream_attempts a
JOIN request_records r ON r.id=a.request_id AND r.tenant_id=a.tenant_id
JOIN channel_versions v ON v.id=a.channel_version_id AND v.channel_id=a.channel_id
LEFT JOIN attempt_meter_snapshots meter ON meter.tenant_id=a.tenant_id AND meter.attempt_id=a.id AND meter.request_id=a.request_id
LEFT JOIN cost_versions price ON price.id=meter.cost_version_id
` + textAttemptLatestFinalizationJoinSQL + `
LEFT JOIN LATERAL (
    SELECT sum((q->>'quantity')::numeric) FILTER (WHERE q->>'dimension'='text_input_token') AS input_tokens,
           sum((q->>'quantity')::numeric) FILTER (WHERE q->>'dimension'='text_output_token') AS output_tokens
    FROM jsonb_array_elements(convert_from(f.supplier_quantities_canonical,'UTF8')::jsonb->'quantities') q
    WHERE q->>'unit'='token'
) usage ON f.supplier_usage_state='confirmed_final'
CROSS JOIN LATERAL (
    SELECT sum(amount_micro) FILTER (WHERE currency='CNY' AND basis IN ('contract','invoice')) AS cny,
           sum(amount_micro) FILTER (WHERE currency='USD' AND basis IN ('contract','invoice')) AS usd,
           count(*) FILTER (WHERE basis='unknown' OR amount_micro IS NULL) AS unknown_costs,
           count(*) FILTER (WHERE is_inner AND (basis='unknown' OR amount_micro IS NULL)) AS inner_gaps
    FROM (
        SELECT coalesce(price.currency,'CNY') AS currency,a.cost_status AS basis,a.cost_amount AS amount_micro,false AS is_inner
        UNION ALL
        SELECT component.*,true FROM (` + latestInnerCostsSQL + `) component
    ) costs
) spend
WHERE a.created_at >= (SELECT until FROM bounds)-$2::bigint * interval '1 minute'
  AND a.created_at < (SELECT until FROM bounds)
  AND ($3='' OR a.channel_id=$3) AND ($4='' OR v.channel_kind=$4)
  AND ($5='' OR a.upstream_model COLLATE "C"=$5)
  AND ($6='' OR a.channel_version_id=$6)`

const upstreamQualitySQL = `WITH bounds AS (
    SELECT statement_timestamp() AS observed_at,coalesce($1::timestamptz,date_trunc('milliseconds',statement_timestamp())) AS until
), facts AS MATERIALIZED (` + qualityAttemptsSQL + `), grouped AS (
    SELECT cv.id AS version_id,facts.upstream_model,
        jsonb_build_object(
            'attempts',count(facts.request_id),'requests',count(DISTINCT facts.request_id),
            'completed',count(*) FILTER (WHERE outcome='completed'),
            'failed',count(*) FILTER (WHERE outcome='failed'),
            'cancelled',count(*) FILTER (WHERE outcome='cancelled'),
            'not_sent',count(*) FILTER (WHERE outcome='not_sent'),
            'unknown',count(*) FILTER (WHERE outcome='unknown'),
            'pending',count(*) FILTER (WHERE pending),
            'fallback_requests',count(DISTINCT facts.request_id) FILTER (WHERE outcome='failed' AND recovered),
            'streams',count(*) FILTER (WHERE streaming),
            'latency_samples',count(latency_ms),'p95_ms',` + qualityPercentileSQL + `,
            'usage_samples',count(*) FILTER (WHERE input_tokens IS NOT NULL OR output_tokens IS NOT NULL),
            'usage_gaps',count(*) FILTER (WHERE usage_gap),
            'input_tokens',sum(input_tokens)::text,'output_tokens',sum(output_tokens)::text,
            'costs',jsonb_strip_nulls(jsonb_build_object('CNY',sum(cny)::text,'USD',sum(usd)::text)),
            'unknown_costs',coalesce(sum(unknown_costs),0)
        ) AS stats
    FROM channel_versions cv JOIN channels c ON c.id=cv.channel_id
    LEFT JOIN facts ON facts.channel_version_id=cv.id
    WHERE ($3='' OR c.id=$3) AND ($4='' OR cv.channel_kind=$4)
      AND ($6='' OR cv.id=$6)
      AND (facts.request_id IS NOT NULL OR ($5='' AND (c.current_version=cv.id OR cv.id=$6)))
    GROUP BY GROUPING SETS ((),(cv.id),(facts.upstream_model))
    HAVING grouping(facts.upstream_model)=1 OR facts.upstream_model IS NOT NULL
), versions AS (
    SELECT c.id AS channel_id,c.name AS channel_name,cv.channel_kind,c.current_version,
           cv.id AS version_id,cv.created_at AT TIME ZONE 'UTC' AS created_utc,grouped.stats
    FROM grouped JOIN channel_versions cv ON cv.id=grouped.version_id JOIN channels c ON c.id=cv.channel_id
    LIMIT $7
), models AS (
    SELECT upstream_model,stats FROM grouped WHERE upstream_model IS NOT NULL LIMIT $7
)
SELECT observed_at,until,(SELECT stats FROM grouped WHERE version_id IS NULL AND upstream_model IS NULL),
    coalesce((SELECT jsonb_agg((to_jsonb(versions)-'created_utc') ||
        jsonb_build_object('version_created_at',to_char(created_utc,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')) ORDER BY version_id) FROM versions),'[]'::jsonb),
    coalesce((SELECT jsonb_agg(to_jsonb(models) ORDER BY upstream_model COLLATE "C") FROM models),'[]'::jsonb)
FROM bounds`
