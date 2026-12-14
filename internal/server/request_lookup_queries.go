package server

const textRequestLookupSQL = `SELECT t.name,r.model_id,m.public_name,r.protocol,r.execution_kind,r.profile_version,r.status,r.billing_status,r.created_at,
 r.route_revision::text,f.protocol_outcome,f.transport_end_reason,f.delivery_stage,f.source,
 CASE WHEN v.id IS NOT NULL THEN jsonb_build_object('id',v.id,'status',v.status,'amount',v.amount::text,'deadline',v.deadline) END,
 CASE WHEN st.id IS NOT NULL THEN jsonb_build_object('id',st.id,'status',st.status,'reason',st.reason,'charged_amount',st.charged_amount::text,
  'refunded_amount',st.refunded_amount::text,'raw_amount',st.raw_retail_amount::text,'waived_amount',st.waived_retail_amount::text,
  'released_amount',CASE WHEN v.id IS NOT NULL THEN (v.amount-st.charged_amount)::text END,'created_at',st.created_at) END,
 CASE WHEN f.id IS NOT NULL THEN jsonb_build_object('status',f.retail_usage_state,'quantities',COALESCE(retail.quantities,provisional.quantities)) END,
 CASE WHEN x.id IS NOT NULL THEN jsonb_build_object('id',x.id,'state',x.state,'deadline',v.deadline) END
 FROM request_records r JOIN tenants t ON t.id=r.tenant_id JOIN models m ON m.id=r.model_id
 LEFT JOIN reservations v ON v.tenant_id=r.tenant_id AND v.request_id=r.id
 LEFT JOIN settlements st ON st.tenant_id=r.tenant_id AND st.request_id=r.id
 LEFT JOIN finalization_records f ON f.tenant_id=r.tenant_id AND f.request_id=r.id AND f.id=r.latest_finalization_id
 LEFT JOIN reconciliation_cases x ON x.tenant_id=r.tenant_id AND x.request_id=r.id
 LEFT JOIN LATERAL (
  SELECT jsonb_agg(jsonb_build_object('dimension',q.value->>'dimension','unit',q.value->>'unit','quantity',q.value->>'quantity') ORDER BY q.ord) AS quantities
  FROM jsonb_array_elements(convert_from(f.retail_quantities_canonical,'UTF8')::jsonb->'quantities') WITH ORDINALITY AS q(value,ord)
 ) retail ON f.retail_usage_state='confirmed_final'
 LEFT JOIN LATERAL (
  SELECT jsonb_agg(jsonb_build_object('dimension',q.dimension,'unit',q.unit,'quantity',q.quantity::text) ORDER BY q.dimension COLLATE "C") AS quantities
  FROM metering_events e JOIN meter_event_quantities q ON q.tenant_id=e.tenant_id AND q.event_id=e.id
  JOIN meter_schema_dimensions d ON d.schema_id=e.schema_id AND d.dimension=q.dimension AND d.unit=q.unit AND d.retail
  WHERE f.retail_usage_state='provisional' AND e.id=f.event_id AND e.tenant_id=r.tenant_id AND e.request_id=r.id
  AND q.status='provisional' AND q.quantity IS NOT NULL
 ) provisional ON true
 WHERE r.id=$1 AND r.tenant_id=$2`

const textAttemptLatestFinalizationJoinSQL = ` LEFT JOIN LATERAL (
  SELECT x.id,x.event_id,x.supplier_usage_state,x.supplier_quantities_canonical,x.protocol_outcome,x.transport_end_reason,x.delivery_stage,x.content_written
  FROM finalization_records x WHERE x.tenant_id=a.tenant_id AND x.request_id=a.request_id AND x.attempt_id=a.id
  ORDER BY x.created_at DESC,x.id COLLATE "C" DESC LIMIT 1
 ) f ON true `

const textRequestAttemptsSQL = `SELECT a.id,a.sequence,a.channel_id,c.name,a.channel_version_id,cv.channel_kind,cv.integration_mode,
 d.selected_physical_model_id,a.upstream_model,a.delivery_state,a.created_at,f.protocol_outcome,f.transport_end_reason,f.delivery_stage,
 CASE WHEN f.id IS NOT NULL THEN jsonb_build_object('status',f.supplier_usage_state,'quantities',COALESCE(supplier.quantities,provisional.quantities)) END,
 jsonb_build_object('status',a.cost_status,'amount',a.cost_amount::text,
 'currency',CASE WHEN a.cost_amount IS NULL THEN NULL ELSE COALESCE(price.currency,'CNY') END,
 'source',CASE WHEN a.latest_cost_correction_id IS NOT NULL THEN 'correction' WHEN a.latest_cost_finalization_id IS NOT NULL THEN 'finalization' END),
 COALESCE(inner_cost.components,'[]'::jsonb)
 FROM upstream_attempts a
 JOIN channels c ON c.id=a.channel_id
 JOIN channel_versions cv ON cv.id=a.channel_version_id AND cv.channel_id=a.channel_id
 LEFT JOIN route_decisions d ON d.tenant_id=a.tenant_id AND d.request_id=a.request_id AND d.attempt_id=a.id
 LEFT JOIN attempt_meter_snapshots meter ON meter.tenant_id=a.tenant_id AND meter.attempt_id=a.id AND meter.request_id=a.request_id
 LEFT JOIN cost_versions price ON price.id=meter.cost_version_id
 ` + textAttemptLatestFinalizationJoinSQL + `
 LEFT JOIN LATERAL (
  SELECT jsonb_agg(jsonb_build_object('dimension',q.value->>'dimension','unit',q.value->>'unit','quantity',q.value->>'quantity') ORDER BY q.ord) AS quantities
  FROM jsonb_array_elements(convert_from(f.supplier_quantities_canonical,'UTF8')::jsonb->'quantities') WITH ORDINALITY AS q(value,ord)
 ) supplier ON f.supplier_usage_state='confirmed_final'
 LEFT JOIN LATERAL (
  SELECT jsonb_agg(jsonb_build_object('dimension',q.dimension,'unit',q.unit,'quantity',q.quantity::text) ORDER BY q.dimension COLLATE "C") AS quantities
  FROM metering_events e JOIN meter_event_quantities q ON q.tenant_id=e.tenant_id AND q.event_id=e.id
  JOIN meter_schema_dimensions d ON d.schema_id=e.schema_id AND d.dimension=q.dimension AND d.unit=q.unit AND d.supplier
  WHERE f.supplier_usage_state='provisional' AND e.id=f.event_id AND e.tenant_id=a.tenant_id AND e.request_id=a.request_id AND e.attempt_id=a.id
  AND q.status='provisional' AND q.quantity IS NOT NULL
 ) provisional ON true
 LEFT JOIN LATERAL (
  SELECT jsonb_agg(jsonb_build_object('id',x.id,'currency',x.currency,
   'status',x.basis,'amount',x.amount_micro::text,'revision',x.revision::text,'as_of',x.as_of) ORDER BY x.component_id COLLATE "C") AS components
  FROM (SELECT DISTINCT ON (k.component_id) k.id,k.component_id,k.currency,k.basis,k.amount_micro,k.revision,k.as_of
   FROM attempt_cost_components k WHERE k.tenant_id=a.tenant_id AND k.attempt_id=a.id AND k.layer='inner'
   ORDER BY k.component_id,k.revision DESC) x
 ) inner_cost ON true
 WHERE a.request_id=$1 AND a.tenant_id=$2 ORDER BY a.sequence,a.id COLLATE "C"`

