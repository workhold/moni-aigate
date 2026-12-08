-- Preserve authorization at the time of each wallet action. A later role
-- change does not invalidate existing approval, journal or funding facts.

CREATE FUNCTION wallet_lock_finance_actors(first_actor text,second_actor text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM id FROM users WHERE id IN (first_actor,second_actor)
 ORDER BY (platform_role='admin') DESC,id FOR SHARE;
END $$;

CREATE OR REPLACE FUNCTION funding_credit_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable funding source'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.state<>'pending' OR NEW.approver IS NOT NULL OR NEW.journal_id IS NOT NULL OR NEW.single_operator THEN RAISE EXCEPTION 'credit initial state'; END IF;
  RETURN NEW;
 END IF;
 IF (NEW.id,NEW.tenant_id,NEW.business_ref,NEW.created_at,NEW.requested_by) IS DISTINCT FROM (OLD.id,OLD.tenant_id,OLD.business_ref,OLD.created_at,OLD.requested_by) THEN RAISE EXCEPTION 'immutable funding source'; END IF;
 IF (NEW.amount,NEW.bonus_amount,NEW.basis_kind,NEW.fiat_currency,NEW.fiat_amount,NEW.fx_note,NEW.transfer_ref,NEW.proof_ref,NEW.requester) IS DISTINCT FROM (OLD.amount,OLD.bonus_amount,OLD.basis_kind,OLD.fiat_currency,OLD.fiat_amount,OLD.fx_note,OLD.transfer_ref,OLD.proof_ref,OLD.requester) THEN RAISE EXCEPTION 'immutable funding source'; END IF;
 IF OLD.state='pending' AND NEW.state IN ('rejected','withdrawn') THEN
  IF NEW.approver IS NOT NULL OR NEW.journal_id IS NOT NULL OR NEW.single_operator
   OR NOT EXISTS(SELECT 1 FROM wallet_order_terminations x WHERE x.credit_order_id=NEW.id AND x.tenant_id=NEW.tenant_id
    AND x.state=NEW.state AND x.created_xid=pg_current_xact_id()) THEN RAISE EXCEPTION 'credit termination receipt required'; END IF;
  RETURN NEW;
 END IF;
 IF OLD.state='pending' AND NEW.state='approved' THEN
  PERFORM wallet_lock_finance_actors(NEW.requester,NEW.approver);
  NEW.single_operator:=wallet_single_operator();
  IF NOT wallet_approval_snapshot_valid(NEW.requester,NEW.approver,NEW.requested_by) THEN RAISE EXCEPTION 'credit approval roles'; END IF;
  RETURN NEW;
 END IF;
 RAISE EXCEPTION 'credit state transition';
END $$;

CREATE OR REPLACE FUNCTION refund_order_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable refund source'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.state<>'pending' OR NEW.approver IS NOT NULL OR NEW.journal_id IS NOT NULL OR NEW.single_operator THEN RAISE EXCEPTION 'refund initial state'; END IF;
  RETURN NEW;
 END IF;
 IF (NEW.id,NEW.tenant_id,NEW.settlement_id,NEW.business_ref,NEW.amount,NEW.reason,NEW.requester,NEW.requested_by,NEW.created_at) IS DISTINCT FROM (OLD.id,OLD.tenant_id,OLD.settlement_id,OLD.business_ref,OLD.amount,OLD.reason,OLD.requester,OLD.requested_by,OLD.created_at) OR OLD.state<>'pending' THEN RAISE EXCEPTION 'immutable refund source'; END IF;

 IF NEW.state IN ('rejected','withdrawn') THEN
  IF NEW.approver IS NOT NULL OR NEW.journal_id IS NOT NULL OR NEW.single_operator
   OR NOT EXISTS(SELECT 1 FROM wallet_order_terminations x WHERE x.refund_order_id=NEW.id AND x.tenant_id=NEW.tenant_id
    AND x.state=NEW.state AND x.created_xid=pg_current_xact_id()) THEN RAISE EXCEPTION 'refund termination receipt required'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.state<>'approved' THEN RAISE EXCEPTION 'refund state transition'; END IF;
 PERFORM wallet_lock_finance_actors(NEW.requester,NEW.approver);
 NEW.single_operator:=wallet_single_operator();
 IF NOT wallet_approval_snapshot_valid(NEW.requester,NEW.approver,NEW.requested_by) THEN RAISE EXCEPTION 'refund approval roles'; END IF;
 RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION wallet_cash_refund_order_transition_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'cash refund orders cannot be deleted'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.state<>'requested' OR NEW.approved_at IS NOT NULL OR NEW.coin_amount IS NOT NULL OR NEW.approver IS NOT NULL OR NEW.transfer_executor IS NOT NULL
   OR NEW.fiat_currency IS NOT NULL OR NEW.fiat_amount IS NOT NULL OR NEW.buy_rate_version_id IS NOT NULL OR NEW.refund_rate_version_id IS NOT NULL
   OR NEW.transfer_order_ref IS NOT NULL OR NEW.transfer_proof_ref IS NOT NULL OR NEW.paid_fiat_amount IS NOT NULL
   OR NEW.hold_journal_id IS NOT NULL OR NEW.retire_journal_id IS NOT NULL OR NEW.release_journal_id IS NOT NULL OR NEW.single_operator THEN
   RAISE EXCEPTION 'cash refund requested field shape';
  END IF;
  PERFORM wallet_lock_finance_actors(NEW.maker,NULL);
  IF NOT wallet_cash_refund_actor_valid(NEW.maker,'finance_operator',wallet_single_operator()) THEN RAISE EXCEPTION 'cash refund maker role'; END IF;
  IF NEW.requested_by IS NULL THEN RAISE EXCEPTION 'cash refund requester required'; END IF;
  IF NEW.requested_by<>NEW.maker AND NOT EXISTS(SELECT 1 FROM tenants t JOIN memberships m ON m.tenant_id=t.id AND m.user_id=NEW.requested_by JOIN users u ON u.id=m.user_id
   WHERE t.id=NEW.tenant_id AND t.status='active' AND m.status='active' AND m.role='owner' AND u.status='active') THEN RAISE EXCEPTION 'cash refund requester owner'; END IF;
  RETURN NEW;
 END IF;
 IF OLD.state IN ('completed','cancelled','failed') THEN
  IF (NEW.id,NEW.tenant_id,NEW.lot_id,NEW.business_ref,NEW.coin_amount,NEW.reason,NEW.state,NEW.requested_by,NEW.maker,NEW.approver,NEW.transfer_executor,NEW.fiat_currency,NEW.fiat_amount,NEW.buy_rate_version_id,NEW.refund_rate_version_id,NEW.single_operator,NEW.transfer_order_ref,NEW.transfer_proof_ref,NEW.paid_fiat_amount,NEW.approved_at,NEW.created_at)
   IS DISTINCT FROM (OLD.id,OLD.tenant_id,OLD.lot_id,OLD.business_ref,OLD.coin_amount,OLD.reason,OLD.state,OLD.requested_by,OLD.maker,OLD.approver,OLD.transfer_executor,OLD.fiat_currency,OLD.fiat_amount,OLD.buy_rate_version_id,OLD.refund_rate_version_id,OLD.single_operator,OLD.transfer_order_ref,OLD.transfer_proof_ref,OLD.paid_fiat_amount,OLD.approved_at,OLD.created_at) THEN
   RAISE EXCEPTION 'cash refund is terminal';
  END IF;
  RETURN NEW;
 END IF;
 IF NEW.state=OLD.state THEN
  IF OLD.state<>'approved' OR (NEW.approver,NEW.single_operator,NEW.approved_at,NEW.transfer_executor,NEW.transfer_order_ref,NEW.transfer_proof_ref,NEW.paid_fiat_amount,NEW.retire_journal_id,NEW.release_journal_id)
   IS DISTINCT FROM (OLD.approver,OLD.single_operator,OLD.approved_at,OLD.transfer_executor,OLD.transfer_order_ref,OLD.transfer_proof_ref,OLD.paid_fiat_amount,OLD.retire_journal_id,OLD.release_journal_id) THEN
   RAISE EXCEPTION 'cash refund same-state mutation';
  END IF;
  RETURN NEW;
 END IF;
 IF OLD.state<>'requested' AND (NEW.approver,NEW.single_operator,NEW.approved_at,NEW.hold_journal_id) IS DISTINCT FROM (OLD.approver,OLD.single_operator,OLD.approved_at,OLD.hold_journal_id) THEN RAISE EXCEPTION 'cash refund approval identity'; END IF;
 IF OLD.state IN ('approved','transfer_executed') AND NEW.state<>OLD.state
  AND (NEW.coin_amount,NEW.fiat_currency,NEW.fiat_amount,NEW.buy_rate_version_id,NEW.refund_rate_version_id) IS DISTINCT FROM (OLD.coin_amount,OLD.fiat_currency,OLD.fiat_amount,OLD.buy_rate_version_id,OLD.refund_rate_version_id) THEN RAISE EXCEPTION 'cash refund frozen amount'; END IF;
 IF OLD.state='requested' AND NEW.state='approved' THEN
  PERFORM wallet_lock_finance_actors(NEW.maker,NEW.approver);
  NEW.approved_at:=clock_timestamp();
  IF NEW.approver IS NULL OR NEW.single_operator IS DISTINCT FROM wallet_single_operator() OR NOT wallet_cash_refund_approval_valid(NEW.maker,NEW.approver,NEW.requested_by,NEW.single_operator) THEN RAISE EXCEPTION 'cash refund approval roles'; END IF;
  RETURN NEW;
 END IF;
 IF OLD.state='requested' AND NEW.state='cancelled' THEN RETURN NEW; END IF;
 IF OLD.state='approved' AND NEW.state='transfer_executed' THEN
  PERFORM wallet_lock_finance_actors(NEW.transfer_executor,NULL);
  IF NEW.transfer_executor IS NULL OR NEW.transfer_order_ref IS NULL OR NOT wallet_cash_refund_actor_valid(NEW.transfer_executor,'finance_operator',NEW.single_operator) THEN RAISE EXCEPTION 'cash refund transfer roles'; END IF;
  IF NOT NEW.single_operator AND NEW.transfer_executor=NEW.approver THEN RAISE EXCEPTION 'cash refund transfer separation'; END IF;
  IF NEW.single_operator AND NEW.transfer_executor=NEW.approver AND NOT EXISTS(SELECT 1 FROM users a JOIN users e ON e.id=NEW.transfer_executor AND e.platform_role='admin' AND e.status='active' WHERE a.id=NEW.approver AND a.platform_role='admin' AND a.status='active') THEN RAISE EXCEPTION 'cash refund single operator admin'; END IF;
  RETURN NEW;
 END IF;
 IF OLD.state='approved' AND NEW.state IN ('cancelled','failed') THEN RETURN NEW; END IF;
 IF OLD.state='transfer_executed' AND NEW.state IN ('completed','failed') THEN
  IF (NEW.transfer_executor,NEW.transfer_order_ref) IS DISTINCT FROM (OLD.transfer_executor,OLD.transfer_order_ref) THEN RAISE EXCEPTION 'cash refund transfer identity'; END IF;
  RETURN NEW;
 END IF;
 RAISE EXCEPTION 'cash refund state transition';
END $$;

CREATE OR REPLACE FUNCTION wallet_source_fact_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ok boolean; authorized boolean; refund_maker text; refund_approver text;
 refund_applicant text; refund_state text; single_snapshot boolean;
BEGIN
 CASE TG_TABLE_NAME
 WHEN 'wallet_openings' THEN SELECT EXISTS(SELECT 1 FROM funding_receipts f WHERE f.source_kind='wallet_opening' AND f.source_id=NEW.id AND wallet_opening_journal_valid(f.journal_id)) INTO ok;
 WHEN 'funding_receipts' THEN SELECT wallet_lot_valid(NEW.id) INTO ok;
 WHEN 'funding_lots' THEN SELECT wallet_lot_valid(NEW.id) INTO ok;
 WHEN 'funding_lot_balances' THEN SELECT wallet_lot_valid(NEW.lot_id) INTO ok;
 WHEN 'funding_lot_events' THEN SELECT wallet_event_valid(NEW.id) AND wallet_lot_valid(NEW.lot_id) INTO ok;
 WHEN 'cash_refund_orders' THEN SELECT wallet_cash_refund_order_valid(NEW.id) INTO ok;
 WHEN 'reservations' THEN SELECT wallet_reservation_valid(NEW.id) INTO ok;
 WHEN 'funding_reservation_lots' THEN SELECT wallet_reservation_valid(NEW.reservation_id) INTO ok;
 WHEN 'settlements' THEN SELECT wallet_settlement_valid(NEW.id) INTO ok;
 WHEN 'funding_settlement_lots' THEN SELECT wallet_settlement_valid(NEW.settlement_id) INTO ok;
 WHEN 'refund_orders' THEN SELECT wallet_refund_valid(NEW.id) INTO ok;
 WHEN 'funding_consumption_refund_lots' THEN SELECT wallet_refund_valid(NEW.refund_order_id) INTO ok;
 WHEN 'journals' THEN
  -- Only newly inserted money facts recheck roles. This check is deferred so
  -- the state transition and the final journal pointer can be written in either order.
  IF NEW.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release') THEN
   SELECT r.maker,r.approver,r.requested_by,r.state,r.single_operator
   INTO refund_maker,refund_approver,refund_applicant,refund_state,single_snapshot
   FROM cash_refund_orders r WHERE r.tenant_id=NEW.tenant_id AND r.id=NEW.reference;
   PERFORM wallet_lock_finance_actors(NEW.actor,CASE WHEN NEW.kind='cash_refund_hold' THEN refund_maker END);
   IF NEW.kind='cash_refund_hold' THEN
    authorized := NEW.actor=refund_approver AND wallet_cash_refund_approval_valid(refund_maker,refund_approver,refund_applicant,single_snapshot);
   ELSIF NEW.kind='cash_refund_release' AND refund_state='cancelled' THEN
    authorized := (NEW.actor=refund_approver AND wallet_cash_refund_actor_valid(NEW.actor,'finance_approver',single_snapshot))
       OR (NEW.actor=refund_maker AND wallet_cash_refund_actor_valid(NEW.actor,'finance_operator',single_snapshot));
   ELSE
    authorized := wallet_cash_refund_actor_valid(NEW.actor,'finance_operator',single_snapshot)
       OR wallet_cash_refund_actor_valid(NEW.actor,'finance_approver',single_snapshot);
   END IF;
   IF authorized IS DISTINCT FROM true THEN RAISE EXCEPTION 'cash refund journal actor'; END IF;
  END IF;
  SELECT wallet_journal_valid(NEW.id) INTO ok;
 WHEN 'ledger_accounts' THEN SELECT wallet_account_valid(NEW.id) INTO ok;
 ELSE ok:=false;
 END CASE;
 IF ok IS DISTINCT FROM true THEN RAISE EXCEPTION 'wallet source facts do not match'; END IF;
 RETURN NULL;
END $$;

-- The write guards validate and lock the acting accounts. Readers validate
-- the immutable approval shape, actor identities and corresponding ledger facts.

CREATE OR REPLACE FUNCTION payment_funding_journal_valid(journal_ref text) RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER AS $$
 SELECT EXISTS(SELECT 1 FROM journals j JOIN funding_receipts f ON f.journal_id=j.id
 JOIN credit_orders c ON c.id=f.source_id AND c.tenant_id=f.tenant_id AND c.id=f.parent_ref
 WHERE j.id=journal_ref AND wallet_credit_pair_valid(c.id)
 AND f.basis_kind=CASE WHEN f.source_kind='manual_bonus' THEN 'grant' ELSE c.basis_kind END AND j.currency='COIN' AND f.currency='COIN' AND f.amount>0
 AND ((f.source_kind='manual_credit' AND c.basis_kind='paid' AND (f.fiat_currency,f.fiat_amount)=(c.fiat_currency,c.fiat_amount))
  OR (f.source_kind='manual_bonus' AND c.basis_kind IN ('paid','grant') AND f.fiat_currency IS NULL AND f.fiat_amount IS NULL)
  OR (f.source_kind='manual_unknown' AND c.basis_kind='unknown' AND f.fiat_currency IS NULL AND f.fiat_amount IS NULL))
 AND (f.basis_kind<>'paid' OR f.buy_rate_version_id IS NOT NULL)
 AND ((f.source_kind='manual_credit' AND j.kind='credit' AND j.operation_id=c.id AND j.reference=c.id AND f.amount=c.amount)
  OR (f.source_kind='manual_bonus' AND j.kind='credit_bonus' AND j.operation_id<>c.id AND j.reference=c.id AND f.amount=c.bonus_amount)
  OR (f.source_kind='manual_unknown' AND j.kind='credit' AND j.operation_id=c.id AND j.reference=c.id AND f.amount=c.amount))
 AND j.actor=c.approver
 AND ((c.approver<>c.requester AND c.approver IS DISTINCT FROM c.requested_by)
  OR (c.single_operator AND c.approver=c.requester AND c.requested_by=c.approver))
 AND (SELECT count(*) FROM journal_lines l WHERE l.journal_id=j.id)=2
 AND EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.kind='AVAILABLE' AND a.tenant_id=f.tenant_id AND l.signed_delta=f.amount)
 AND EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id IS NULL
  AND a.kind=CASE WHEN f.source_kind='manual_credit' THEN 'FUNDING_CLEARING' ELSE 'OPERATING_GRANT_CLEARING' END AND l.signed_delta=-f.amount)
 AND (SELECT count(*) FROM projection_outbox o WHERE o.operation_id=j.operation_id AND o.kind='credited')=1
 AND EXISTS(SELECT 1 FROM projection_outbox o WHERE o.operation_id=j.operation_id AND o.kind='credited' AND o.tenant_id=j.tenant_id AND o.schema_version=1 AND jsonb_typeof(o.sanitized_payload->'amount')='string' AND o.sanitized_payload->>'amount'=f.amount::text))
