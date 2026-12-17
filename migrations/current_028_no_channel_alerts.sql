-- 041-P2: persist per-minute no-available-channel counts for alerting.
-- Only aggregated integers are stored; no tenant, key, model or request identity.

CREATE TABLE gateway_no_channel_minutes (
    instance_id TEXT NOT NULL CHECK(octet_length(instance_id) BETWEEN 1 AND 64),
    minute TIMESTAMPTZ(6) NOT NULL,
    count BIGINT NOT NULL CHECK(count >= 0),
    updated_at TIMESTAMPTZ(6) NOT NULL DEFAULT clock_timestamp() CHECK(isfinite(updated_at)),
    PRIMARY KEY(instance_id, minute),
    CHECK(minute = date_trunc('minute', minute))
);

CREATE INDEX gateway_no_channel_minutes_time ON gateway_no_channel_minutes(minute);

REVOKE ALL ON gateway_no_channel_minutes FROM PUBLIC;

CREATE OR REPLACE FUNCTION alert_parameters(k TEXT,p JSONB) RETURNS BOOLEAN LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
 IF p IS NULL OR octet_length(p::text)>512 THEN RETURN false; END IF;
 IF k='channel_quarantined' THEN RETURN p='{}'::jsonb; END IF;
 IF k='procurement_budget_low' THEN
  IF NOT alert_keys(p,ARRAY['threshold_amount','recovery_amount']) THEN RETURN false; END IF;
  IF jsonb_typeof(p->'threshold_amount') IS DISTINCT FROM 'string'
    OR jsonb_typeof(p->'recovery_amount') IS DISTINCT FROM 'string' THEN RETURN false; END IF;
  IF NOT alert_uint(p->>'threshold_amount',9223372036854775807)
    OR NOT alert_uint(p->>'recovery_amount',9223372036854775807) THEN RETURN false; END IF;
  RETURN (p->>'recovery_amount')::numeric >= (p->>'threshold_amount')::numeric;
 END IF;
 IF k IN ('customer_reconciliation_aged','procurement_unresolved_aged','cash_refund_pending_aged') THEN
  IF NOT alert_keys(p,ARRAY['minimum_age_seconds','trigger_count','recovery_count']) THEN RETURN false; END IF;
  IF EXISTS(SELECT 1 FROM jsonb_each(p) x WHERE jsonb_typeof(x.value) IS DISTINCT FROM 'string') THEN RETURN false; END IF;
  IF NOT alert_uint(p->>'minimum_age_seconds',604800) OR NOT alert_uint(p->>'trigger_count',1000)
    OR NOT alert_uint(p->>'recovery_count',999) THEN RETURN false; END IF;
  RETURN (p->>'minimum_age_seconds')::numeric>=600 AND (p->>'trigger_count')::numeric>=1
    AND (p->>'recovery_count')::numeric<(p->>'trigger_count')::numeric;
 END IF;
 IF k IN ('upstream_success_low','upstream_latency_high','upstream_usage_gap_high') THEN
  IF NOT alert_keys(p,ARRAY['trigger_bp','recovery_bp','window_seconds','min_samples','upstream_model']) THEN RETURN false; END IF;
  IF EXISTS(SELECT 1 FROM jsonb_each(p) x WHERE jsonb_typeof(x.value) IS DISTINCT FROM 'string') THEN RETURN false; END IF;
  IF NOT alert_uint(p->>'trigger_bp',10000) OR (p->>'trigger_bp')::numeric<1
   OR NOT alert_uint(p->>'recovery_bp',10000) OR (p->>'recovery_bp')::numeric<1
   OR NOT alert_uint(p->>'min_samples',10000) OR (p->>'min_samples')::numeric<20
   OR (p->>'window_seconds') NOT IN ('300','600','900') THEN RETURN false; END IF;
  IF length(p->>'upstream_model')<1 OR octet_length(p->>'upstream_model')>200
   OR EXISTS(SELECT 1 FROM regexp_matches(p->>'upstream_model','[\x00-\x1f\x7f-\x9f]','g')) THEN RETURN false; END IF;
  IF k='upstream_usage_gap_high' THEN RETURN (p->>'recovery_bp')::numeric<(p->>'trigger_bp')::numeric; END IF;
  RETURN (p->>'recovery_bp')::numeric>(p->>'trigger_bp')::numeric;
 END IF;
 IF k='no_channel_burst' THEN
  IF NOT alert_keys(p,ARRAY['window_seconds','trigger_count','recovery_count']) THEN RETURN false; END IF;
  IF EXISTS(SELECT 1 FROM jsonb_each(p) x WHERE jsonb_typeof(x.value) IS DISTINCT FROM 'string') THEN RETURN false; END IF;
  IF (p->>'window_seconds') NOT IN ('60','300','900')
   OR NOT alert_uint(p->>'trigger_count',1000000) OR (p->>'trigger_count')::numeric<1
   OR NOT alert_uint(p->>'recovery_count',999999) THEN RETURN false; END IF;
  RETURN (p->>'recovery_count')::numeric<(p->>'trigger_count')::numeric;
 END IF;
 RETURN false;
