package billing

import "testing"

// The supplier can finish even when the caller disconnects after content.
// Cancellation must not determine the price, invent usage or replay generation.
func TestPostgresCancellationAfterContentAndProtocolCompletion(t *testing.T) {
	for _, usage := range []Usage{confirmed(), {Status: "missing"}, {Status: "conflicting"}} {
		t.Run(usage.Status, func(t *testing.T) {
			f := integration(t)
			input := f.input()
			input.Streaming = true
			r, err := f.store.Reserve(f.ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			attempt := f.ensureAttempt(t, r.RequestID)
			if err := f.store.PrepareDispatch(f.ctx, DispatchInput{TenantID: f.tenant, AttemptID: attempt}); err != nil {
				t.Fatal(err)
			}
			final, err := f.store.RecordFinalization(f.ctx, FinalizationInput{
				TenantID: f.tenant, RequestID: r.RequestID, AttemptID: attempt, Source: "adapter", SourceEventID: attempt + ":final",
				Usage: usage, ProtocolOutcome: "completed", TransportEndReason: "client_cancelled", DeliveryStage: "content", ContentWritten: true, FinishReason: "stop",
			})
			if err != nil {
				t.Fatal(err)
			}
			settle := func(mode string) Settlement {
				t.Helper()
				v, err := f.store.Settle(f.ctx, SettleInput{TenantID: f.tenant, RequestID: r.RequestID, Mode: mode})
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			live := settle("live")
			if replay := settle("recovery"); replay != live {
				t.Fatalf("settlement changed under recovery: live=%+v replay=%+v", live, replay)
			}
			var status, billing, cost string
			var settlements, openCases int
			err = f.pool.QueryRow(f.ctx, `SELECT r.status,r.billing_status,a.cost_status,
				(SELECT count(*) FROM reconciliation_cases WHERE request_id=r.id AND state='open'),
				(SELECT count(*) FROM settlements WHERE request_id=r.id)
				FROM request_records r JOIN upstream_attempts a ON a.request_id=r.id
				WHERE r.id=$1 AND a.id=$2`, r.RequestID, attempt).Scan(&status, &billing, &cost, &openCases, &settlements)
			if err != nil || status != "cancelled" || billing != live.Status {
				t.Fatalf("cancelled request: status=%s billing=%s err=%v", status, billing, err)
			}
			if usage.Status == "confirmed_final" {
				if live.Status != "settled" || live.Reason != "charged_usage" || live.ChargedAmount != 15 || settlements != 1 || openCases != 0 || cost != "contract" {
					t.Fatalf("trusted cancellation: settlement=%+v rows=%d open=%d cost=%s", live, settlements, openCases, cost)
				}
				f.wallet(t, 985, 0)
			} else {
				if live.Status != "pending_reconciliation" || live.ChargedAmount != 0 || settlements != 0 || openCases != 1 || cost != "unknown" {
					t.Fatalf("untrusted cancellation: settlement=%+v rows=%d open=%d cost=%s", live, settlements, openCases, cost)
				}
				f.wallet(t, 880, 120)
				setFixtureReservationDeadline(t, f, r.RequestID, "-1 second")
				worker := New(f.pool)
				if result, err := worker.Recover(f.ctx, RecoverInput{}); err != nil || result.Processed != 1 || result.Released != 1 {
					t.Fatalf("expired cancellation not released: %+v err=%v", result, err)
				}
				released := settle("recovery")
				if released.Status != "released" || released.Reason != "released_deadline" || released.ChargedAmount != 0 {
					t.Fatalf("unexpected deadline decision: %+v", released)
				}
				f.final(t, r, confirmed(), "completed", "client_cancelled", "content", true)
				if late := settle("live"); late != released {
					t.Fatalf("late evidence changed customer settlement: %+v", late)
				}
				if again, err := worker.Recover(f.ctx, RecoverInput{}); err != nil || again.Processed != 0 {
					t.Fatalf("released cancellation replayed: %+v err=%v", again, err)
				}
				f.wallet(t, 1000, 0)
			}
			// Even after late evidence the original observation remains available
			// and neither a second dispatch nor a second financial decision exists.
			var original string
			var attempts int
			err = f.pool.QueryRow(f.ctx, `SELECT retail_usage_state,
				(SELECT count(*) FROM upstream_attempts WHERE request_id=f.request_id),
				(SELECT count(*) FROM settlements WHERE request_id=f.request_id)
				FROM finalization_records f WHERE id=$1 AND request_id=$2`, final.ID, r.RequestID).Scan(&original, &attempts, &settlements)
			if err != nil || original != usage.Status || attempts != 1 || settlements != 1 {
				t.Fatalf("final evidence: usage=%s attempts=%d settlements=%d err=%v", original, attempts, settlements, err)
			}
			f.check(t)
		})
	}
}
