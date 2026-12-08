package billing

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type OrderTerminationInput struct {
	OrderKind, OrderID, Action, ActorID, KeyDigest, Reason string
}

type OrderTermination struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	State          string    `json:"state"`
	TerminalActor  string    `json:"terminal_actor"`
	TerminalReason string    `json:"terminal_reason"`
	TerminalAt     time.Time `json:"terminal_at"`
}

const orderTerminationColumns = `coalesce(credit_order_id,refund_order_id),tenant_id,state,terminal_actor,terminal_reason,terminal_at`

func orderTerminationTable(kind string) (string, string) {
	switch kind {
	case "credit":
		return "credit_orders", "credit_order_id"
	case "refund":
		return "refund_orders", "refund_order_id"
	default:
		return "", ""
	}
}

func scanOrderTermination(row pgx.Row) (OrderTermination, error) {
	var result OrderTermination
	err := row.Scan(&result.ID, &result.TenantID, &result.State, &result.TerminalActor, &result.TerminalReason, &result.TerminalAt)
	return result, err
}

func validOrderTerminationKey(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 64 && strings.ToLower(value) == value && err == nil
}

func (s *Store) OrderTermination(ctx context.Context, kind, id, actor, keyDigest string) (OrderTermination, error) {
	_, column := orderTerminationTable(kind)
	if column == "" || !validID(id) || !validID(actor) || !validOrderTerminationKey(keyDigest) {
		return OrderTermination{}, fail("invalid_wallet_order_termination", "invalid receipt lookup")
	}
	return scanOrderTermination(s.pool.QueryRow(ctx, `SELECT `+orderTerminationColumns+` FROM wallet_order_terminations WHERE `+column+`=$1 AND terminal_actor=$2 AND key_digest=$3`, id, actor, keyDigest))
}

func (s *Store) TerminateWalletOrder(ctx context.Context, in OrderTerminationInput) (OrderTermination, error) {
	var result OrderTermination
	table, idColumn := orderTerminationTable(in.OrderKind)
	in.Reason = strings.TrimSpace(in.Reason)
	if table == "" || !validID(in.OrderID) || !validID(in.ActorID) || !validOrderTerminationKey(in.KeyDigest) ||
		!boundedString(in.Reason, 200) || !utf8.ValidString(in.Reason) || strings.ContainsFunc(in.Reason, unicode.IsControl) || !oneOf(in.Action, "reject", "withdraw") {
		return result, fail("invalid_wallet_order_termination", "invalid termination intent")
	}
	terminalState := "rejected"
	if in.Action == "withdraw" {
		terminalState = "withdrawn"
	}
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		var tenant, state, maker, applicant string
		if err := tx.QueryRow(ctx, `SELECT tenant_id,state,requester,requested_by FROM `+table+` WHERE id=$1 FOR UPDATE`, in.OrderID).Scan(&tenant, &state, &maker, &applicant); err != nil {
			return err
		}
		if in.Action == "reject" {
			if err := role(ctx, tx, in.ActorID, "finance_approver"); err != nil {
				return err
			}
			if in.ActorID == maker || in.ActorID == applicant {
				return fail("forbidden", "independent finance approver required")
			}
		} else {
			if err := walletRole(ctx, tx, in.ActorID, "finance_operator"); err != nil {
				return err
			}
			if in.ActorID != maker {
				return fail("forbidden", "only the original maker can withdraw")
			}
		}
		replay := func() (bool, error) {
			var sameKind bool
			var receipt OrderTermination
			err := tx.QueryRow(ctx, `SELECT `+orderTerminationColumns+`, `+idColumn+` IS NOT NULL FROM wallet_order_terminations WHERE tenant_id=$1 AND key_digest=$2`, tenant, in.KeyDigest).Scan(
				&receipt.ID, &receipt.TenantID, &receipt.State, &receipt.TerminalActor, &receipt.TerminalReason, &receipt.TerminalAt, &sameKind)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if !sameKind || receipt.ID != in.OrderID || receipt.State != terminalState || receipt.TerminalActor != in.ActorID || receipt.TerminalReason != in.Reason {
				return false, fail("idempotency_conflict", "wallet order termination key already used")
			}
			result = receipt
			return true, nil
		}
		if exists, err := replay(); exists || err != nil {
			return err
		}
		if state != "pending" {
			return fail("wallet_order_state_conflict", "only pending wallet orders can be terminated")
		}
		var err error
		result, err = scanOrderTermination(tx.QueryRow(ctx, `INSERT INTO wallet_order_terminations(tenant_id,key_digest,`+idColumn+`,state,terminal_actor,terminal_reason)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (tenant_id,key_digest) DO NOTHING RETURNING `+orderTerminationColumns,
			tenant, in.KeyDigest, in.OrderID, terminalState, in.ActorID, in.Reason))
		if errors.Is(err, pgx.ErrNoRows) {
			if exists, replayErr := replay(); exists || replayErr != nil {
				return replayErr
			}
			return fail("idempotency_conflict", "wallet order termination key already used")
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE `+table+` SET state=$3 WHERE tenant_id=$1 AND id=$2`, tenant, in.OrderID, terminalState); err != nil {
			return err
		}
		if in.OrderKind == "credit" {
			if err = closeCreditRequestTx(ctx, tx, tenant, in.ActorID, in.OrderID); err != nil {
				return err
			}
		}
		return audit(ctx, tx, tenant, in.ActorID, in.OrderKind+"."+terminalState, in.OrderID, "", map[string]any{"state": terminalState})
	})
	return result, err
}