END $$;

CREATE OR REPLACE FUNCTION alert_snapshot(v JSONB) RETURNS BOOLEAN LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE k TEXT; s TEXT;
BEGIN
 IF v IS NULL OR octet_length(v::text)>1024 OR NOT alert_keys(v,ARRAY['kind','scope_type','scope_id','label','parameters']) THEN RETURN false; END IF;
 IF EXISTS(SELECT 1 FROM jsonb_each(v) x WHERE x.key<>'parameters' AND jsonb_typeof(x.value) IS DISTINCT FROM 'string') THEN RETURN false; END IF;
 k:=v->>'kind'; s:=v->>'scope_type';
 RETURN alert_id(v->>'scope_id') AND alert_label(v->>'label') AND alert_parameters(k,v->'parameters')
  AND ((k IN ('channel_quarantined','upstream_success_low','upstream_latency_high','upstream_usage_gap_high') AND s='channel')
    OR (k IN ('procurement_budget_low','procurement_unresolved_aged') AND s='procurement_account')
    OR (k IN ('customer_reconciliation_aged','cash_refund_pending_aged') AND s='tenant')
    OR (k='no_channel_burst' AND s='platform' AND v->>'scope_id'='00000000-0000-0000-0000-000000000001'));
END $$;

CREATE OR REPLACE FUNCTION alert_sample(v JSONB,k TEXT) RETURNS BOOLEAN LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE n NUMERIC; age_seconds NUMERIC; a NUMERIC; d NUMERIC; e NUMERIC; g NUMERIC;
BEGIN
 IF v IS NULL OR octet_length(v::text)>2048 OR jsonb_typeof(v) IS DISTINCT FROM 'object'
   OR jsonb_typeof(v->'kind') IS DISTINCT FROM 'string' OR (v->>'kind') IS DISTINCT FROM k
   OR jsonb_typeof(v->'as_of') IS DISTINCT FROM 'string' OR NOT alert_time(v->>'as_of') THEN RETURN false; END IF;
 IF k='channel_quarantined' THEN
  RETURN alert_keys(v,ARRAY['kind','as_of','enabled','quarantined'])
   AND jsonb_typeof(v->'enabled')='boolean' AND jsonb_typeof(v->'quarantined')='boolean';
 ELSIF k='procurement_budget_low' THEN
  IF NOT alert_keys(v,ARRAY['kind','as_of','account_state','limit_amount','held_amount','spent_amount','available_amount','currency']) THEN RETURN false; END IF;
  IF EXISTS(SELECT 1 FROM jsonb_each(v) x WHERE jsonb_typeof(x.value) IS DISTINCT FROM 'string') THEN RETURN false; END IF;
  IF (v->>'account_state') NOT IN ('active','paused') OR (v->>'currency') IS DISTINCT FROM 'CNY'
    OR NOT alert_uint(v->>'limit_amount',9223372036854775807)
    OR NOT alert_uint(v->>'held_amount',power(10::numeric,100)-1)
    OR NOT alert_uint(v->>'spent_amount',power(10::numeric,100)-1)
    OR NOT alert_signed(v->>'available_amount') THEN RETURN false; END IF;
  RETURN (v->>'available_amount')::numeric=(v->>'limit_amount')::numeric-(v->>'held_amount')::numeric-(v->>'spent_amount')::numeric;
 ELSIF k IN ('customer_reconciliation_aged','procurement_unresolved_aged','cash_refund_pending_aged') THEN
  IF NOT alert_keys(v,ARRAY['kind','as_of','minimum_age_seconds','observed_count','count_is_lower_bound','oldest_created_at','oldest_reference_id']) THEN RETURN false; END IF;
  IF jsonb_typeof(v->'minimum_age_seconds') IS DISTINCT FROM 'string'
    OR jsonb_typeof(v->'observed_count') IS DISTINCT FROM 'string'
    OR jsonb_typeof(v->'count_is_lower_bound') IS DISTINCT FROM 'boolean'
    OR NOT alert_uint(v->>'minimum_age_seconds',604800) OR NOT alert_uint(v->>'observed_count',1001) THEN RETURN false; END IF;
  n:=(v->>'observed_count')::numeric; age_seconds:=(v->>'minimum_age_seconds')::numeric;
  IF age_seconds<600 OR (v->>'count_is_lower_bound')::boolean IS DISTINCT FROM (n=1001) THEN RETURN false; END IF;
  IF n=0 THEN RETURN v->'oldest_created_at'='null'::jsonb AND v->'oldest_reference_id'='null'::jsonb; END IF;
  IF jsonb_typeof(v->'oldest_created_at') IS DISTINCT FROM 'string' OR jsonb_typeof(v->'oldest_reference_id') IS DISTINCT FROM 'string'
    OR NOT alert_time(v->>'oldest_created_at') OR NOT alert_id(v->>'oldest_reference_id') THEN RETURN false; END IF;
  RETURN (v->>'oldest_created_at')::timestamptz <= (v->>'as_of')::timestamptz-age_seconds*interval '1 second';
 ELSIF k IN ('upstream_success_low','upstream_latency_high','upstream_usage_gap_high') THEN
  IF NOT alert_keys(v,ARRAY['kind','as_of','window_seconds','attempt_count','decided_count','evidence_count','gap_count','p95_bp','value_bp']) THEN RETURN false; END IF;
  IF EXISTS(SELECT 1 FROM jsonb_each(v) x WHERE x.key<>'p95_bp' AND jsonb_typeof(x.value) IS DISTINCT FROM 'string') THEN RETURN false; END IF;
  IF (v->>'window_seconds') NOT IN ('300','600','900')
   OR NOT alert_uint(v->>'attempt_count',power(10::numeric,12)-1)
   OR NOT alert_uint(v->>'decided_count',power(10::numeric,12)-1)
   OR NOT alert_uint(v->>'evidence_count',power(10::numeric,12)-1)
   OR NOT alert_uint(v->>'gap_count',power(10::numeric,12)-1)
   OR NOT alert_uint(v->>'value_bp',10000) THEN RETURN false; END IF;
  a:=(v->>'attempt_count')::numeric; d:=(v->>'decided_count')::numeric;
  e:=(v->>'evidence_count')::numeric; g:=(v->>'gap_count')::numeric;
  IF d>a OR e>a OR g>e OR (k='upstream_success_low' AND d<>e) THEN RETURN false; END IF;
  IF k='upstream_latency_high' THEN
   IF jsonb_typeof(v->'p95_bp')='null' THEN RETURN (v->>'value_bp')='0'; END IF;
   RETURN jsonb_typeof(v->'p95_bp')='string' AND alert_uint(v->>'p95_bp',power(10::numeric,12)-1)
    AND v->>'p95_bp'=v->>'value_bp';
  END IF;
  RETURN v->'p95_bp'='null'::jsonb;
 ELSIF k='no_channel_burst' THEN
  IF NOT alert_keys(v,ARRAY['kind','as_of','window_seconds','observed_count','instance_started_at','coverage_seconds','count_is_partial']) THEN RETURN false; END IF;
  IF jsonb_typeof(v->'count_is_partial') IS DISTINCT FROM 'boolean' THEN RETURN false; END IF;
  IF (v->>'window_seconds') NOT IN ('60','300','900')
   OR NOT alert_uint(v->>'observed_count',power(10::numeric,12)-1)
   OR NOT alert_uint(v->>'coverage_seconds',900)
   OR NOT alert_time(v->>'instance_started_at') THEN RETURN false; END IF;
  RETURN (v->>'coverage_seconds')::numeric <= (v->>'window_seconds')::numeric
   AND (v->>'count_is_partial')::boolean IS DISTINCT FROM ((v->>'coverage_seconds')::numeric=(v->>'window_seconds')::numeric)
   AND (v->>'instance_started_at')::timestamptz+(v->>'coverage_seconds')::numeric*interval '1 second' <= (v->>'as_of')::timestamptz;
 END IF;
 RETURN false;
