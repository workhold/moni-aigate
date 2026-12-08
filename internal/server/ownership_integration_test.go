package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/moni-ai/moni-aigate/internal/catalog"
	"github.com/moni-ai/moni-aigate/internal/identity"
)

func TestHTTPTenantOwnershipTransferAndOriginalReceipt(t *testing.T) {
	s, pool := newAuthFixture(t)
	ctx := context.Background()
	tenant, otherTenant := uuid.NewString(), uuid.NewString()
	from, _ := authUser(t, s, pool, "none")
	to, _ := authUser(t, s, pool, "none")
	other, _ := authUser(t, s, pool, "none")
	legacyOwner, _ := authUser(t, s, pool, "none")
	authExec(t, pool, `INSERT INTO tenants(id,name) VALUES($1,'Transfer tenant'),($2,'Another tenant')`, tenant, otherTenant)
	authExec(t, pool, `
		INSERT INTO memberships(tenant_id,user_id,role) VALUES
		($1,$3,'owner'),($1,$4,'billing_viewer'),($1,$5,'owner'),($2,$3,'owner'),($2,$6,'member')`, tenant, otherTenant, from, to, legacyOwner, other)
	model, err := s.Catalog.CreateModel(ctx, from, catalog.ModelInput{PublicName: "ownership-test", Protocol: "openai_chat", ContextLimit: 120, OutputLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	authExec(t, pool, `INSERT INTO tenant_model_grants(tenant_id,model_id) VALUES($1,$2)`, tenant, model)
	authExec(t, pool, `INSERT INTO member_model_grants(tenant_id,user_id,model_id) VALUES($1,$2,$3)`, tenant, from, model)

	fromRaw, fromCSRF := authSession(t, s, pool, from, tenant, true, true)
	toRaw, toCSRF := authSession(t, s, pool, to, tenant, true, true)
	staleRaw, staleCSRF := authSession(t, s, pool, from, tenant, true, false)
	otherTenantRaw, otherTenantCSRF := authSession(t, s, pool, from, otherTenant, true, true)
	operation := uuid.NewString()
	transfer := func(target string) string { return "/api/members/" + target + "/transfer-ownership" }
	read := "/api/members/ownership-transfers/" + operation
	body := map[string]string{"operation_id": operation}
	post := func(target string, status int) {
		requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(target), fromRaw, fromCSRF, s.Config.Origin, body), status)
	}

	requireAuthStatus(t, authHTTP(t, s, http.MethodGet, read, fromRaw, "", "", nil), http.StatusNotFound)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(to), staleRaw, staleCSRF, s.Config.Origin, body), http.StatusForbidden)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, "invalid", s.Config.Origin, body), http.StatusForbidden)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, fromCSRF, "https://untrusted.test", body), http.StatusForbidden)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(from), toRaw, toCSRF, s.Config.Origin, body), http.StatusForbidden)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, fromCSRF, s.Config.Origin, map[string]string{"operation_id": uuid.Nil.String()}), http.StatusBadRequest)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, fromCSRF, s.Config.Origin, map[string]string{"operation_id": operation, "tenant_id": otherTenant}), http.StatusBadRequest)
	post(other, http.StatusForbidden)
	post(from, http.StatusForbidden)
	post(legacyOwner, http.StatusForbidden)
	authExec(t, pool, `UPDATE memberships SET status='suspended' WHERE tenant_id=$1 AND user_id=$2`, tenant, to)
	post(to, http.StatusForbidden)
	authExec(t, pool, `UPDATE memberships SET status='active' WHERE tenant_id=$1 AND user_id=$2`, tenant, to)
	authExec(t, pool, `UPDATE users SET status='suspended' WHERE id=$1`, to)
	post(to, http.StatusForbidden)
	authExec(t, pool, `UPDATE users SET status='active' WHERE id=$1`, to)

	assertRoles := func(wantFrom, wantTo string, wantToAll bool) {
		t.Helper()
		var fromRole, toRole, legacyRole string
		var fromAll, toAll bool
		var retained int
		err := pool.QueryRow(ctx, `
			SELECT a.role,b.role,c.role,a.allow_all_models,b.allow_all_models,
			 (SELECT count(*) FROM member_model_grants WHERE tenant_id=$1 AND user_id=$2 AND model_id=$5)
			FROM memberships a,memberships b,memberships c
			WHERE a.tenant_id=$1 AND a.user_id=$2 AND b.tenant_id=$1 AND b.user_id=$3 AND c.tenant_id=$1 AND c.user_id=$4`,
			tenant, from, to, legacyOwner, model).Scan(&fromRole, &toRole, &legacyRole, &fromAll, &toAll, &retained)
		if err != nil || fromRole != wantFrom || toRole != wantTo || legacyRole != "owner" || fromAll || toAll != wantToAll || retained != 1 {
			t.Fatalf("membership state from=%s/%v to=%s/%v legacy=%s retained=%d err=%v", fromRole, fromAll, toRole, toAll, legacyRole, retained, err)
		}
	}

	authExec(t, pool, `CREATE FUNCTION reject_ownership_demotion() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF OLD.role='owner' AND NEW.role='member' THEN RAISE EXCEPTION 'fixture'; END IF; RETURN NEW; END $$`)
	authExec(t, pool, `CREATE TRIGGER reject_ownership_demotion BEFORE UPDATE ON memberships
		FOR EACH ROW EXECUTE FUNCTION reject_ownership_demotion()`)
	post(to, http.StatusServiceUnavailable)
	assertRoles("owner", "billing_viewer", false)
	requireAuthStatus(t, authHTTP(t, s, http.MethodGet, read, fromRaw, "", "", nil), http.StatusNotFound)
	authExec(t, pool, `DROP TRIGGER reject_ownership_demotion ON memberships`)

	want := identity.OwnershipTransferReceipt{OperationID: operation, TenantID: tenant, FromUserID: from, ToUserID: to}
	first := authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, fromCSRF, s.Config.Origin, body)
	requireAuthStatus(t, first, http.StatusOK)
	var got identity.OwnershipTransferReceipt
	if err := json.Unmarshal(authData(t, first), &got); err != nil || got != want {
		t.Fatalf("receipt=%+v want=%+v err=%v", got, want, err)
	}
	assertRoles("member", "owner", true)
	requireAuthStatus(t, authHTTP(t, s, http.MethodGet, "/api/members", fromRaw, "", "", nil), http.StatusForbidden)
	requireAuthStatus(t, authHTTP(t, s, http.MethodGet, "/api/members", toRaw, "", "", nil), http.StatusOK)
	replay := authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, fromCSRF, s.Config.Origin, body)
	requireAuthStatus(t, replay, http.StatusOK)
	lookup := authHTTP(t, s, http.MethodGet, read, staleRaw, "", "", nil)
	requireAuthStatus(t, lookup, http.StatusOK)
	if string(authData(t, replay)) != string(authData(t, first)) || string(authData(t, lookup)) != string(authData(t, first)) {
		t.Fatal("replay or lookup changed the original receipt")
	}
	post(legacyOwner, http.StatusConflict)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(to), fromRaw, fromCSRF, s.Config.Origin, map[string]string{"operation_id": uuid.NewString()}), http.StatusForbidden)
	requireAuthStatus(t, authHTTP(t, s, http.MethodGet, read, toRaw, "", "", nil), http.StatusNotFound)
	requireAuthStatus(t, authHTTP(t, s, http.MethodGet, read, otherTenantRaw, "", "", nil), http.StatusNotFound)
	requireAuthStatus(t, authHTTP(t, s, http.MethodPost, transfer(other), otherTenantRaw, otherTenantCSRF, s.Config.Origin, body), http.StatusConflict)
	var otherTenantRole string
	if err := pool.QueryRow(ctx, `SELECT role FROM memberships WHERE tenant_id=$1 AND user_id=$2`, otherTenant, other).Scan(&otherTenantRole); err != nil || otherTenantRole != "member" {
		t.Fatalf("operation ID collision changed another tenant role=%s err=%v", otherTenantRole, err)
	}
}

