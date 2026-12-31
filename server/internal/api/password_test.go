package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

const newPassword = "umaSenhaBemLonga"

// provisionalUser cria um técnico com senha provisória válida até until.
func provisionalUser(t *testing.T, store database.Store, tenantID uuid.UUID, until time.Time) (email, password string) {
	t.Helper()
	password, hash, _, err := newProvisionalPassword()
	if err != nil {
		t.Fatal(err)
	}
	user := &database.User{TenantID: tenantID, Name: "Téo", Email: uuid.NewString() + "@alfa.com", PasswordHash: hash, Role: database.RoleSupportAgent, ProvisionalUntil: &until}
	if err := store.CreateUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	return user.Email, password
}

func login(mux http.Handler, email, password string) *httptest.ResponseRecorder {
	return call(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": email, "password": password})
}

func tokenIn(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var got struct{ Token string }
	if _ = json.Unmarshal(rr.Body.Bytes(), &got); rr.Code != http.StatusOK || got.Token == "" {
		t.Fatalf("esperava um token: %d %s", rr.Code, rr.Body)
	}
	return got.Token
}

func changePassword(mux http.Handler, token, current, next string) *httptest.ResponseRecorder {
	return call(mux, http.MethodPost, "/api/v1/auth/password", token, map[string]string{"current_password": current, "new_password": next})
}

func TestProvisionalPasswordFormat(t *testing.T) {
	password, hash, until, err := newProvisionalPassword()
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(password, "-")
	if len(password) != 19 || len(blocks) != 4 || strings.ToUpper(password) != password {
		t.Errorf("formato inesperado da provisória")
	}
	if ok, err := auth.VerifyPassword(password, hash); !ok || err != nil {
		t.Errorf("o hash não confere: %v", err)
	}
	if left := time.Until(until); left < 71*time.Hour || left > 72*time.Hour {
		t.Errorf("validade: %v", left)
	}
}

func TestProvisionalPasswordOnlyOpensItsOwnChange(t *testing.T) {
	mux, store, _, tenant, _ := setupTestServer(t)
	email, provisional := provisionalUser(t, store, tenant.ID, time.Now().Add(time.Hour))
	rr := login(mux, email, provisional)
	if !strings.Contains(rr.Body.String(), `"must_change_password":true`) {
		t.Fatalf("o login não avisa da troca: %s", rr.Body)
	}
	old := tokenIn(t, rr)

	if rr := call(mux, http.MethodGet, "/api/v1/auth/me", old, nil); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"must_change_password":true`) {
		t.Errorf("/auth/me: %d %s", rr.Code, rr.Body)
	}
	if rr := call(mux, http.MethodGet, "/api/v1/devices", old, nil); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), `"code":"password_change_required"`) {
		t.Errorf("a provisória abriu a API: %d %s", rr.Code, rr.Body)
	}

	for why, tc := range map[string][2]string{
		"senha atual errada": {"errada", newPassword},
		"nova com 14":        {provisional, "quatorze-letra"},
		"nova igual à atual": {provisional, provisional},
	} {
		if rr := changePassword(mux, old, tc[0], tc[1]); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: esperava 400, obteve %d %s", why, rr.Code, rr.Body)
		}
	}

	accented := strings.Repeat("ç", 15)
	fresh := tokenIn(t, changePassword(mux, old, provisional, accented))
	if rr := call(mux, http.MethodGet, "/api/v1/auth/me", old, nil); rr.Code != http.StatusUnauthorized {
		t.Errorf("o login anterior continuou valendo: %d", rr.Code)
	}
	if rr := call(mux, http.MethodGet, "/api/v1/devices", fresh, nil); rr.Code != http.StatusOK {
		t.Errorf("o login novo não funciona: %d %s", rr.Code, rr.Body)
	}
	if rr := login(mux, email, provisional); rr.Code != http.StatusUnauthorized {
		t.Errorf("a provisória continuou entrando: %d", rr.Code)
	}
	if rr := login(mux, email, accented); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"must_change_password":false`) {
		t.Errorf("login com a senha nova: %d %s", rr.Code, rr.Body)
	}

	events, _ := store.ListAuditEvents(context.Background(), tenant.ID)
	recorded := false
	for _, e := range events {
		recorded = recorded || (e.EventType == audit.EventUserPasswordChanged && e.Details["target_name"] == "Téo")
	}
	if !recorded {
		t.Error("a troca não ficou na auditoria")
	}
}

