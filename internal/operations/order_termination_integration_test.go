package operations

import (
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/billing"
)

func TestWalletOrderTerminationRestrictedRoleAndApprovalRace(t *testing.T) {
	fixture := operationDB(t)
	store := billing.New(fixture.app)
	request, err := store.CreateWalletRequest(fixture.ctx, billing.WalletRequestInput{
		TenantID: fixture.tenant, ActorID: fixture.user, Kind: "topup", Note: "restricted fixture", IdempotencyKey: uuid.NewString(), RequestHMAC: "topup-fixture-digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	credit, err := store.CreateCredit(fixture.ctx, billing.CreditInput{
		TenantID: fixture.tenant, ActorID: fixture.operator, RequestID: request.ID,
		Amount: 1000, BasisKind: "paid", FiatCurrency: "CNY", FiatAmount: 1000,
		BusinessRef: "bank:terminal-restricted", ProofRef: "proof:terminal-restricted", IdempotencyKey: uuid.NewString(), RequestHMAC: "credit-fixture-digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	key := fixture.secrets.Digest("fixture termination identity")
	_, err = fixture.app.Exec(fixture.ctx, `UPDATE credit_orders SET state='rejected' WHERE id=$1`, credit.ID)
	fundingRequireSQLState(t, err, "P0001")
	_, err = fixture.app.Exec(fixture.ctx, `UPDATE wallet_order_terminations SET terminal_reason='altered' WHERE false`)
	fundingRequireSQLState(t, err, "42501")
	_, err = fixture.projection.Exec(fixture.ctx, `SELECT * FROM wallet_order_terminations`)
	fundingRequireSQLState(t, err, "42501")
	insertReceipt := `INSERT INTO wallet_order_terminations(tenant_id,key_digest,credit_order_id,state,terminal_actor,terminal_reason) VALUES($1,$2,$3,'rejected',$4,'restricted fixture')`
	_, err = fixture.app.Exec(fixture.ctx, insertReceipt, fixture.tenant, key, credit.ID, fixture.operator)
	fundingRequireSQLState(t, err, "P0001")
	_, err = fixture.app.Exec(fixture.ctx, insertReceipt, fixture.tenant, key, credit.ID, fixture.approver)
	fundingRequireSQLState(t, err, "P0001")

	tx, err := fixture.app.Begin(fixture.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(fixture.ctx)
	if _, err = tx.Exec(fixture.ctx, insertReceipt, fixture.tenant, key, credit.ID, fixture.approver); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(fixture.ctx, `UPDATE credit_orders SET state='rejected' WHERE id=$1`, credit.ID); err != nil {
		t.Fatal(err)
	}
	fundingRequireSQLState(t, tx.Commit(fixture.ctx), "P0001")

	var approvalErr, terminationErr error
	var wait sync.WaitGroup
	start := make(chan struct{})
	wait.Add(2)
	go func() {
		defer wait.Done()
		<-start
		_, approvalErr = store.ApproveCredit(fixture.ctx, billing.ApprovalInput{TenantID: fixture.tenant, OrderID: credit.ID, ActorID: fixture.approver})
	}()
	go func() {
		defer wait.Done()
		<-start
		_, terminationErr = store.TerminateWalletOrder(fixture.ctx, billing.OrderTerminationInput{
			OrderKind: "credit", OrderID: credit.ID, ActorID: fixture.operator, Action: "withdraw", KeyDigest: key, Reason: "repeat bank receipt",
		})
	}()
	close(start)
	wait.Wait()
	if (approvalErr == nil) == (terminationErr == nil) {
		t.Fatalf("expected exactly one terminal action, approval=%v withdrawal=%v", approvalErr, terminationErr)
	}
	var losingError *billing.Error
	if !errors.As(errors.Join(approvalErr, terminationErr), &losingError) || losingError.Code != "wallet_order_state_conflict" {
		t.Fatalf("losing action did not return the state conflict: approval=%v withdrawal=%v", approvalErr, terminationErr)
	}
	var state, requestState, link string
	var funding, journal, receipts int
	if err = fixture.app.QueryRow(fixture.ctx, `SELECT c.state,w.state,w.linked_order_id,
		(SELECT count(*) FROM funding_receipts WHERE parent_ref=c.id), (SELECT count(*) FROM journals WHERE operation_id=c.id),
		(SELECT count(*) FROM wallet_order_terminations WHERE credit_order_id=c.id)
		FROM credit_orders c JOIN wallet_requests w ON w.linked_order_id=c.id WHERE c.id=$1 AND w.id=$2`, credit.ID, request.ID).Scan(&state, &requestState, &link, &funding, &journal, &receipts); err != nil {
		t.Fatal(err)
	}
	if requestState != "closed" || link != credit.ID {
		t.Fatalf("linked topup did not close: %q %q", requestState, link)
	}
	if approvalErr == nil && (state != "approved" || funding != 1 || journal != 1 || receipts != 0) ||
		terminationErr == nil && (state != "withdrawn" || funding != 0 || journal != 0 || receipts != 1) {
		t.Fatalf("inconsistent terminal facts: state=%s funding=%d journal=%d receipts=%d", state, funding, journal, receipts)
	}
}
