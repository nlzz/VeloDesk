package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

const teamPath = "/api/v1/tenants/users"

// teamTest é uma empresa com um gerente logado e a API dela.
type teamTest struct {
	*testing.T
	mux    *http.ServeMux
	store  database.Store
	cfg    *config.Config
	tenant *database.Tenant
	hub    *signaling.Hub
	admin  string
}

func newTeamTest(t *testing.T) *teamTest {
	t.Helper()
	mux, store, cfg, tenant, _, hub := setupTestHub(t)
	return &teamTest{T: t, mux: mux, store: store, cfg: cfg, tenant: tenant, hub: hub,
		admin: loginAs(t, store, cfg, tenant.ID, database.RoleCompanyAdmin)}
}

func (tt *teamTest) want(why string, rr *httptest.ResponseRecorder, status int) map[string]any {
	tt.Helper()
	if rr.Code != status {
		tt.Errorf("%s: esperava %d, obteve %d %s", why, status, rr.Code, rr.Body)
	}
	var got map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	return got
}

func (tt *teamTest) put(body map[string]any) *httptest.ResponseRecorder {
	return call(tt.mux, http.MethodPut, teamPath, tt.admin, body)
}

// create cadastra alguém pela API e devolve o id e o login já com a senha definitiva.
func (tt *teamTest) create(name, role string) (uuid.UUID, string) {
	tt.Helper()
	email := uuid.NewString() + "@alfa.com"
	got := tt.want("criar "+name, call(tt.mux, http.MethodPost, teamPath, tt.admin, map[string]string{"name": name, "email": email, "role": role}), http.StatusCreated)
	provisional, _ := got["provisional_password"].(string)
	first := tokenIn(tt.T, login(tt.mux, email, provisional))
	token := tokenIn(tt.T, changePassword(tt.mux, first, provisional, newPassword))
	return uuid.MustParse(got["id"].(string)), token
}

func (tt *teamTest) read(id uuid.UUID) *database.User {
	tt.Helper()
	user, err := tt.store.GetUserByIDGlobal(context.Background(), id)
	if err != nil {
		tt.Fatal(err)
	}
	return user
}

func (tt *teamTest) company(name string) *database.ClientCompany {
	tt.Helper()
	company := &database.ClientCompany{TenantID: tt.tenant.ID, Name: name, Slug: uuid.NewString()}
	if err := tt.store.CreateClientCompany(context.Background(), company); err != nil {
		tt.Fatal(err)
	}
	return company
}

