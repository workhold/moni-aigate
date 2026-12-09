package operations

import (
	"testing"

	"github.com/moni-ai/moni-aigate/internal/billing"
)

func TestCashRefundCloseRestrictedRoleAndLinkedRequestGuard(t *testing.T) {
	f := fundingOperationsDB(t)
	store := billing.New(f.app)
	credit := fundingApproveCredit(t, f, "cash-refund-close")
	var lot string
	if err := f.app.QueryRow(f.ctx, `SELECT id FROM funding_lots WHERE tenant_id=$1 AND source_id=$2`, f.tenant, credit.ID).Scan(&lot); err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateWalletRequest(f.ctx, billing.WalletRequestInput{TenantID: f.tenant, ActorID: f.user, Kind: "cash_refund", Note: "linked cash refund", IdempotencyKey: "linked-close", RequestHMAC: "linked-close-digest"})
	if err != nil {
		t.Fatal(err)
	}
	order, err := store.CreateCashRefund(f.ctx, billing.CashRefundCreateInput{TenantID: f.tenant, ActorID: f.operator, LotID: lot, BusinessRef: "cash:restricted-close", Reason: "original reason", RequestID: request.ID, IdempotencyKey: "cash-close-order", RequestHMAC: "cash-close-order-digest"})
	if err != nil {
		t.Fatal(err)
	}

	const insertAudit = `INSERT INTO audit_events(actor,tenant_scope,action,target,sanitized_diff)
	 VALUES($1,$2,'cash_refund.closed_ineligible',$3,jsonb_build_object('reason','verified departure')) RETURNING id`
	const attachAudit = `UPDATE cash_refund_orders SET state='cancelled',ineligible_close_audit_id=$2 WHERE id=$1`
	tryClose := func(actor string, refuseAtCommit bool) {
		t.Helper()
		tx, err := f.app.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(f.ctx)
		var id string
		if err = tx.QueryRow(f.ctx, insertAudit, actor, f.tenant, order.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(f.ctx, attachAudit, order.ID, id)
		if !refuseAtCommit {
			fundingRequireSQLState(t, err, "P0001")
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		fundingRequireSQLState(t, tx.Commit(f.ctx), "P0001")
	}
	tryClose(f.approver, false)
	if _, err = f.owner.Exec(f.ctx, `UPDATE users SET status='suspended' WHERE id=$1`, f.operator); err != nil {
		t.Fatal(err)
	}
	tryClose(f.operator, false)
	tryClose(f.approver, true)
	_, err = f.projection.Exec(f.ctx, attachAudit, order.ID, "unused-receipt")
	fundingRequireSQLState(t, err, "42501")
	result, err := store.CloseIneligibleCashRefund(f.ctx, billing.CashRefundActionInput{TenantID: f.tenant, OrderID: order.ID, ActorID: f.approver, Reason: "verified departure", IdempotencyKey: "close", RequestHMAC: "close-digest"})
	if err != nil || result.IneligibleClosedBy != f.approver || result.State != "cancelled" {
		t.Fatalf("restricted close: %+v %v", result, err)
	}
	_, err = f.app.Exec(f.ctx, `UPDATE cash_refund_orders SET ineligible_close_audit_id=NULL WHERE id=$1`, order.ID)
	fundingRequireSQLState(t, err, "P0001")
}