$$;

CREATE OR REPLACE FUNCTION wallet_refund_valid(ref_ref TEXT) RETURNS BOOLEAN LANGUAGE sql STABLE SECURITY INVOKER AS $$
 SELECT EXISTS(SELECT 1 FROM refund_orders r WHERE r.id=ref_ref
 AND ((r.state<>'approved' AND NOT EXISTS(SELECT 1 FROM funding_consumption_refund_lots a WHERE a.refund_order_id=r.id)) OR
  (r.state='approved' AND (SELECT coalesce(sum(a.amount::numeric),0) FROM funding_consumption_refund_lots a WHERE a.refund_order_id=r.id)=r.amount::numeric
   AND (SELECT min(refund_index)=1 AND max(refund_index)=count(*) FROM funding_consumption_refund_lots a WHERE a.refund_order_id=r.id)
   AND NOT EXISTS(SELECT 1 FROM funding_consumption_refund_lots a WHERE a.refund_order_id=r.id AND (a.settlement_id<>r.settlement_id OR a.tenant_id<>r.tenant_id
     OR NOT EXISTS(SELECT 1 FROM funding_lot_events e WHERE e.operation_id=r.id AND e.lot_id=a.lot_id AND e.kind='refund' AND wallet_event_valid(e.id))))
   AND NOT EXISTS(SELECT 1 FROM funding_consumption_refund_lots a JOIN funding_consumption_refund_lots p ON p.refund_order_id=a.refund_order_id AND p.refund_index<a.refund_index
    WHERE a.refund_order_id=r.id AND p.allocation_index<=a.allocation_index)
   AND wallet_settlement_valid(r.settlement_id)))
 AND (r.state<>'approved' OR (r.approver<>r.requester AND r.approver IS DISTINCT FROM r.requested_by)
  OR (r.single_operator AND r.approver=r.requester AND r.requested_by=r.approver)))
