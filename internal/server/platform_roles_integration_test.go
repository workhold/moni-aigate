package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/identity"
)

func TestHTTPPlatformRoleChangeAuthorizationSessionsAndAudit(t *testing.T) {
	server, pool := newAuthFixture(t)
	admin, _ := authUser(t, server, pool, "admin")
	target, targetEmail := authUser(t, server, pool, "none")
	finance, _ := authUser(t, server, pool, "finance_approver")
	tenant := uuid.NewString()
	authExec(t, pool, `INSERT INTO tenants(id,name) VALUES($1,'role change fixture')`, tenant)
	authExec(t, pool, `INSERT INTO memberships(tenant_id,user_id,role) VALUES($1,$2,'owner')`, tenant, target)
	adminSession, adminCSRF := authSession(t, server, pool, admin, "", true, true)
	staleAdmin, staleCSRF := authSession(t, server, pool, admin, "", true, false)
	financeSession, financeCSRF := authSession(t, server, pool, finance, "", true, true)
	targetSession, targetCSRF := authSession(t, server, pool, target, tenant, false, false)
	otherTargetSession, _ := authSession(t, server, pool, target, tenant, false, false)
	path := func(id string) string { return "/api/platform/users/" + id + "/role" }
	engine := server.Engine()
	patch := func(id, session, csrf, origin, body string, status int, code string) *httptest.ResponseRecorder {
		t.Helper()
		response := keyPolicyHTTP(t, engine, http.MethodPatch, path(id), body, session, csrf, origin, "", nil)
		requireAuthStatus(t, response, status)
		if code != "" && !strings.Contains(response.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("expected %s: %s", code, response.Body.String())
		}
		return response
	}
	valid := `{"expected_platform_role":"none","platform_role":"finance_operator"}`
	requireAuthStatus(t, authHTTP(t, server, http.MethodGet, "/api/platform/users", financeSession, "", "", nil), http.StatusForbidden)
	patch(target, targetSession, targetCSRF, server.Config.Origin, valid, http.StatusForbidden, "forbidden")
	patch(target, financeSession, financeCSRF, server.Config.Origin, valid, http.StatusForbidden, "forbidden")
	patch(target, staleAdmin, staleCSRF, server.Config.Origin, valid, http.StatusForbidden, "reauth_required")
	patch(target, adminSession, "", server.Config.Origin, valid, http.StatusForbidden, "csrf_invalid")
	patch(target, adminSession, adminCSRF, "https://another.test", valid, http.StatusForbidden, "csrf_invalid")
	for _, invalid := range []string{`{"platform_role":"admin"}`, `{"expected_platform_role":"none","platform_role":"owner"}`, `{"expected_platform_role":"none","platform_role":"admin","status":"active"}`, `{"expected_platform_role":"none","platform_role":"none","platform_role":"admin"}`} {
		patch(target, adminSession, adminCSRF, server.Config.Origin, invalid, http.StatusBadRequest, "invalid_request")
	}
	patch(uuid.Nil.String(), adminSession, adminCSRF, server.Config.Origin, valid, http.StatusBadRequest, "invalid_request")
	patch(uuid.NewString(), adminSession, adminCSRF, server.Config.Origin, valid, http.StatusNotFound, "not_found")
	patch(admin, adminSession, adminCSRF, server.Config.Origin, `{"expected_platform_role":"admin","platform_role":"none"}`, http.StatusConflict, "last_platform_admin")
	server.Config.RecoveryMode = true
	patch(target, adminSession, adminCSRF, server.Config.Origin, valid, http.StatusServiceUnavailable, "recovery_mode")
	server.Config.RecoveryMode = false

	noChange := patch(target, adminSession, adminCSRF, server.Config.Origin, `{"expected_platform_role":"none","platform_role":"none"}`, http.StatusOK, "")
	var result identity.PlatformRoleChange
	if err := json.Unmarshal(authData(t, noChange), &result); err != nil || result != (identity.PlatformRoleChange{ID: target, PlatformRole: "none"}) {
		t.Fatalf("no-op result=%+v err=%v", result, err)
	}
	requireAuthStatus(t, authHTTP(t, server, http.MethodGet, "/api/me", targetSession, "", "", nil), http.StatusOK)
	authExec(t, pool, `CREATE FUNCTION fail_role_change_audit() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
		IF NEW.action='user.platform_role_changed' THEN RAISE EXCEPTION 'fixture'; END IF;
		RETURN NEW;
	END$$`)
	authExec(t, pool, `CREATE TRIGGER fail_role_change_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_role_change_audit()`)
	patch(target, adminSession, adminCSRF, server.Config.Origin, valid, http.StatusServiceUnavailable, "system_unavailable")
	for _, old := range []string{targetSession, otherTargetSession} {
		requireAuthStatus(t, authHTTP(t, server, http.MethodGet, "/api/me", old, "", "", nil), http.StatusOK)
	}
	authExec(t, pool, `DROP TRIGGER fail_role_change_audit ON audit_events`)
	changed := patch(target, adminSession, adminCSRF, server.Config.Origin, valid, http.StatusOK, "")
	if err := json.Unmarshal(authData(t, changed), &result); err != nil || result != (identity.PlatformRoleChange{ID: target, PlatformRole: "finance_operator", Changed: true}) {
		t.Fatalf("role change result=%+v err=%v", result, err)
	}
	patch(target, adminSession, adminCSRF, server.Config.Origin, valid, http.StatusConflict, "platform_role_conflict")
	for _, old := range []string{targetSession, otherTargetSession} {
		requireAuthStatus(t, authHTTP(t, server, http.MethodGet, "/api/me", old, "", "", nil), http.StatusUnauthorized)
	}
	var role, membership, auditActor string
	var auditCount int
	var roleHistory bool
	err := pool.QueryRow(t.Context(), `SELECT u.platform_role,m.role,
		(SELECT count(*) FROM audit_events a WHERE a.target=u.id AND a.action='user.platform_role_changed'),
		a.actor,a.sanitized_diff='{"previous_platform_role":"none","platform_role":"finance_operator"}'::jsonb
		FROM users u JOIN memberships m ON m.user_id=u.id AND m.tenant_id=$2
		JOIN audit_events a ON a.target=u.id AND a.action='user.platform_role_changed' WHERE u.id=$1`, target, tenant).Scan(&role, &membership, &auditCount, &auditActor, &roleHistory)
	if err != nil || role != "finance_operator" || membership != "owner" || auditCount != 1 || auditActor != admin || !roleHistory {
		t.Fatalf("role=%s membership=%s audits=%d actor=%s history=%v err=%v", role, membership, auditCount, auditActor, roleHistory, err)
	}
	authExec(t, pool, `UPDATE users SET status='suspended' WHERE id=$1`, finance)
	patch(finance, adminSession, adminCSRF, server.Config.Origin, `{"expected_platform_role":"finance_approver","platform_role":"none"}`, http.StatusOK, "")
	var suspendedStatus string
	if err = pool.QueryRow(t.Context(), `SELECT status FROM users WHERE id=$1 AND platform_role='none'`, finance).Scan(&suspendedStatus); err != nil || suspendedStatus != "suspended" {
		t.Fatalf("role change altered suspended status=%s err=%v", suspendedStatus, err)
	}
	server.Identity.EnforcePlatformMFA = true
	login := authHTTP(t, server, http.MethodPost, "/api/auth/login", "", "", server.Config.Origin, map[string]string{"email": targetEmail, "password": authTestPassword})
	requireAuthStatus(t, login, http.StatusOK)
	if !strings.Contains(string(authData(t, login)), `"enrollment_required":true`) {
		t.Fatalf("new login did not apply MFA enrollment: %s", authData(t, login))
	}
}

