ALTER TABLE financial_idempotency
 DROP CONSTRAINT financial_idempotency_operation_check,
 ADD CONSTRAINT financial_idempotency_operation_check CHECK(operation IN ('credit','refund','wallet_request','wallet_request_close','cash_refund_create','cash_refund_approve','cash_refund_execute','cash_refund_complete','cash_refund_cancel','cash_refund_fail','cash_refund_close_ineligible'));

ALTER TABLE cash_refund_orders ADD COLUMN ineligible_close_audit_id text REFERENCES audit_events(id),
 ADD CONSTRAINT cash_refund_ineligible_close_shape CHECK (ineligible_close_audit_id IS NULL OR
  (state='cancelled' AND approved_at IS NULL AND hold_journal_id IS NULL AND release_journal_id IS NULL AND retire_journal_id IS NULL));

CREATE FUNCTION cash_refund_ineligible_close_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE closing_actor text; closing_reason text;
BEGIN
 IF TG_WHEN='AFTER' THEN
  IF EXISTS(SELECT 1 FROM wallet_requests WHERE linked_order_id=NEW.id AND kind='cash_refund' AND state<>'closed') THEN
   RAISE EXCEPTION 'closed cash refund has an open linked request';
  END IF;
  RETURN NULL;
 END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.ineligible_close_audit_id IS NOT NULL THEN RAISE EXCEPTION 'unexpected cash refund close receipt'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.ineligible_close_audit_id IS NOT DISTINCT FROM OLD.ineligible_close_audit_id THEN RETURN NEW; END IF;
 IF OLD.ineligible_close_audit_id IS NOT NULL OR NEW.ineligible_close_audit_id IS NULL
    OR OLD.state<>'requested' OR NEW.state<>'cancelled' OR OLD.reason IS DISTINCT FROM NEW.reason THEN
  RAISE EXCEPTION 'invalid ineligible cash refund transition';
 END IF;
 SELECT a.actor,a.sanitized_diff->>'reason' INTO closing_actor,closing_reason FROM audit_events a
 WHERE a.id=NEW.ineligible_close_audit_id AND a.tenant_scope=OLD.tenant_id AND a.target=OLD.id
   AND a.action='cash_refund.closed_ineligible' AND a.xmin=pg_current_xact_id()::xid;
 IF closing_actor IS NULL OR closing_actor IN (OLD.maker,OLD.requested_by) OR closing_reason IS NULL
    OR octet_length(closing_reason) NOT BETWEEN 1 AND 200
    OR closing_reason<>btrim(closing_reason,U&' \0009\000A\000B\000C\000D\0085\00A0\1680\2000\2001\2002\2003\2004\2005\2006\2007\2008\2009\200A\2028\2029\202F\205F\3000')
    OR closing_reason COLLATE "C" ~ U&'[\0001-\001F\007F-\009F]' THEN
  RAISE EXCEPTION 'invalid ineligible cash refund receipt';
 END IF;
 PERFORM wallet_lock_finance_actors(OLD.maker,closing_actor);
 -- Serialize with changes to the current single-operator setting.
 PERFORM pg_advisory_xact_lock_shared(782193403);
 IF NOT EXISTS(SELECT 1 FROM users WHERE id=closing_actor AND platform_role='finance_approver' AND status='active')
    OR wallet_cash_refund_actor_valid(OLD.maker,'finance_operator',wallet_single_operator()) THEN
  RAISE EXCEPTION 'ineligible cash refund requires an independent approver and an ineligible maker';
 END IF;
 RETURN NEW;
END $$;

CREATE TRIGGER cash_refund_ineligible_close_guard BEFORE INSERT OR UPDATE OF ineligible_close_audit_id ON cash_refund_orders
FOR EACH ROW EXECUTE FUNCTION cash_refund_ineligible_close_guard();

CREATE CONSTRAINT TRIGGER cash_refund_ineligible_close_complete AFTER UPDATE ON cash_refund_orders
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (OLD.ineligible_close_audit_id IS NULL AND NEW.ineligible_close_audit_id IS NOT NULL)
EXECUTE FUNCTION cash_refund_ineligible_close_guard();

DO $$ BEGIN
 EXECUTE format('ALTER FUNCTION %I.cash_refund_ineligible_close_guard() SET search_path TO %I,pg_catalog,pg_temp',current_schema(),current_schema());
 REVOKE ALL ON FUNCTION cash_refund_ineligible_close_guard() FROM PUBLIC;
END $$;
