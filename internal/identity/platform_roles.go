package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrInvalidPlatformRole = errors.New("invalid platform role change")
var ErrPlatformRoleConflict = errors.New("platform role changed")
var ErrPlatformRoleMFA = errors.New("platform role change requires MFA")

type PlatformRoleInput struct {
	ExpectedPlatformRole string `json:"expected_platform_role"`
	PlatformRole         string `json:"platform_role"`
}

type PlatformRoleChange struct {
	ID           string `json:"id"`
	PlatformRole string `json:"platform_role"`
	Changed      bool   `json:"changed"`
}

type platformAccount struct {
	Role, Status string
	MFAEnabled   bool
}

func validPlatformRole(role string) bool {
	switch role {
	case "none", "admin", "finance_operator", "finance_approver", "platform_observer":
		return true
	default:
		return false
	}
}

// Both role changes and CLI status transitions can remove effective admins.
// Serialize those operations before any account row or session is locked.
func lockPlatformAccountChanges(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('identity.platform-account.lifecycle:'||('users'::regclass)::oid::text,0))`)
	return err
}

func requireOtherActiveAdmin(ctx context.Context, tx pgx.Tx, target string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE platform_role='admin' AND status='active' AND id<>$1)`, target).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrLastAdmin
	}
	return nil
}

func (s *Store) ChangePlatformRole(ctx context.Context, session *Session, target string, in PlatformRoleInput) (PlatformRoleChange, error) {
	var empty PlatformRoleChange
	if !canonicalIdentityID(target) || !validPlatformRole(in.ExpectedPlatformRole) || !validPlatformRole(in.PlatformRole) {
		return empty, ErrInvalidPlatformRole
	}
	if session == nil || session.User.ID == "" || session.FamilyID == "" || session.Digest == "" {
		return empty, ErrInvalid
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback(ctx)
	if err = lockPlatformAccountChanges(ctx, tx); err != nil {
		return empty, err
	}
	// Lock the admin first. Reads held by another transaction can coexist
	// with this check. Only the account being edited needs a write lock.
	actorLock := " FOR SHARE"
	if target == session.User.ID {
		actorLock = " FOR NO KEY UPDATE"
	}
	var actor platformAccount
	err = tx.QueryRow(ctx, `SELECT platform_role,status,mfa_enabled FROM users WHERE id=$1`+actorLock, session.User.ID).Scan(&actor.Role, &actor.Status, &actor.MFAEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return empty, ErrForbidden
	}
	if err != nil {
		return empty, err
	}
	if actor.Role != "admin" || actor.Status != "active" {
		return empty, ErrForbidden
	}
	account := actor
	var targetErr error
	if target != session.User.ID {
		targetErr = tx.QueryRow(ctx, `SELECT platform_role,status FROM users WHERE id=$1 FOR NO KEY UPDATE`, target).Scan(&account.Role, &account.Status)
		if targetErr != nil && !errors.Is(targetErr, pgx.ErrNoRows) {
			return empty, targetErr
		}
	}
	if err = s.checkPlatformRoleSession(ctx, tx, session, actor.MFAEnabled); err != nil {
		return empty, err
	}
	if targetErr != nil {
		return empty, targetErr
	}
	if account.Role != in.ExpectedPlatformRole {
		return empty, ErrPlatformRoleConflict
	}
	result := PlatformRoleChange{ID: target, PlatformRole: in.PlatformRole, Changed: account.Role != in.PlatformRole}
	if !result.Changed {
		return result, tx.Commit(ctx)
	}
	if account.Role == "admin" && account.Status == "active" {
		if err = requireOtherActiveAdmin(ctx, tx, target); err != nil {
			return empty, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET platform_role=$2 WHERE id=$1`, target, in.PlatformRole); err != nil {
		return empty, err
	}
	if err = revokeAllSessions(ctx, tx, target); err != nil {
		return empty, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target,sanitized_diff) VALUES($1,'user.platform_role_changed',$2,
		jsonb_build_object('previous_platform_role',$3::text,'platform_role',$4::text))`, session.User.ID, target, account.Role, in.PlatformRole); err != nil {
		return empty, err
	}
	if err = tx.Commit(ctx); err != nil {
		return empty, err
	}
	return result, nil
}

func (s *Store) checkPlatformRoleSession(ctx context.Context, tx pgx.Tx, session *Session, mfaEnabled bool) error {
	var expires time.Time
	var reauthenticated *time.Time
	var verified bool
	err := tx.QueryRow(ctx, `SELECT x.expires_at,x.reauthenticated_at,x.mfa_verified FROM sessions x
		JOIN session_families f ON f.id=x.family_id AND f.user_id=x.user_id
		WHERE x.digest=$1 AND x.user_id=$2 AND f.id=$3 AND f.revoked_at IS NULL FOR SHARE OF f`, session.Digest, session.User.ID, session.FamilyID).Scan(&expires, &reauthenticated, &verified)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalid
	}
	if err != nil {
		return err
	}
	var now time.Time
	if err = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return err
	}
	if !expires.After(now) {
		return ErrInvalid
	}
	if (mfaEnabled && !verified) || (s.EnforcePlatformMFA && !mfaEnabled) {
		return ErrPlatformRoleMFA
	}
	if reauthenticated == nil || !reauthenticated.Add(recentReauthenticationWindow).After(now) {
		return ErrReauth
	}
	return nil
}