func TestPlatformRoleChangeRechecksAuthorizingSession(t *testing.T) {
	server, pool := newAuthFixture(t)
	ctx := t.Context()
	admin, _ := authUser(t, server, pool, "admin")
	target, _ := authUser(t, server, pool, "none")
	input := identity.PlatformRoleInput{ExpectedPlatformRole: "none", PlatformRole: "finance_operator"}
	for _, test := range []struct {
		name, mutation string
		expected       error
	}{
		{"reauthentication", `UPDATE sessions SET reauthenticated_at=clock_timestamp()-interval '11 minutes' WHERE digest=$1`, identity.ErrReauth},
		{"expiry", `UPDATE sessions SET expires_at=clock_timestamp()-interval '1 second' WHERE digest=$1`, identity.ErrInvalid},
		{"revocation", `UPDATE session_families SET revoked_at=clock_timestamp() WHERE id=(SELECT family_id FROM sessions WHERE digest=$1)`, identity.ErrInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			cookie, _ := authSession(t, server, pool, admin, "", false, true)
			session, err := server.Identity.Session(ctx, cookie)
			if err != nil {
				t.Fatal(err)
			}
			authExec(t, pool, test.mutation, session.Digest)
			if _, err = server.Identity.ChangePlatformRole(ctx, session, target, input); !errors.Is(err, test.expected) {
				t.Fatalf("role change accepted stale session: %v", err)
			}
		})
	}
	cookie, _ := authSession(t, server, pool, admin, "", false, true)
	session, err := server.Identity.Session(ctx, cookie)
	if err != nil {
		t.Fatal(err)
	}
	server.Identity.EnforcePlatformMFA = true
	if _, err = server.Identity.ChangePlatformRole(ctx, session, target, input); !errors.Is(err, identity.ErrPlatformRoleMFA) {
		t.Fatalf("role change accepted unenrolled admin: %v", err)
	}
	authExec(t, pool, `UPDATE users SET platform_role='finance_approver' WHERE id=$1`, admin)
	if _, err = server.Identity.ChangePlatformRole(ctx, session, target, input); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("role change accepted stale admin authority: %v", err)
	}
	if _, err = server.Identity.CreateUser(ctx, admin, "disallowed@role.test", authTestPassword, "admin"); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("user creation accepted stale admin authority: %v", err)
	}
}

