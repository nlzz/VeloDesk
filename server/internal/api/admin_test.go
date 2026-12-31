package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
)

const adminUsersPath = "/api/v1/admin/users"

func (tt *teamTest) as(token, method, path string, body any) *httptest.ResponseRecorder {
	return call(tt.mux, method, path, token, body)
}

func TestAdminCreatesOnlyMastersAndTheFirstManager(t *testing.T) {
	tt := newTeamTest(t) // esta empresa já tem um gerente que entrou
	master := loginAs(t, tt.store, tt.cfg, uuid.Nil, database.RolePlatformProvider)
	create := func(tenant uuid.UUID, email, role string) *httptest.ResponseRecorder {
		return tt.as(master, http.MethodPost, adminUsersPath, map[string]any{"tenant_id": tenant, "name": "N", "email": email, "role": role})
	}
	got := tt.want("outro master", create(uuid.Nil, "m2@velodesk.test", "PLATFORM_PROVIDER"), http.StatusCreated)
	if password, _ := got["provisional_password"].(string); len(password) != 19 {
		t.Error("o master novo ficou sem senha provisória")
	}
	tt.want("técnico", create(tt.tenant.ID, "t@alfa.com", "SUPPORT_AGENT"), http.StatusForbidden)
	tt.want("gerente onde já há um", create(tt.tenant.ID, "g@alfa.com", "COMPANY_ADMIN"), http.StatusConflict)
	tt.want("papel inexistente", create(tt.tenant.ID, "g@alfa.com", "CHEFE"), http.StatusBadRequest)
	tt.want("empresa inexistente", create(uuid.New(), "g@alfa.com", "COMPANY_ADMIN"), http.StatusNotFound)
	tt.want("gerente sem empresa", create(uuid.Nil, "g@alfa.com", "COMPANY_ADMIN"), http.StatusBadRequest)

	empty := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := tt.store.CreateTenant(context.Background(), empty); err != nil {
		t.Fatal(err)
	}
	tt.want("primeiro gerente", create(empty.ID, "g1@beta.com", "COMPANY_ADMIN"), http.StatusCreated)
	// O primeiro perdeu a senha provisória e nunca entrou: a empresa ainda está sem gerente.
	tt.want("outro, se o primeiro nunca entrou", create(empty.ID, "g2@beta.com", "COMPANY_ADMIN"), http.StatusCreated)
	if events, _ := tt.store.ListAuditEvents(context.Background(), empty.ID); len(events) != 2 || events[0].Details["actor_name"] != "U" {
		t.Errorf("a empresa não vê na auditoria quem criou os gerentes: %+v", events)
	}
}

func TestAdminResetsAManagerOnlyWhenNobodyElseCan(t *testing.T) {
	tt := newTeamTest(t)
	master := loginAs(t, tt.store, tt.cfg, uuid.Nil, database.RolePlatformProvider)
	other := loginAs(t, tt.store, tt.cfg, uuid.Nil, database.RolePlatformProvider)
	manager := userOf(t, tt.cfg, tt.admin)
	technician, _ := tt.create("Téo", database.RoleSupportAgent)
	reset := func(id uuid.UUID) *httptest.ResponseRecorder {
		return tt.as(master, http.MethodPut, adminUsersPath, map[string]any{"user_id": id})
	}
	tt.want("técnico", reset(technician), http.StatusConflict)
	tt.want("outro master", reset(userOf(t, tt.cfg, other)), http.StatusForbidden)
	tt.want("ninguém", reset(uuid.New()), http.StatusNotFound)

	second, secondToken := tt.create("Bia", database.RoleCompanyAdmin)
	tt.want("há outro gerente", reset(manager), http.StatusConflict)
	tt.want("a Bia sai", tt.put(map[string]any{"user_id": second, "status": "BLOCKED"}), http.StatusOK)
	tt.want("gerente bloqueado", reset(second), http.StatusConflict)
	_ = secondToken

	// Um segundo gerente que ainda não fez o primeiro acesso não ajuda ninguém.
	tt.want("provisório", tt.as(tt.admin, http.MethodPost, teamPath, map[string]string{"name": "Caio", "email": "caio@alfa.com", "role": "COMPANY_ADMIN"}), http.StatusCreated)
	got := tt.want("único gerente", reset(manager), http.StatusOK)
	password, _ := got["provisional_password"].(string)
	tt.want("o login antigo caiu", tt.as(tt.admin, http.MethodGet, "/api/v1/devices", nil), http.StatusUnauthorized)
	tokenIn(t, login(tt.mux, tt.read(manager).Email, password))

	events, _ := tt.store.ListAuditEvents(context.Background(), tt.tenant.ID)
	resets := 0
	for _, e := range events {
		if e.EventType == audit.EventUserPasswordReset && e.Details["user_id"] == manager.String() {
			resets++
		}
	}
	if resets != 1 {
		t.Errorf("a empresa vê %d redefinições na auditoria", resets)
	}
	version := tt.read(manager).TokenVersion
	tt.mux = http.NewServeMux()
	SetupRouter(tt.mux, unrecordedStore{tt.store}, tt.cfg, audit.NewManager([]byte("k")), tt.hub)
	tt.want("sem registro", reset(manager), http.StatusServiceUnavailable)
	if tt.read(manager).TokenVersion != version {
		t.Error("redefiniu sem registrar")
	}
}

