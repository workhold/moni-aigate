package billing

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func (s *Store) CloseIneligibleCashRefund(ctx context.Context, in CashRefundActionInput) (CashRefundOrder, error) {
	var result CashRefundOrder
	if !validCashRefundAction(in) || !validWalletOperatorReason(in.Reason) {
		return result, fail("invalid_cash_refund", "a valid closing reason is required")
	}
	err := s.cashRefundTransaction(ctx, func(tx pgx.Tx) error {
		order, err := cashRefundOrderRow(ctx, tx, in.TenantID, in.OrderID, true)
		if err != nil {
			return err
		}
		if in.ActorID == order.Maker || in.ActorID == order.RequestedBy {
			return fail("forbidden", "independent finance approver required")
		}
		if _, err = tx.Exec(ctx, `SELECT wallet_lock_finance_actors($1,$2)`, order.Maker, in.ActorID); err != nil {
			return err
		}
		if err = role(ctx, tx, in.ActorID, "finance_approver"); err != nil {
			return err
		}
		if replay, found, err := cashRefundReplay(ctx, tx, in, "cash_refund_close_ineligible"); err != nil {
			return err
		} else if found {
			result = replay
			return nil
		}
		if order.State != "requested" || order.HoldJournalID != "" || order.ApprovedAt != nil {
			return fail("cash_refund_state_conflict", "only unfrozen cash refunds awaiting approval can be closed")
		}
		// Share the setting writer's lock through the transaction. Account locks
		// precede it here and in the database guard.
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(782193403)`); err != nil {
			return err
		}
		var makerEligible bool
		if err = tx.QueryRow(ctx, `SELECT wallet_cash_refund_actor_valid($1,'finance_operator',wallet_single_operator())`, order.Maker).Scan(&makerEligible); err != nil {
			return err
		}
		if makerEligible {
			return fail("cash_refund_maker_eligible_conflict", "the original maker is currently eligible")
		}
		var auditID string
		if err = tx.QueryRow(ctx, `INSERT INTO audit_events(actor,tenant_scope,action,target,sanitized_diff)
			VALUES($1,$2,'cash_refund.closed_ineligible',$3,jsonb_build_object('reason',$4::text)) RETURNING id`,
			in.ActorID, in.TenantID, in.OrderID, in.Reason).Scan(&auditID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE cash_refund_orders SET state='cancelled',ineligible_close_audit_id=$3
			WHERE tenant_id=$1 AND id=$2 AND state='requested'`, in.TenantID, in.OrderID, auditID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fail("cash_refund_state_conflict", "cash refund state changed before closure")
		}
		if err = closeCashRefundRequestTx(ctx, tx, order, in.ActorID); err != nil {
			return err
		}
		result, err = cashRefundOrderRow(ctx, tx, in.TenantID, in.OrderID, false)
		return err
	})
	if err != nil {
		return CashRefundOrder{}, err
	}
	return result, nil
}