func TestPlatformRoleChangeSerializesCompetingWritesAndCLISuspension(t *testing.T) {
	server, pool := newAuthFixture(t)
	ctx := t.Context()
	admin, _ := authUser(t, server, pool, "admin")
	otherAdmin, otherAdminEmail := authUser(t, server, pool, "admin")
	target, _ := authUser(t, server, pool, "none")
	adminCookie, _ := authSession(t, server, pool, admin, "", true, true)
	session, err := server.Identity.Session(ctx, adminCookie)
	if err != nil {
		t.Fatal(err)
	}
	runRace := func(first, second func() error, rejected error) {
		t.Helper()
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, action := range []func() error{first, second} {
			go func() { <-start; results <- action() }()
		}
		close(start)
		one, two := <-results, <-results
		if (one == nil) == (two == nil) || !errors.Is(errors.Join(one, two), rejected) {
			t.Fatalf("expected one success and %v, got %v and %v", rejected, one, two)
		}
	}
	share, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer share.Rollback(ctx)
	if _, err = share.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR SHARE`, admin); err != nil {
		t.Fatal(err)
	}
	// Finance transactions may share-lock the acting admin without preventing
	// a role change on a different account.
	casContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	runRace(func() error {
		_, err := server.Identity.ChangePlatformRole(casContext, session, target, identity.PlatformRoleInput{ExpectedPlatformRole: "none", PlatformRole: "finance_operator"})
		return err
	}, func() error {
		_, err := server.Identity.ChangePlatformRole(casContext, session, target, identity.PlatformRoleInput{ExpectedPlatformRole: "none", PlatformRole: "finance_approver"})
		return err
	}, identity.ErrPlatformRoleConflict)
	if err = share.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	runRace(func() error {
		_, err := server.Identity.ChangePlatformRole(ctx, session, admin, identity.PlatformRoleInput{ExpectedPlatformRole: "admin", PlatformRole: "none"})
		return err
	}, func() error {
		return server.Identity.OperatorSetStatus(ctx, otherAdminEmail, true)
	}, identity.ErrLastAdmin)
	var activeAdmins, targetAudits int
	err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users WHERE platform_role='admin' AND status='active'),
		(SELECT count(*) FROM audit_events WHERE target=$1 AND action='user.platform_role_changed')`, target).Scan(&activeAdmins, &targetAudits)
	if err != nil || activeAdmins != 1 || targetAudits != 1 {
		t.Fatalf("active admins=%d target audits=%d err=%v", activeAdmins, targetAudits, err)
	}
	if err = server.Identity.OperatorSetStatus(ctx, otherAdminEmail, false); err != nil {
		t.Fatalf("CLI activate: %v", err)
	}
	var status string
	if err = pool.QueryRow(ctx, `SELECT status FROM users WHERE id=$1`, otherAdmin).Scan(&status); err != nil || status != "active" {
		t.Fatalf("reactivated admin status=%s err=%v", status, err)
	}
}