const mediaRequestLookupSQL = `SELECT t.name,q.model_key,q.model_key,q.operation,
 CASE WHEN q.operation='video_generation' THEN 'asynchronous' ELSE 'synchronous' END,
 q.profile_version,q.state,COALESCE(st.status,q.state),q.created_at,NULL::text,NULL::text,NULL::text,NULL::text,o.source,
 CASE WHEN v.id IS NOT NULL THEN jsonb_build_object('id',v.id,'status',v.status,'amount',v.amount::text,'deadline',v.deadline) END,
 CASE WHEN st.id IS NOT NULL THEN jsonb_build_object('id',st.id,'status',st.status,'reason',st.reason,'charged_amount',st.charged_amount::text,
  'refunded_amount',NULL,'raw_amount',st.raw_amount::text,'waived_amount',NULL,'released_amount',st.released_amount::text,'created_at',st.created_at) END,
 CASE WHEN o.id IS NOT NULL THEN jsonb_build_object('status',o.usage_state,'quantities',
  CASE WHEN o.usage_state='confirmed_final' THEN jsonb_build_array(jsonb_build_object('dimension',p.unit,'unit',p.unit,'quantity',o.quantity::text)) END) END,
 NULL::jsonb
 FROM media_requests q JOIN tenants t ON t.id=q.tenant_id
 JOIN media_model_profiles p ON p.model_key=q.model_key AND p.operation=q.operation AND p.profile_version=q.profile_version
 LEFT JOIN media_reservations v ON v.tenant_id=q.tenant_id AND v.request_id=q.id
 LEFT JOIN media_settlements st ON st.tenant_id=q.tenant_id AND st.request_id=q.id
 LEFT JOIN LATERAL (
  SELECT x.id,x.source,x.usage_state,x.quantity FROM media_observations x
  WHERE x.tenant_id=q.tenant_id AND x.request_id=q.id AND (st.id IS NULL OR x.attempt_id=st.attempt_id)
  ORDER BY x.created_at DESC,x.id COLLATE "C" DESC LIMIT 1
 ) o ON true
 WHERE q.id=$1 AND q.tenant_id=$2`

const mediaRequestAttemptsSQL = `SELECT a.id,(row_number() OVER (ORDER BY a.created_at,a.id COLLATE "C"))::integer,
 NULL::text,NULL::text,NULL::text,NULL::text,NULL::text,NULL::text,NULL::text,
 a.delivery_state,a.created_at,NULL::text,NULL::text,NULL::text,
 CASE WHEN o.id IS NOT NULL THEN jsonb_build_object('status',o.usage_state,'quantities',
  CASE WHEN o.usage_state='confirmed_final' THEN jsonb_build_array(jsonb_build_object('dimension',p.unit,'unit',p.unit,'quantity',o.quantity::text)) END) END,
 jsonb_build_object('status',CASE WHEN st.supplier_cost_status='known' THEN 'contract' ELSE 'unknown' END,
  'amount',st.supplier_cost_amount::text,'currency',CASE WHEN st.supplier_cost_amount IS NOT NULL THEN 'CNY' END,
  'source',CASE WHEN st.id IS NOT NULL THEN 'settlement' END), '[]'::jsonb
 FROM media_attempts a JOIN media_requests q ON q.tenant_id=a.tenant_id AND q.id=a.request_id
 JOIN media_model_profiles p ON p.model_key=q.model_key AND p.operation=q.operation AND p.profile_version=q.profile_version
 LEFT JOIN media_observations o ON o.tenant_id=a.tenant_id AND o.request_id=a.request_id AND o.attempt_id=a.id
 LEFT JOIN media_settlements st ON st.tenant_id=a.tenant_id AND st.request_id=a.request_id AND st.attempt_id=a.id
 WHERE a.request_id=$1 AND a.tenant_id=$2 ORDER BY a.created_at,a.id COLLATE "C"`
