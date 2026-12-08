package billing

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestPostgresCashRefundRoleChangePreservesFactsAndAllowsCurrentActors(t *testing.T) {
	f := fundingFixture(t)
	lot := refundBucketOnlyLot(t, f)
	order := approveCashRefundForTest(t, f, createCashRefundForTest(t, f, lot, "cash-refund:role-change"))
	replacementOperator, replacementApprover := uuid.NewString(), uuid.NewString()
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO users(id,email,password_hash,platform_role) VALUES
		($1,'role-history-operator@funding.test','fixture','finance_operator'),
		($2,'role-history-approver@funding.test','fixture','finance_approver')`, replacementOperator, replacementApprover); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE users SET platform_role='none' WHERE id IN ($1,$2)`, f.operator, f.approver); err != nil {
		t.Fatal(err)
	}
	refundBucketBalanced(t, f)

	// A direct SQL writer may attach the final journal after the state update.
	// An unauthorized actor must still be rejected by the deferred money guard.
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	if _, err = tx.Exec(f.ctx, `UPDATE cash_refund_orders SET state='failed' WHERE id=$1`, order.ID); err != nil {
		t.Fatal(err)
	}
	bucket := refundBucketOrder{id: order.ID, lot: lot, amount: int64(*order.CoinAmount)}
	release := refundBucketRelease(t, f, tx, bucket, 3)
	if release == "" {
		t.Fatal("could not construct release fixture")
	}
	refundBucketSetPointer(t, f, tx, bucket, "release_journal_id", release)
	var pgErr *pgconn.PgError
	if err = tx.Commit(f.ctx); !errors.As(err, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != "cash refund journal actor" {
		t.Fatalf("unauthorized release was not rejected by the journal guard: %v", err)
	}
	refundBucketBalanced(t, f)

	execute := cashRefundActionForTest(order, f.operator)
	execute.TransferOrderRef = "transfer:role-change"
	_, err = f.store.ExecuteCashRefund(f.ctx, execute)
	var denied *Error
	if !errors.As(err, &denied) || denied.Code != "forbidden" {
		t.Fatalf("former operator could execute: %v", err)
	}
	execute.ActorID = replacementOperator
	executed, err := f.store.ExecuteCashRefund(f.ctx, execute)
	if err != nil || executed.State != "transfer_executed" || executed.TransferExecutor != replacementOperator || executed.Approver != order.Approver {
		t.Fatalf("replacement execution did not retain original approval: state=%v err=%v", executed.State, err)
	}
	complete := cashRefundActionForTest(executed, replacementApprover)
	complete.TransferProofRef = "proof:role-change"
	complete.PaidFiatAmount = executed.FiatAmount
	completed, err := f.store.CompleteCashRefund(f.ctx, complete)
	if err != nil || completed.State != "completed" || completed.HoldJournalID != order.HoldJournalID {
		t.Fatalf("replacement completion did not preserve the original hold: state=%v err=%v", completed.State, err)
	}
	if _, err = f.pool.Exec(f.ctx, `UPDATE users SET status='suspended' WHERE id=$1`, replacementApprover); err != nil {
		t.Fatal(err)
	}
	refundBucketBalanced(t, f)
}

func TestPostgresSingleOperatorFundingHistorySurvivesAdminDemotion(t *testing.T) {
	f := fundingFixture(t)
	credit, err := f.store.CreateCredit(f.ctx, creditInputForTest(f.tenant, f.admin, "single-role-history", 20, 0, "paid", 20))
	if err != nil {
		t.Fatal(err)
	}
	credit, err = f.store.ApproveCredit(f.ctx, ApprovalInput{TenantID: f.tenant, OrderID: credit.ID, ActorID: f.admin})
	if err != nil || !credit.SingleOperator {
		t.Fatalf("single operator credit: %v", err)
	}
	reservation := f.reserve(t)
	f.final(t, reservation, confirmed(), "completed", "done", "none", false)
	settlement, err := f.store.Settle(f.ctx, SettleInput{TenantID: f.tenant, RequestID: reservation.RequestID})
	if err != nil {
		t.Fatal(err)
	}
	ref := uuid.NewString()
	reimbursement, err := f.store.CreateRefund(f.ctx, RefundInput{
		TenantID: f.tenant, ActorID: f.admin, SettlementID: settlement.ID, BusinessRef: ref,
		Reason: "single operator role history", Amount: 10, IdempotencyKey: ref, RequestHMAC: ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	reimbursement, err = f.store.ApproveRefund(f.ctx, ApprovalInput{TenantID: f.tenant, OrderID: reimbursement.ID, ActorID: f.admin})
	if err != nil || !reimbursement.SingleOperator {
		t.Fatalf("single operator consumption refund: %v", err)
	}
	if _, err = f.pool.Exec(f.ctx, `UPDATE users SET platform_role='none' WHERE id=$1`, f.admin); err != nil {
		t.Fatal(err)
	}
	refundBucketBalanced(t, f)
	check, err := f.store.VerifyLedger(f.ctx, Query{TenantID: f.tenant})
	if err != nil || !check.Balanced {
		t.Fatalf("admin demotion changed ledger validation: %+v %v", check, err)
	}
}