EXCEPTION WHEN OTHERS THEN RETURN false;
END $$;

CREATE OR REPLACE FUNCTION alert_decision(snapshot JSONB,sample JSONB,has_episode BOOLEAN) RETURNS TEXT LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE k TEXT:=snapshot->>'kind'; p JSONB:=snapshot->'parameters'; n NUMERIC;
BEGIN
 IF NOT alert_snapshot(snapshot) OR NOT alert_sample(sample,k) OR has_episode IS NULL THEN RETURN 'invalid'; END IF;
 IF k='channel_quarantined' THEN RETURN CASE WHEN (sample->>'quarantined')::boolean THEN 'breach' ELSE 'clear' END; END IF;
 IF k='procurement_budget_low' THEN
  n:=(sample->>'available_amount')::numeric;
  IF has_episode THEN RETURN CASE WHEN n>(p->>'recovery_amount')::numeric THEN 'clear' ELSE 'hold' END; END IF;
  RETURN CASE WHEN n<=(p->>'threshold_amount')::numeric THEN 'breach' ELSE 'hold' END;
 END IF;
 IF k='no_channel_burst' THEN
  IF (sample->>'window_seconds') IS DISTINCT FROM (p->>'window_seconds') THEN RETURN 'invalid'; END IF;
  IF (sample->>'count_is_partial')::boolean THEN RETURN 'hold'; END IF;
  n:=(sample->>'observed_count')::numeric;
  IF has_episode THEN RETURN CASE WHEN n<=(p->>'recovery_count')::numeric THEN 'clear' ELSE 'hold' END; END IF;
  RETURN CASE WHEN n>=(p->>'trigger_count')::numeric THEN 'breach' ELSE 'hold' END;
 END IF;
 IF k IN ('upstream_success_low','upstream_latency_high','upstream_usage_gap_high') THEN
  IF (sample->>'window_seconds') IS DISTINCT FROM (p->>'window_seconds') THEN RETURN 'invalid'; END IF;
  IF (sample->>'evidence_count')::numeric<(p->>'min_samples')::numeric THEN RETURN 'hold'; END IF;
  n:=(sample->>'value_bp')::numeric;
  IF has_episode THEN
   IF k='upstream_success_low' THEN RETURN CASE WHEN n>=(p->>'recovery_bp')::numeric THEN 'clear' ELSE 'hold' END; END IF;
   IF k='upstream_latency_high' THEN RETURN CASE WHEN n<=(p->>'recovery_bp')::numeric THEN 'clear' ELSE 'hold' END; END IF;
   RETURN CASE WHEN n<(p->>'recovery_bp')::numeric THEN 'clear' ELSE 'hold' END;
  END IF;
  IF k='upstream_success_low' THEN RETURN CASE WHEN n<(p->>'trigger_bp')::numeric THEN 'breach' ELSE 'hold' END; END IF;
  IF k='upstream_latency_high' THEN RETURN CASE WHEN n>(p->>'trigger_bp')::numeric THEN 'breach' ELSE 'hold' END; END IF;
  RETURN CASE WHEN n>=(p->>'trigger_bp')::numeric THEN 'breach' ELSE 'hold' END;
 END IF;
 IF (sample->>'minimum_age_seconds') IS DISTINCT FROM (p->>'minimum_age_seconds') THEN RETURN 'invalid'; END IF;
 n:=(sample->>'observed_count')::numeric;
 IF has_episode THEN RETURN CASE WHEN n<=(p->>'recovery_count')::numeric THEN 'clear' ELSE 'hold' END; END IF;
 RETURN CASE WHEN n>=(p->>'trigger_count')::numeric THEN 'breach' ELSE 'hold' END;
END $$;

DO $$ DECLARE f record; BEGIN
 FOR f IN SELECT p.oid FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname=current_schema() AND p.proname IN ('alert_parameters','alert_snapshot','alert_sample','alert_decision') LOOP
  EXECUTE format('ALTER FUNCTION %s SECURITY INVOKER',f.oid::regprocedure::text);
  EXECUTE format('ALTER FUNCTION %s SET search_path TO %I,pg_catalog,pg_temp',f.oid::regprocedure::text,current_schema());
  EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',f.oid::regprocedure::text);
 END LOOP;
END $$;