func TestHTTPPlatformMemberEditsProtectLastEffectiveOwner(t *testing.T) {
	s, pool := newAuthFixture(t)
	tenant, paused := uuid.NewString(), uuid.NewString()
	owner, _ := authUser(t, s, pool, "none")
	inactive, _ := authUser(t, s, pool, "none")
	admin, _ := authUser(t, s, pool, "admin")
	authExec(t, pool, `INSERT INTO tenants(id,name,status) VALUES($1,'Active','active'),($2,'Paused','suspended')`, tenant, paused)
	authExec(t, pool, `UPDATE users SET status='suspended' WHERE id=$1`, inactive)
	authExec(t, pool, `
		INSERT INTO memberships(tenant_id,user_id,role) VALUES
		($1,$3,'owner'),($1,$4,'owner'),($2,$3,'owner'),($2,$4,'owner')`, tenant, paused, owner, inactive)
	raw, csrf := authSession(t, s, pool, admin, "", true, true)
	patch := func(tenant, user string, body map[string]string, status int) {
		t.Helper()
		res := authHTTP(t, s, http.MethodPatch, "/api/platform/tenants/"+tenant+"/members/"+user, raw, csrf, s.Config.Origin, body)
		requireAuthStatus(t, res, status)
		if status == http.StatusConflict {
			var result struct {
				Error struct{ Code string }
			}
			if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || result.Error.Code != "last_tenant_owner" {
				t.Fatalf("wrong conflict code: %s", res.Body)
			}
		}
	}
	for _, id := range []string{tenant, paused} {
		patch(id, owner, map[string]string{"role": "member"}, http.StatusConflict)
		patch(id, owner, map[string]string{"status": "suspended"}, http.StatusConflict)
		patch(id, inactive, map[string]string{"role": "member"}, http.StatusOK)
	}
	// Simulate a legacy account with no effective owner. The repair must work.
	authExec(t, pool, `UPDATE memberships SET status='suspended' WHERE tenant_id=$1 AND user_id=$2`, tenant, owner)
	patch(tenant, owner, map[string]string{"status": "active"}, http.StatusOK)
}