$$;

CREATE OR REPLACE FUNCTION wallet_cash_refund_journal_valid(journal_ref TEXT) RETURNS BOOLEAN LANGUAGE sql STABLE SECURITY INVOKER AS $$
 SELECT EXISTS(SELECT 1 FROM journals j JOIN cash_refund_orders r ON r.id=j.reference AND r.tenant_id=j.tenant_id
 WHERE j.id=journal_ref AND j.currency='COIN' AND funding_uuid(j.operation_id) AND j.operation_id<>r.id AND j.operation_id<>r.business_ref AND r.coin_amount>0
 AND ((j.kind='cash_refund_hold' AND r.state IN ('approved','transfer_executed','completed','cancelled','failed') AND r.hold_journal_id=j.id AND j.actor=r.approver)
  OR (j.kind='cash_refund_retire' AND r.state='completed' AND r.retire_journal_id=j.id)
  OR (j.kind='cash_refund_release' AND r.state IN ('cancelled','failed') AND r.release_journal_id=j.id
   AND (r.state='failed' OR j.actor IN (r.maker,r.approver))))
 AND (SELECT count(*) FROM journal_lines l WHERE l.journal_id=j.id)=2
 AND CASE j.kind
  WHEN 'cash_refund_hold' THEN EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id=r.tenant_id AND a.kind='AVAILABLE' AND l.signed_delta=-r.coin_amount)
   AND EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id=r.tenant_id AND a.kind='REFUND_HELD' AND l.signed_delta=r.coin_amount)
  WHEN 'cash_refund_retire' THEN EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id=r.tenant_id AND a.kind='REFUND_HELD' AND l.signed_delta=-r.coin_amount)
   AND EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id IS NULL AND a.kind='FUNDING_CLEARING' AND l.signed_delta=r.coin_amount)
  ELSE EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id=r.tenant_id AND a.kind='REFUND_HELD' AND l.signed_delta=-r.coin_amount)
   AND EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=j.id AND a.tenant_id=r.tenant_id AND a.kind='AVAILABLE' AND l.signed_delta=r.coin_amount)
 END
 AND EXISTS(SELECT 1 FROM funding_lot_events e WHERE e.journal_id=j.id AND e.refund_order_id=r.id AND e.kind=CASE j.kind WHEN 'cash_refund_hold' THEN 'refund_hold' WHEN 'cash_refund_retire' THEN 'refund_retire' ELSE 'refund_release' END AND wallet_event_valid(e.id)))
