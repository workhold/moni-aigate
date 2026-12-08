ALTER TABLE credit_orders DROP CONSTRAINT credit_orders_state_check,
    ADD CONSTRAINT credit_orders_state_check CHECK (state IN ('pending','approved','rejected','withdrawn'));
ALTER TABLE refund_orders DROP CONSTRAINT refund_orders_state_check,
    ADD CONSTRAINT refund_orders_state_check CHECK (state IN ('pending','approved','rejected','withdrawn'));

CREATE TABLE wallet_order_terminations (
    tenant_id text NOT NULL REFERENCES tenants(id),
    key_digest text NOT NULL CHECK (key_digest ~ '^[0-9a-f]{64}$'),
    credit_order_id text UNIQUE REFERENCES credit_orders(id),
    refund_order_id text UNIQUE REFERENCES refund_orders(id),
    state text NOT NULL CHECK (state IN ('rejected','withdrawn')),
    terminal_actor text NOT NULL REFERENCES users(id),
    terminal_reason text NOT NULL CHECK (octet_length(terminal_reason) BETWEEN 1 AND 200
        AND terminal_reason=btrim(terminal_reason,U&' \0009\000A\000B\000C\000D\0085\00A0\1680\2000\2001\2002\2003\2004\2005\2006\2007\2008\2009\200A\2028\2029\202F\205F\3000')
        AND terminal_reason COLLATE "C" !~ U&'[\0001-\001F\007F-\009F]'),
    terminal_at timestamptz NOT NULL,
    created_xid xid8 NOT NULL,
    PRIMARY KEY (tenant_id,key_digest),
    CHECK (num_nonnulls(credit_order_id,refund_order_id)=1)
);

CREATE FUNCTION finance_order_termination_insert_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    order_state text;
    maker text;
    applicant text;
    actor_role text;
BEGIN
    IF NEW.credit_order_id IS NOT NULL THEN
        SELECT state,requester,requested_by INTO order_state,maker,applicant
        FROM credit_orders WHERE id=NEW.credit_order_id AND tenant_id=NEW.tenant_id;
    ELSE
        SELECT state,requester,requested_by INTO order_state,maker,applicant
        FROM refund_orders WHERE id=NEW.refund_order_id AND tenant_id=NEW.tenant_id;
    END IF;
    IF order_state IS DISTINCT FROM 'pending' THEN RAISE EXCEPTION 'wallet order termination requires pending order'; END IF;
    SELECT platform_role INTO actor_role FROM users WHERE id=NEW.terminal_actor AND status='active' FOR SHARE;
    IF NEW.state='withdrawn' THEN
        IF NEW.terminal_actor IS DISTINCT FROM maker OR NOT wallet_operator_role_valid(NEW.terminal_actor,'finance_operator') THEN
            RAISE EXCEPTION 'wallet order withdrawal requires maker';
        END IF;
    ELSIF actor_role IS DISTINCT FROM 'finance_approver' OR NEW.terminal_actor IN (maker,applicant) THEN
        RAISE EXCEPTION 'wallet order rejection requires independent approver';
    END IF;
    NEW.terminal_at := clock_timestamp();
    NEW.created_xid := pg_current_xact_id();
    RETURN NEW;
END $$;

CREATE TRIGGER finance_order_termination_insert_guard BEFORE INSERT ON wallet_order_terminations
FOR EACH ROW EXECUTE FUNCTION finance_order_termination_insert_guard();
CREATE TRIGGER finance_order_termination_immutable BEFORE UPDATE OR DELETE ON wallet_order_terminations
FOR EACH ROW EXECUTE FUNCTION reject_history_mutation();

CREATE FUNCTION finance_order_termination_complete() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    order_id text := coalesce(NEW.credit_order_id,NEW.refund_order_id);
    audit_action text := CASE WHEN NEW.credit_order_id IS NULL THEN 'refund.' ELSE 'credit.' END || NEW.state;