func TestExpiredProvisionalPasswordDoesNotEnter(t *testing.T) {
	mux, store, _, tenant, _ := setupTestServer(t)
	email, provisional := provisionalUser(t, store, tenant.ID, time.Now().Add(-time.Minute))
	rr := login(mux, email, provisional)
	if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "Senha provisória vencida. Peça outra a um gerente ou ao suporte da plataforma.") {
		t.Errorf("provisória vencida: %d %s", rr.Code, rr.Body)
	}
	if rr := login(mux, email, "outra"); rr.Code != http.StatusUnauthorized {
		t.Errorf("sem a senha certa, ninguém descobre que ela venceu: %d", rr.Code)
	}
}

func TestPasswordChangeCutsTheRunningSession(t *testing.T) {
	mux, store, cfg, tenant, user, hub := setupTestHub(t)
	company := &database.ClientCompany{TenantID: tenant.ID, Name: "C", Slug: "c"}
	if err := store.CreateClientCompany(context.Background(), company); err != nil {
		t.Fatal(err)
	}
	if err := store.AssignPortfolio(context.Background(), &database.PortfolioAssignment{TenantID: tenant.ID, UserID: user.ID, ClientCompanyID: company.ID}); err != nil {
		t.Fatal(err)
	}
	token := tokenOf(t, cfg, user)
	session := openSession(t, hub, store, newDevice(t, store, tenant.ID, &company.ID), token)
	tokenIn(t, changePassword(mux, token, "SenhaForte2026!", newPassword))
	session.expectCut()
}

func TestWrongCurrentPasswordsDoNotLockTheOffice(t *testing.T) {
	mux, _, cfg, _, user := setupTestServer(t)
	token := tokenOf(t, cfg, user)
	for range maxLoginFailures {
		if rr := changePassword(mux, token, "errada", newPassword); rr.Code != http.StatusBadRequest {
			t.Fatalf("senha errada: %d", rr.Code)
		}
	}
	if rr := changePassword(mux, token, "SenhaForte2026!", newPassword); rr.Code != http.StatusTooManyRequests {
		t.Errorf("esperava 429, obteve %d", rr.Code)
	}
	if rr := login(mux, user.Email, "SenhaForte2026!"); rr.Code != http.StatusOK {
		t.Errorf("o login do mesmo endereço travou: %d %s", rr.Code, rr.Body)
	}
}

// resetFirstStore grava a redefinição feita pelo gerente logo antes da troca feita pelo dono da conta.
type resetFirstStore struct{ database.Store }

func (s resetFirstStore) ChangeUserAccess(ctx context.Context, c database.AccessChange) error {
	until := time.Now().Add(time.Hour)
	reset := database.AccessChange{TenantID: c.TenantID, TargetID: c.TargetID, PasswordHash: "redefinida", ProvisionalUntil: &until}
	if err := s.Store.ChangeUserAccess(ctx, reset); err != nil {
		return err
	}
	return s.Store.ChangeUserAccess(ctx, c)
}

func TestManagerResetWinsOverPasswordChange(t *testing.T) {
	_, store, cfg, _, user, hub := setupTestHub(t)
	mux := http.NewServeMux()
	SetupRouter(mux, resetFirstStore{store}, cfg, audit.NewManager([]byte("k")), hub)
	if rr := changePassword(mux, tokenOf(t, cfg, user), "SenhaForte2026!", newPassword); rr.Code != http.StatusConflict {
		t.Errorf("esperava 409, obteve %d %s", rr.Code, rr.Body)
	}
	if got, _ := store.GetUserByIDGlobal(context.Background(), user.ID); got.PasswordHash != "redefinida" || got.ProvisionalUntil == nil {
		t.Errorf("a redefinição do gerente foi atropelada: %+v", got)
	}
}

func tokenOf(t *testing.T, cfg *config.Config, user *database.User) string {
	t.Helper()
	token, err := auth.GenerateToken(cfg.JWTSecret, user.TenantID, user.ID, user.Name, user.Email, user.Role, user.TokenVersion, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return token
}