func (tt *teamTest) master() string {
	tt.Helper()
	token := loginAs(tt.T, tt.store, tt.cfg, uuid.Nil, database.RolePlatformProvider)
	if err := tt.store.CreateBreakGlassGrant(context.Background(), &database.ProviderBreakGlassGrant{
		TenantID: tt.tenant.ID, ProviderUserID: userOf(tt.T, tt.cfg, token), ApprovedByUserID: userOf(tt.T, tt.cfg, tt.admin),
		Scope: database.BreakGlassScopeSupportDiagnostics, ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		tt.Fatal(err)
	}
	return token
}

func TestTeamAccessChangesAreImmediate(t *testing.T) {
	tt := newTeamTest(t)
	id, token := tt.create("Téo", database.RoleSupportAgent)
	devices := func(token string) int {
		return call(tt.mux, http.MethodGet, "/api/v1/devices", token, nil).Code
	}
	if code := devices(token); code != http.StatusOK {
		t.Fatalf("o técnico novo não entra: %d", code)
	}
	company := tt.company("Padaria")
	tt.want("vincular", call(tt.mux, http.MethodPost, "/api/v1/portfolios", tt.admin, map[string]any{"user_id": id, "client_company_id": company.ID}), http.StatusCreated)
	session := openSession(t, tt.hub, tt.store, newDevice(t, tt.store, tt.tenant.ID, &company.ID), token)

	tt.want("bloquear", tt.put(map[string]any{"user_id": id, "status": "BLOCKED"}), http.StatusOK)
	session.expectCut()
	if code := devices(token); code != http.StatusUnauthorized {
		t.Errorf("o bloqueado continuou na API: %d", code)
	}
	tt.want("desbloquear", tt.put(map[string]any{"user_id": id, "status": "ACTIVE"}), http.StatusOK)
	if code := devices(token); code != http.StatusUnauthorized {
		t.Errorf("desbloquear reviveu o login antigo: %d", code)
	}
	fresh := tokenIn(t, login(tt.mux, tt.read(id).Email, newPassword))

	reset := tt.want("redefinir", tt.put(map[string]any{"user_id": id, "reset_password": true}), http.StatusOK)
	provisional, _ := reset["provisional_password"].(string)
	if code := devices(fresh); code != http.StatusUnauthorized || len(provisional) != 19 {
		t.Errorf("redefinir a senha: %d, %d letras", code, len(provisional))
	}
	tokenIn(t, login(tt.mux, tt.read(id).Email, provisional))

	tt.want("virar auditor", tt.put(map[string]any{"user_id": id, "role": "CORPORATE_AUDITOR"}), http.StatusOK)
	if ok, _ := tt.store.HasActivePortfolioAssignment(context.Background(), tt.tenant.ID, id, company.ID); ok {
		t.Error("o auditor manteve a carteira de técnico")
	}
	rr := call(tt.mux, http.MethodGet, "/api/v1/portfolios", tt.admin, nil)
	if strings.TrimSpace(rr.Body.String()) != "[]" {
		t.Errorf("a lista trouxe vínculo desfeito: %s", rr.Body)
	}

	events, _ := tt.store.ListAuditEvents(context.Background(), tt.tenant.ID)
	names := map[string]int{}
	for _, e := range events {
		if e.Details["actor_name"] == "U" && e.Details["user_name"] == "Téo" {
			names[e.EventType]++
		}
		if strings.Contains(fmt.Sprint(e.Details), provisional) {
			t.Errorf("a senha foi parar na auditoria: %s", e.EventType)
		}
	}
	for _, kind := range []string{audit.EventUserCreated, audit.EventUserBlocked, audit.EventUserUnblocked, audit.EventUserPasswordReset, audit.EventUserRoleChanged} {
		if names[kind] != 1 {
			t.Errorf("%s com os nomes na auditoria: %d vezes", kind, names[kind])
		}
	}
}

func TestTeamRefusals(t *testing.T) {
	tt := newTeamTest(t)
	other := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := tt.store.CreateTenant(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	stranger := userOf(t, tt.cfg, loginAs(t, tt.store, tt.cfg, other.ID, database.RoleSupportAgent))
	me := userOf(t, tt.cfg, tt.admin)
	id, technician := tt.create("Téo", database.RoleSupportAgent)
	taken := tt.read(id).Email

	for _, tc := range []struct {
		why    string
		body   map[string]any
		status int
	}{
		{"bloquear a si mesmo", map[string]any{"user_id": me, "status": "BLOCKED"}, http.StatusForbidden},
		{"trocar o próprio papel", map[string]any{"user_id": me, "role": "SUPPORT_AGENT"}, http.StatusForbidden},
		{"provisória para si mesmo", map[string]any{"user_id": me, "reset_password": true}, http.StatusForbidden},
		{"alguém de outra empresa", map[string]any{"user_id": stranger, "status": "BLOCKED"}, http.StatusNotFound},
		{"promover a master", map[string]any{"user_id": id, "role": "PLATFORM_PROVIDER"}, http.StatusForbidden},
		{"papel inexistente", map[string]any{"user_id": id, "role": "CHEFE"}, http.StatusBadRequest},
		{"status inexistente", map[string]any{"user_id": id, "status": "FERIAS"}, http.StatusBadRequest},
		{"nada para mudar", map[string]any{"user_id": id}, http.StatusBadRequest},
		{"duas mudanças juntas", map[string]any{"user_id": id, "status": "BLOCKED", "role": "CORPORATE_AUDITOR"}, http.StatusBadRequest},
	} {
		tt.want(tc.why, tt.put(tc.body), tc.status)
	}
	create := func(token, name, email, role string) *httptest.ResponseRecorder {
		return call(tt.mux, http.MethodPost, teamPath, token, map[string]string{"name": name, "email": email, "role": role})
	}
	tt.want("criar um master", create(tt.admin, "X", "x@alfa.com", "PLATFORM_PROVIDER"), http.StatusForbidden)
	tt.want("e-mail repetido", create(tt.admin, "X", taken, "SUPPORT_AGENT"), http.StatusConflict)
	tt.want("sem nome", create(tt.admin, " ", "x@alfa.com", "SUPPORT_AGENT"), http.StatusBadRequest)
	tt.want("sem e-mail", create(tt.admin, "X", "alfa.com", "SUPPORT_AGENT"), http.StatusBadRequest)
	tt.want("técnico criando", create(technician, "X", "x@alfa.com", "SUPPORT_AGENT"), http.StatusForbidden)

	// Nem com liberação ativa o master cria um acesso que sobreviva a ela.
	company := tt.company("Padaria")
	link := map[string]any{"user_id": id, "client_company_id": company.ID}
	tt.want("vincular", call(tt.mux, http.MethodPost, "/api/v1/portfolios", tt.admin, link), http.StatusCreated)
	links, _ := tt.store.ListPortfolioAssignments(context.Background(), tt.tenant.ID, nil)
	master := tt.master()
	for _, tc := range []struct {
		method, path string
		body         map[string]any
		status       int
	}{
		{http.MethodGet, teamPath, nil, http.StatusOK},
		{http.MethodPost, teamPath, map[string]any{"name": "X", "email": "x@alfa.com", "role": "COMPANY_ADMIN"}, http.StatusForbidden},
		{http.MethodPut, teamPath, map[string]any{"user_id": id, "role": "COMPANY_ADMIN"}, http.StatusForbidden},
		{http.MethodPut, teamPath, map[string]any{"user_id": id, "reset_password": true}, http.StatusForbidden},
		{http.MethodPost, "/api/v1/portfolios", link, http.StatusForbidden},
		{http.MethodDelete, "/api/v1/portfolios/" + links[0].ID.String(), nil, http.StatusForbidden},
	} {
		raw, _ := json.Marshal(tc.body)
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(string(raw)))
		req.Header.Set("Authorization", "Bearer "+master)
		req.Header.Set("X-Tenant-Slug", tt.tenant.Slug)
		rr := httptest.NewRecorder()
		tt.mux.ServeHTTP(rr, req)
		tt.want("master: "+tc.method+" "+tc.path, rr, tc.status)
	}
	if got := tt.read(id); got.Role != database.RoleSupportAgent || got.Status != database.UserStatusActive || got.ProvisionalUntil != nil {
		t.Errorf("uma recusa mudou o usuário: %+v", got)
	}
}

// unrecordedStore é o banco sem conseguir gravar a auditoria.
type unrecordedStore struct{ database.Store }

func (unrecordedStore) AppendAuditEventAtomic(context.Context, uuid.UUID, func(*database.AuditEvent) (*database.AuditEvent, error)) (*database.AuditEvent, error) {
	return nil, errors.New("auditoria fora do ar")
}

func TestTeamChangesNeedARecordExceptTheBlock(t *testing.T) {
	tt := newTeamTest(t)
	id, _ := tt.create("Téo", database.RoleSupportAgent)
	before := *tt.read(id)
	tt.mux = http.NewServeMux()
	SetupRouter(tt.mux, unrecordedStore{tt.store}, tt.cfg, audit.NewManager([]byte("k")), tt.hub)

	tt.want("criar", call(tt.mux, http.MethodPost, teamPath, tt.admin, map[string]string{"name": "X", "email": "x@alfa.com", "role": "SUPPORT_AGENT"}), http.StatusServiceUnavailable)
	if _, err := tt.store.GetUserByEmailGlobal(context.Background(), "x@alfa.com"); !errors.Is(err, database.ErrNotFound) {
		t.Error("criou sem registro")
	}
	for why, body := range map[string]map[string]any{
		"papel":       {"role": "COMPANY_ADMIN"},
		"senha":       {"reset_password": true},
		"desbloquear": {"status": "ACTIVE"},
	} {
		body["user_id"] = id
		tt.want(why, tt.put(body), http.StatusServiceUnavailable)
	}
	if got := *tt.read(id); got.TokenVersion != before.TokenVersion {
		t.Errorf("mudou sem registro: %+v", got)
	}
	got := tt.want("bloquear", tt.put(map[string]any{"user_id": id, "status": "BLOCKED"}), http.StatusOK)
	if tt.read(id).Status != database.UserStatusBlocked || got["warning"] == nil {
		t.Errorf("o bloqueio precisa valer e avisar: %v", got)
	}
}