BEGIN
    IF NEW.credit_order_id IS NOT NULL THEN
        IF NOT EXISTS(SELECT 1 FROM credit_orders WHERE id=NEW.credit_order_id AND tenant_id=NEW.tenant_id AND state=NEW.state)
            OR EXISTS(SELECT 1 FROM wallet_requests WHERE linked_order_id=NEW.credit_order_id AND kind='topup' AND state<>'closed') THEN
            RAISE EXCEPTION 'credit termination or linked request incomplete';
        END IF;
    ELSIF NOT EXISTS(SELECT 1 FROM refund_orders WHERE id=NEW.refund_order_id AND tenant_id=NEW.tenant_id AND state=NEW.state) THEN
        RAISE EXCEPTION 'refund termination incomplete';
    END IF;
    IF NOT EXISTS(SELECT 1 FROM audit_events a WHERE a.tenant_scope=NEW.tenant_id AND a.actor=NEW.terminal_actor
        AND a.target=order_id AND a.action=audit_action AND a.xmin=pg_current_xact_id()::xid) THEN
        RAISE EXCEPTION 'wallet order termination audit missing';
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER finance_order_termination_complete AFTER INSERT ON wallet_order_terminations
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION finance_order_termination_complete();

REVOKE ALL ON TABLE wallet_order_terminations FROM PUBLIC;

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
 NEW.single_operator:=wallet_single_operator();
 IF NOT wallet_approval_snapshot_valid(NEW.requester,NEW.approver,NEW.requested_by) THEN RAISE EXCEPTION 'refund approval roles'; END IF;
 RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION wallet_request_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'immutable wallet request'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.state<>'open' OR NEW.linked_order_id IS NOT NULL THEN RAISE EXCEPTION 'wallet request initial state'; END IF;
  IF NOT EXISTS(SELECT 1 FROM tenants t JOIN memberships m ON m.tenant_id=t.id AND m.user_id=NEW.requested_by JOIN users u ON u.id=m.user_id WHERE t.id=NEW.tenant_id AND t.status='active' AND m.status='active' AND m.role='owner' AND u.status='active') THEN RAISE EXCEPTION 'wallet request owner required'; END IF;
  PERFORM pg_advisory_xact_lock(hashtext('wallet-request:'||NEW.tenant_id));
  IF (SELECT count(*) FROM wallet_requests WHERE tenant_id=NEW.tenant_id AND state<>'closed')>=20 THEN RAISE EXCEPTION 'wallet_request_limit'; END IF;
  RETURN NEW;
 END IF;
 IF (NEW.id,NEW.tenant_id,NEW.kind,NEW.requested_by,NEW.note,NEW.created_at) IS DISTINCT FROM (OLD.id,OLD.tenant_id,OLD.kind,OLD.requested_by,OLD.note,OLD.created_at) THEN RAISE EXCEPTION 'immutable wallet request'; END IF;
 IF OLD.state='open' AND NEW.state='linked' THEN
  IF OLD.linked_order_id IS NOT NULL OR NEW.linked_order_id IS NULL THEN RAISE EXCEPTION 'wallet request link identity'; END IF;
  IF NEW.kind='topup' AND EXISTS(SELECT 1 FROM credit_orders c WHERE c.id=NEW.linked_order_id AND c.tenant_id=NEW.tenant_id AND c.requested_by=NEW.requested_by AND c.state='pending' AND wallet_operator_role_valid(c.requester,'finance_operator')) THEN RETURN NEW; END IF;
  IF NEW.kind='cash_refund' AND EXISTS(SELECT 1 FROM cash_refund_orders r WHERE r.id=NEW.linked_order_id AND r.tenant_id=NEW.tenant_id AND r.requested_by=NEW.requested_by AND r.state='requested' AND wallet_cash_refund_actor_valid(r.maker,'finance_operator',wallet_single_operator())) THEN RETURN NEW; END IF;
  RAISE EXCEPTION 'wallet request link mismatch';
 END IF;
 IF OLD.state='open' AND NEW.state='closed' AND OLD.linked_order_id IS NULL AND NEW.linked_order_id IS NULL THEN RETURN NEW; END IF;
 IF OLD.state='linked' AND NEW.state='closed' AND NEW.linked_order_id=OLD.linked_order_id THEN
  IF NEW.kind='topup' AND EXISTS(SELECT 1 FROM credit_orders c WHERE c.id=NEW.linked_order_id AND c.tenant_id=NEW.tenant_id AND c.requested_by=NEW.requested_by AND c.state='approved' AND wallet_credit_pair_valid(c.id)) THEN RETURN NEW; END IF;
  IF NEW.kind='topup' AND EXISTS(SELECT 1 FROM credit_orders c JOIN wallet_order_terminations x ON x.credit_order_id=c.id AND x.tenant_id=c.tenant_id AND x.state=c.state
   WHERE c.id=NEW.linked_order_id AND c.tenant_id=NEW.tenant_id AND c.requested_by=NEW.requested_by AND x.created_xid=pg_current_xact_id()) THEN RETURN NEW; END IF;
  IF NEW.kind='cash_refund' AND EXISTS(SELECT 1 FROM cash_refund_orders r WHERE r.id=NEW.linked_order_id AND r.tenant_id=NEW.tenant_id AND r.requested_by=NEW.requested_by AND r.state IN ('completed','cancelled','failed') AND wallet_cash_refund_order_valid(r.id)) THEN RETURN NEW; END IF;
 END IF;
 RAISE EXCEPTION 'wallet request state transition';