func TestAdminCreatesACompanyWithItsManager(t *testing.T) {
	tt := newTeamTest(t)
	master := loginAs(t, tt.store, tt.cfg, uuid.Nil, database.RolePlatformProvider)
	create := func(slug, email string) *httptest.ResponseRecorder {
		return tt.as(master, http.MethodPost, "/api/v1/admin/tenants", map[string]string{"name": "Beta", "slug": slug, "admin_email": email, "admin_password": "digitada-e-ignorada"})
	}
	got := tt.want("empresa com gerente", create("beta", "gerente@beta.com"), http.StatusCreated)
	password, _ := got["admin_password"].(string)
	if got["slug"] != "beta" || len(password) != 19 {
		t.Fatalf("a resposta não traz a empresa e a senha provisória: %v", got["slug"])
	}
	if rr := login(tt.mux, "gerente@beta.com", password); !strings.Contains(rr.Body.String(), `"must_change_password":true`) {
		t.Errorf("login do gerente novo: %d", rr.Code)
	}

	tt.want("e-mail já usado", create("gama", "GERENTE@beta.com"), http.StatusBadRequest)
	tt.want("e-mail inválido", create("gama", "gerente"), http.StatusBadRequest)
	if _, err := tt.store.GetTenantBySlug(context.Background(), "gama"); err == nil {
		t.Error("a empresa nasceu sem o gerente pedido")
	}
}

func TestAdminListShowsWhoNeverEntered(t *testing.T) {
	tt := newTeamTest(t)
	master := loginAs(t, tt.store, tt.cfg, uuid.Nil, database.RolePlatformProvider)
	tt.want("criar", tt.as(tt.admin, http.MethodPost, teamPath, map[string]string{"name": "Caio", "email": "caio@alfa.com", "role": "COMPANY_ADMIN"}), http.StatusCreated)
	rr := tt.as(master, http.MethodGet, adminUsersPath+"?tenant_id="+tt.tenant.ID.String(), nil)
	var users []database.User
	if err := json.Unmarshal(rr.Body.Bytes(), &users); err != nil || len(users) != 3 {
		t.Fatalf("lista: %d pessoas, %v", len(users), err)
	}
	for _, u := range users {
		if (u.ProvisionalUntil != nil) != (u.Name == "Caio") {
			t.Errorf("%s: %v", u.Name, u.ProvisionalUntil)
		}
	}
	if strings.Contains(rr.Body.String(), "argon2") {
		t.Error("a lista trouxe hash de senha")
	}
}

func TestLoginIgnoresTheCaseOfTheEmail(t *testing.T) {
	mux, _, _, tenant, _ := setupTestServer(t)
	for _, slug := range []string{"", tenant.Slug} {
		body := map[string]string{"slug": slug, "email": "Tech@Alfa.com", "password": "SenhaForte2026!"}
		if rr := call(mux, http.MethodPost, "/api/v1/auth/login", "", body); rr.Code != http.StatusOK {
			t.Errorf("login com maiúsculas (slug %q): %d %s", slug, rr.Code, rr.Body)
		}
	}
}
