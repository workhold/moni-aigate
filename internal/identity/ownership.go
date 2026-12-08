package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrLastTenantOwner = errors.New("last effective tenant owner")
var ErrInvalidOwnershipTransfer = errors.New("invalid ownership transfer ID")

const ownershipTransferAction = "tenant.ownership.transfer"

type OwnershipTransferReceipt struct {
	OperationID string `json:"operation_id"`
	TenantID    string `json:"tenant_id"`
	FromUserID  string `json:"from_user_id"`
	ToUserID    string `json:"to_user_id"`
}

const ownershipReceiptSQL = `
	SELECT e.id,e.tenant_scope,e.actor,e.target
	FROM audit_events e
	JOIN tenants t ON t.id=e.tenant_scope AND t.status='active'
	JOIN memberships m ON m.tenant_id=t.id AND m.user_id=e.actor AND m.status='active'
	JOIN users u ON u.id=m.user_id AND u.status='active'
	WHERE e.id=$1 AND e.tenant_scope=$2 AND e.actor=$3 AND e.action=$4`

func readOwnershipTransfer(row pgx.Row) (OwnershipTransferReceipt, error) {
	var receipt OwnershipTransferReceipt
	err := row.Scan(&receipt.OperationID, &receipt.TenantID, &receipt.FromUserID, &receipt.ToUserID)
	return receipt, err
}

func validOwnershipID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && parsed.String() == id
}

func (s *Store) OwnershipTransfer(ctx context.Context, tenant, actor, operation string) (OwnershipTransferReceipt, error) {
	if !validOwnershipID(operation) {
		return OwnershipTransferReceipt{}, ErrInvalidOwnershipTransfer
	}
	return readOwnershipTransfer(s.Pool.QueryRow(ctx, ownershipReceiptSQL, operation, tenant, actor, ownershipTransferAction))
}

type ownershipMember struct {
	UserID string
	Role   string
	Status string
}

func (s *Store) TransferOwnership(ctx context.Context, tenant, actor, target, operation string) (OwnershipTransferReceipt, error) {
	var empty OwnershipTransferReceipt
	if !validOwnershipID(target) || !validOwnershipID(operation) {
		return empty, ErrInvalidOwnershipTransfer
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback(ctx)
	var tenantStatus string
	err = tx.QueryRow(ctx, "SELECT status FROM tenants WHERE id=$1 FOR NO KEY UPDATE", tenant).Scan(&tenantStatus)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && tenantStatus != "active" {
		return empty, ErrForbidden
	}
	if err != nil {
		return empty, err
	}
	users := []string{actor, target}
	rows, err := tx.Query(ctx, `
		SELECT user_id,role,status FROM memberships
		WHERE tenant_id=$1 AND user_id=ANY($2)
		ORDER BY user_id FOR UPDATE`, tenant, users)
	if err != nil {
		return empty, err
	}
	members, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ownershipMember])
	if err != nil {
		return empty, err
	}
	// Active admins precede other accounts, matching the operator deactivation
	// lock order. The tenant lock remains compatible with session FK checks.
	rows, err = tx.Query(ctx, `
		SELECT id FROM users WHERE id=ANY($1) AND status='active'
		ORDER BY (platform_role='admin') DESC,id FOR SHARE`, users)
	if err != nil {
		return empty, err
	}
	activeUsers, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return empty, err
	}
	active := make(map[string]bool, len(activeUsers))
	for _, id := range activeUsers {
		active[id] = true
	}
	roles := make(map[string]string, len(members))
	for _, member := range members {
		if member.Status == "active" && active[member.UserID] {
			roles[member.UserID] = member.Role
		}
	}
	if roles[actor] == "" {
		return empty, ErrForbidden
	}
	receipt, err := readOwnershipTransfer(tx.QueryRow(ctx, ownershipReceiptSQL, operation, tenant, actor, ownershipTransferAction))
	if err == nil {
		if receipt.ToUserID != target {
			return empty, ErrConflict
		}
		return receipt, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return empty, err
	}
	if roles[actor] != "owner" || (roles[target] != "member" && roles[target] != "billing_viewer") {
		return empty, ErrForbidden
	}

	result, err := tx.Exec(ctx, `
		INSERT INTO audit_events(id,actor,tenant_scope,action,target) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (id) DO NOTHING`, operation, actor, tenant, ownershipTransferAction, target)
	if err != nil {
		return empty, err
	}
	if result.RowsAffected() != 1 {
		return empty, ErrConflict
	}
	if _, err = tx.Exec(ctx, `UPDATE memberships SET role='owner',allow_all_models=true WHERE tenant_id=$1 AND user_id=$2`, tenant, target); err != nil {
		return empty, err
	}
	if _, err = tx.Exec(ctx, `UPDATE memberships SET role='member' WHERE tenant_id=$1 AND user_id=$2`, tenant, actor); err != nil {
		return empty, err
	}
	if err = tx.Commit(ctx); err != nil {
		return empty, err
	}
	return OwnershipTransferReceipt{OperationID: operation, TenantID: tenant, FromUserID: actor, ToUserID: target}, nil
}

// The caller holds the tenant lock shared by all membership edits. Lock the
// active accounts too so a concurrent deactivation cannot invalidate the count.
func protectLastTenantOwner(ctx context.Context, tx pgx.Tx, tenant, target string) error {
	rows, err := tx.Query(ctx, `
		SELECT u.id FROM memberships m JOIN users u ON u.id=m.user_id
		WHERE m.tenant_id=$1 AND m.role='owner' AND m.status='active' AND u.status='active'
		ORDER BY (u.platform_role='admin') DESC,u.id FOR SHARE OF u`, tenant)
	if err != nil {
		return err
	}
	owners, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(owners) == 1 && owners[0] == target {
		return ErrLastTenantOwner
	}
	return nil
}