END $$;

CREATE OR REPLACE FUNCTION funding_fact_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE jid TEXT; credit_state TEXT;
BEGIN
 IF TG_TABLE_NAME='credit_orders' THEN
  SELECT state,journal_id INTO credit_state,jid FROM credit_orders WHERE id=NEW.id;
  IF credit_state IN ('pending','rejected','withdrawn') THEN
   IF EXISTS(SELECT 1 FROM journals WHERE kind='credit' AND operation_id=NEW.id) OR EXISTS(SELECT 1 FROM projection_outbox WHERE kind='credited' AND operation_id=NEW.id) THEN RAISE EXCEPTION 'unapproved credit has funding'; END IF;
   RETURN NULL;
  END IF;
 ELSIF TG_TABLE_NAME='journals' THEN
  IF NEW.kind NOT IN ('credit','credit_bonus','voucher_grant','sandbox_capture','cash_refund_retire') THEN
   IF EXISTS(SELECT 1 FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.journal_id=NEW.id AND a.kind IN ('FUNDING_CLEARING','OPERATING_GRANT_CLEARING')) THEN RAISE EXCEPTION 'funding clearing requires source';END IF;
   RETURN NULL;
  END IF;jid:=NEW.id;
 ELSIF TG_TABLE_NAME='projection_outbox' THEN IF NEW.kind<>'credited' THEN RETURN NULL; END IF;SELECT id INTO jid FROM journals WHERE operation_id=NEW.operation_id;
 ELSE jid:=NEW.journal_id; END IF;
 IF jid IS NULL OR NOT funding_journal_valid(jid) THEN RAISE EXCEPTION 'funding source integrity failed'; END IF;
 RETURN NULL;
END $$;

-- Terminal rows loaded through a backup preserve their historical transaction
-- stamp. Only a newly born receipt can authorize a live state transition.
DO $$ DECLARE guard_name text; BEGIN
    FOREACH guard_name IN ARRAY ARRAY['finance_order_termination_insert_guard','finance_order_termination_complete','funding_credit_guard','refund_order_guard','wallet_request_guard','funding_fact_guard'] LOOP
        EXECUTE format('ALTER FUNCTION %I.%I() SET search_path TO %I,pg_catalog,pg_temp',current_schema(),guard_name,current_schema());
        EXECUTE format('REVOKE ALL ON FUNCTION %I.%I() FROM PUBLIC',current_schema(),guard_name);
    END LOOP;
END $$;