func TestTenantOwnershipTransferSerializesWithPlatformEdits(t *testing.T) {
	s, pool := newAuthFixture(t)
	ctx := context.Background()
	tenant, from, to := uuid.NewString(), uuid.NewString(), uuid.NewString()
	admin := uuid.NewString()
	authExec(t, pool, `INSERT INTO tenants(id,name) VALUES($1,'Concurrent transfer')`, tenant)
	authExec(t, pool, `INSERT INTO users(id,email,platform_role,password_hash) VALUES
		($1,'actor@ownership.test','none','fixture'),($2,'target@ownership.test','none','fixture'),($3,'admin@ownership.test','admin','fixture')`, from, to, admin)
	authExec(t, pool, `INSERT INTO memberships(tenant_id,user_id,role) VALUES($1,$2,'owner'),($1,$3,'member')`, tenant, from, to)
	suspended := "suspended"
	start := make(chan struct{})
	transferred := make(chan error, 1)
	edited := make(chan error, 1)
	go func() {
		<-start
		_, err := s.Identity.TransferOwnership(ctx, tenant, from, to, uuid.NewString())
		transferred <- err
	}()
	go func() {
		<-start
		edited <- s.Identity.UpdateMember(ctx, admin, tenant, to, nil, &suspended, nil, nil)
	}()
	close(start)
	transferErr, editErr := <-transferred, <-edited
	if !(transferErr == nil && errors.Is(editErr, identity.ErrLastTenantOwner)) && !(errors.Is(transferErr, identity.ErrForbidden) && editErr == nil) {
		t.Fatalf("unexpected concurrent results transfer=%v edit=%v", transferErr, editErr)
	}
	assertOneOwner := func() {
		t.Helper()
		var activeOwners int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM memberships m JOIN users u ON u.id=m.user_id
			WHERE m.tenant_id=$1 AND m.role='owner' AND m.status='active' AND u.status='active'`, tenant).Scan(&activeOwners); err != nil || activeOwners != 1 {
			t.Fatalf("active owners=%d err=%v", activeOwners, err)
		}
	}
	assertOneOwner()

	authExec(t, pool, `UPDATE memberships SET role='owner',status='active' WHERE tenant_id=$1`, tenant)
	start = make(chan struct{})
	demoted := make(chan error, 2)
	member := "member"
	for _, target := range []string{from, to} {
		go func() {
			<-start
			demoted <- s.Identity.UpdateMember(ctx, admin, tenant, target, &member, nil, nil, nil)
		}()
	}
	close(start)
	first, second := <-demoted, <-demoted
	if !(first == nil && errors.Is(second, identity.ErrLastTenantOwner)) && !(errors.Is(first, identity.ErrLastTenantOwner) && second == nil) {
		t.Fatalf("concurrent demotions first=%v second=%v", first, second)
	}
	assertOneOwner()
}