$$;

CREATE OR REPLACE FUNCTION wallet_cash_refund_order_valid(order_ref TEXT) RETURNS BOOLEAN LANGUAGE sql STABLE SECURITY INVOKER AS $$
 SELECT EXISTS(SELECT 1 FROM cash_refund_orders r
 JOIN funding_lots l ON l.id=r.lot_id AND l.tenant_id=r.tenant_id AND l.refund_class='cash_original'
 JOIN funding_receipts f ON f.id=l.funding_receipt_id AND f.tenant_id=l.tenant_id AND f.basis_kind='paid'
 LEFT JOIN coin_rate_versions b ON b.id=f.buy_rate_version_id AND b.fiat_currency=f.fiat_currency
 LEFT JOIN coin_rate_versions cur ON cur.id=r.refund_rate_version_id AND cur.fiat_currency=f.fiat_currency
 WHERE r.id=order_ref AND r.requested_by IS NOT NULL
 AND (r.requested_by=r.maker OR EXISTS(SELECT 1 FROM wallet_requests w WHERE w.linked_order_id=r.id AND w.tenant_id=r.tenant_id AND w.kind='cash_refund' AND w.requested_by=r.requested_by AND w.state IN ('linked','closed')))
 AND (CASE WHEN r.state='requested' OR (r.state='cancelled' AND r.hold_journal_id IS NULL) THEN
   r.approved_at IS NULL AND r.coin_amount IS NULL AND r.approver IS NULL AND r.transfer_executor IS NULL AND r.fiat_currency IS NULL AND r.fiat_amount IS NULL
   AND r.buy_rate_version_id IS NULL AND r.refund_rate_version_id IS NULL AND r.transfer_order_ref IS NULL AND r.transfer_proof_ref IS NULL AND r.paid_fiat_amount IS NULL
   AND r.retire_journal_id IS NULL AND r.release_journal_id IS NULL AND NOT r.single_operator
  ELSE
   r.approved_at IS NOT NULL AND r.approved_at>=r.created_at AND r.coin_amount>0 AND r.coin_amount<=l.issued_amount
   AND r.fiat_currency=f.fiat_currency AND r.buy_rate_version_id=f.buy_rate_version_id AND b.id IS NOT NULL AND cur.id IS NOT NULL
   AND r.refund_rate_version_id=(SELECT x.id FROM coin_rate_versions x WHERE x.fiat_currency=f.fiat_currency AND x.effective_at<=r.approved_at ORDER BY x.effective_at DESC,x.id DESC LIMIT 1)
   AND r.fiat_amount=wallet_cash_refund_fiat_amount(r.coin_amount,f.fiat_amount,l.issued_amount,b.rate_num,b.rate_den,cur.rate_num,cur.rate_den)
   AND r.single_operator=coalesce((SELECT s.single_operator FROM wallet_operator_settings s WHERE s.created_at<=r.approved_at ORDER BY s.version DESC LIMIT 1),false)
   AND ((r.approver<>r.maker AND r.approver IS DISTINCT FROM r.requested_by)
    OR (r.single_operator AND r.approver=r.maker AND r.requested_by=r.maker))
  END)
 AND CASE r.state
  WHEN 'requested' THEN r.hold_journal_id IS NULL AND r.release_journal_id IS NULL
  WHEN 'approved' THEN r.transfer_executor IS NULL AND r.transfer_order_ref IS NULL AND r.transfer_proof_ref IS NULL AND r.paid_fiat_amount IS NULL AND r.retire_journal_id IS NULL AND r.release_journal_id IS NULL
  WHEN 'transfer_executed' THEN r.transfer_executor IS NOT NULL AND r.transfer_order_ref IS NOT NULL AND r.transfer_proof_ref IS NULL AND r.paid_fiat_amount IS NULL AND r.retire_journal_id IS NULL AND r.release_journal_id IS NULL
  WHEN 'completed' THEN r.transfer_executor IS NOT NULL AND r.transfer_order_ref IS NOT NULL AND r.transfer_proof_ref IS NOT NULL AND r.paid_fiat_amount=r.fiat_amount AND r.retire_journal_id IS NOT NULL AND r.release_journal_id IS NULL
  WHEN 'cancelled' THEN r.transfer_executor IS NULL AND r.transfer_order_ref IS NULL AND r.transfer_proof_ref IS NULL AND r.paid_fiat_amount IS NULL AND r.retire_journal_id IS NULL
  ELSE r.transfer_proof_ref IS NULL AND r.paid_fiat_amount IS NULL AND r.retire_journal_id IS NULL AND r.release_journal_id IS NOT NULL
 END
 AND NOT EXISTS(SELECT 1 FROM funding_lot_events e WHERE e.refund_order_id=r.id AND NOT wallet_event_valid(e.id))
 AND CASE WHEN r.state='requested' THEN r.hold_journal_id IS NULL AND r.retire_journal_id IS NULL AND r.release_journal_id IS NULL
   AND (SELECT count(*) FROM funding_lot_events e WHERE e.refund_order_id=r.id)=0
   AND (SELECT count(*) FROM journals j WHERE j.reference=r.id AND j.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release'))=0
  WHEN r.state IN ('approved','transfer_executed') THEN r.hold_journal_id IS NOT NULL AND r.retire_journal_id IS NULL AND r.release_journal_id IS NULL
   AND wallet_cash_refund_journal_valid(r.hold_journal_id)
   AND (SELECT count(*) FROM funding_lot_events e WHERE e.refund_order_id=r.id)=1
   AND (SELECT count(*) FROM journals j WHERE j.reference=r.id AND j.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release'))=1
  WHEN r.state='completed' THEN r.hold_journal_id IS NOT NULL AND r.retire_journal_id IS NOT NULL AND r.release_journal_id IS NULL
   AND wallet_cash_refund_journal_valid(r.hold_journal_id) AND wallet_cash_refund_journal_valid(r.retire_journal_id)
   AND (SELECT count(*) FROM funding_lot_events e WHERE e.refund_order_id=r.id)=2
   AND (SELECT count(*) FROM journals j WHERE j.reference=r.id AND j.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release'))=2
  WHEN r.state='cancelled' THEN
   (r.hold_journal_id IS NULL AND r.retire_journal_id IS NULL AND r.release_journal_id IS NULL
    AND (SELECT count(*) FROM funding_lot_events e WHERE e.refund_order_id=r.id)=0
    AND (SELECT count(*) FROM journals j WHERE j.reference=r.id AND j.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release'))=0)
   OR (r.hold_journal_id IS NOT NULL AND r.release_journal_id IS NOT NULL AND r.retire_journal_id IS NULL
    AND wallet_cash_refund_journal_valid(r.hold_journal_id) AND wallet_cash_refund_journal_valid(r.release_journal_id)
    AND (SELECT count(*) FROM funding_lot_events e WHERE e.refund_order_id=r.id)=2
    AND (SELECT count(*) FROM journals j WHERE j.reference=r.id AND j.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release'))=2)
  ELSE r.hold_journal_id IS NOT NULL AND r.release_journal_id IS NOT NULL AND r.retire_journal_id IS NULL
   AND wallet_cash_refund_journal_valid(r.hold_journal_id) AND wallet_cash_refund_journal_valid(r.release_journal_id)
   AND (SELECT count(*) FROM funding_lot_events e WHERE e.refund_order_id=r.id)=2
   AND (SELECT count(*) FROM journals j WHERE j.reference=r.id AND j.kind IN ('cash_refund_hold','cash_refund_retire','cash_refund_release'))=2
 END)
$$;

DO $$ DECLARE f record; BEGIN
 FOR f IN SELECT p.oid FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
  WHERE n.nspname=current_schema() AND p.proname IN ('wallet_lock_finance_actors','funding_credit_guard',
   'refund_order_guard','payment_funding_journal_valid','wallet_refund_valid','wallet_cash_refund_journal_valid',
   'wallet_cash_refund_order_valid','wallet_cash_refund_order_transition_guard','wallet_source_fact_guard') LOOP
  EXECUTE format('ALTER FUNCTION %s SET search_path TO %I,pg_catalog,pg_temp',f.oid::regprocedure::text,current_schema());
  EXECUTE format('REVOKE ALL ON FUNCTION %s FROM PUBLIC',f.oid::regprocedure::text);
 END LOOP;
END $$;
