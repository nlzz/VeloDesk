package signaling

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

// downStore simula o banco fora do ar na leitura do usuário.
type downStore struct{ database.Store }

func (downStore) GetUserByIDGlobal(context.Context, uuid.UUID) (*database.User, error) {
	return nil, errors.New("banco fora do ar")
}

func TestAuthenticateUserFollowsTheDatabase(t *testing.T) {
	ctx := context.Background()
	hub, device, admin := newTestHub(t, &config.Config{JWTSecret: "s"})
	// O token diz outro nome e outro papel: vale o que está no banco.
	token, err := auth.GenerateToken("s", admin.TenantID, admin.UserID, "Nome antigo", "velho@alfa.com", database.RoleSupportAgent, 0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := hub.AuthenticateUser(ctx, token)
	if err != nil || claims.Role != database.RoleCompanyAdmin || claims.Name != "Ana" || claims.MustChangePassword {
		t.Fatalf("login válido: %+v, %v", claims, err)
	}

	refused := func(why, token string) {
		t.Helper()
		if _, err := hub.AuthenticateUser(ctx, token); !errors.Is(err, auth.ErrInvalidToken) {
			t.Errorf("%s: esperava login recusado, obteve %v", why, err)
		}
	}
	change := func(c database.AccessChange) {
		t.Helper()
		c.TenantID, c.TargetID = admin.TenantID, admin.UserID
		if err := hub.store.ChangeUserAccess(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	login := func(version int) string {
		tok, _ := auth.GenerateToken("s", admin.TenantID, admin.UserID, "", "", database.RoleCompanyAdmin, version, time.Hour)
		return tok
	}

	ghost, _ := auth.GenerateToken("s", admin.TenantID, uuid.New(), "", "", database.RoleCompanyAdmin, 0, time.Hour)
	refused("usuário inexistente", ghost)
	other, _ := auth.GenerateToken("s", uuid.New(), admin.UserID, "", "", database.RoleCompanyAdmin, 0, time.Hour)
	refused("token de outra empresa", other)
	refused("token adulterado", token+"x")

	soon := time.Now().Add(time.Hour)
	change(database.AccessChange{PasswordHash: "h", ProvisionalUntil: &soon})
	refused("token de antes da troca de senha", token)
	if claims, err := hub.AuthenticateUser(ctx, login(1)); err != nil || !claims.MustChangePassword {
		t.Errorf("senha provisória: %+v, %v", claims, err)
	}
	past := time.Now().Add(-time.Second)
	change(database.AccessChange{PasswordHash: "h", ProvisionalUntil: &past})
	refused("senha provisória vencida", login(2))

	change(database.AccessChange{PasswordHash: "h"})
	change(database.AccessChange{Status: database.UserStatusBlocked})
	refused("usuário bloqueado", login(4))
	change(database.AccessChange{Status: database.UserStatusActive})
	refused("token de antes do bloqueio, depois de desbloquear", login(4))
	if _, err := hub.AuthenticateUser(ctx, login(5)); err != nil {
		t.Errorf("login novo depois de desbloquear: %v", err)
	}

	tenant, _ := hub.store.GetTenantByID(ctx, device.TenantID)
	tenant.Status = database.TenantStatusBlocked
	if err := hub.store.UpdateTenant(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	refused("empresa bloqueada", login(5))

	hub.store = downStore{hub.store}
	if _, err := hub.AuthenticateUser(ctx, login(5)); err == nil || errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("banco fora do ar não é login inválido: %v", err)
	}
}

func (st *sessionTest) block() {
	st.Helper()
	if err := st.hub.store.ChangeUserAccess(context.Background(), database.AccessChange{
		TenantID: st.admin.TenantID, TargetID: st.admin.UserID, Status: database.UserStatusBlocked,
	}); err != nil {
		st.Fatal(err)
	}
	st.hub.CutUser(st.admin.UserID, uuid.Nil)
}

func TestCutUserEndsTheRunningSession(t *testing.T) {
	st := newSessionTest(t)
	viewer, id := st.openSession()
	st.block()

	for side, c := range map[string]*Client{"terminal": st.agent, "técnico": viewer} {
		if msg := next[DisconnectMessage](st, c); msg.Type != TypeDisconnect || msg.SessionID != id || msg.Reason != "access_revoked" {
			t.Errorf("%s: %+v", side, msg)
		}
	}
	if n := st.hub.GetStats(); n.ActiveSessions != 0 || n.ActiveViewers != 0 {
		t.Errorf("sobrou acesso: %+v", n)
	}
	events, _ := st.hub.store.ListAuditEvents(context.Background(), st.admin.TenantID)
	ended := false
	for _, e := range events {
		ended = ended || e.Details["ended_by"] == "access_revoked"
	}
	if !ended {
		t.Error("a auditoria não diz que o acesso foi revogado")
	}

	// A mesma conexão não serve para voltar.
	st.send(viewer, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: st.device.AgentID, Code: "123456"})
	if msg := next[ConnectErrorMessage](st, viewer); msg.Type != TypeConnectError {
		t.Errorf("bloqueado pediu acesso: %+v", msg)
	}
	st.nothingFor(st.agent, "o bloqueado não pode chamar o terminal")
}

// lateStore bloqueia o usuário logo depois de ele ser lido, antes de a sessão existir.
type lateStore struct {
	database.Store
	after func()
}

func (s lateStore) GetUserByIDGlobal(ctx context.Context, id uuid.UUID) (*database.User, error) {
	user, err := s.Store.GetUserByIDGlobal(ctx, id)
	s.after()
	return user, err
}

func TestBlockWinsOverARequestInFlight(t *testing.T) {
	st := newSessionTest(t)
	real := st.hub.store
	st.hub.store = lateStore{real, func() {
		st.hub.store = real
		st.block()
	}}
	viewer := st.client(Identity{User: st.admin})
	st.send(viewer, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: st.device.AgentID, Code: "123456"})

	if msg := next[ConnectErrorMessage](st, viewer); msg.Type != TypeConnectError {
		t.Errorf("pedido em voo: %+v", msg)
	}
	st.nothingFor(st.agent, "o pedido foi feito antes do bloqueio, mas a sessão nasceria depois")
	if n := st.hub.GetStats().ActiveSessions; n != 0 {
		t.Errorf("sessão nasceu depois do bloqueio: %d", n)
	}
}
