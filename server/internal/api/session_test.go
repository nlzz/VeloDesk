package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

// ongoing é um atendimento em andamento, sem rede: o terminal e quem atende.
type ongoing struct {
	*testing.T
	hub           *signaling.Hub
	agent, viewer *signaling.Client
	deviceAgentID string
}

// openSession leva o usuário do token até um atendimento aprovado no terminal.
func openSession(t *testing.T, hub *signaling.Hub, store database.Store, device *database.Device, token string) *ongoing {
	t.Helper()
	claims, err := hub.AuthenticateUser(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	o := &ongoing{T: t, hub: hub, deviceAgentID: device.AgentID,
		agent:  signaling.NewClient(hub, nil, signaling.Identity{Device: device}),
		viewer: signaling.NewClient(hub, nil, signaling.Identity{User: claims}),
	}
	o.send(o.agent, signaling.RegisterMessage{Type: signaling.TypeRegister, Hostname: device.Hostname})
	o.expect(o.agent, signaling.TypeRegisterAck)
	o.ask()
	inc := o.expect(o.agent, signaling.TypeIncomingConnection)
	o.send(o.agent, signaling.ConsentMessage{Type: signaling.TypeConsentApproved, SessionID: inc["session_id"].(string)})
	o.expect(o.viewer, signaling.TypeConnectAck)
	return o
}

func (o *ongoing) send(from *signaling.Client, msg any) {
	raw, _ := json.Marshal(msg)
	o.hub.HandleMessage(from, raw)
}

func (o *ongoing) ask() {
	o.send(o.viewer, signaling.ConnectRequestMessage{Type: signaling.TypeConnectRequest, TargetID: o.deviceAgentID, Code: "123456"})
}

func (o *ongoing) expect(c *signaling.Client, kind string) map[string]any {
	o.Helper()
	select {
	case raw := <-c.Send:
		var msg map[string]any
		_ = json.Unmarshal(raw, &msg)
		if msg["type"] != kind {
			o.Fatalf("esperava %s, obteve %s", kind, raw)
		}
		return msg
	default:
		o.Fatalf("esperava %s, mas nada foi enviado", kind)
		return nil
	}
}

// expectCut confere que o servidor encerrou o atendimento dos dois lados.
func (o *ongoing) expectCut() {
	o.Helper()
	for _, c := range []*signaling.Client{o.agent, o.viewer} {
		if msg := o.expect(c, signaling.TypeDisconnect); msg["reason"] != "access_revoked" {
			o.Errorf("motivo do corte: %v", msg)
		}
	}
}

func newDevice(t *testing.T, store database.Store, tenantID uuid.UUID, company *uuid.UUID) *database.Device {
	t.Helper()
	device := &database.Device{TenantID: tenantID, AgentID: "111-222-333", Hostname: "pc", TerminalProfile: database.TerminalProfileCorporateManaged}
	if company != nil {
		device.TerminalProfile, device.ClientCompanyID = database.TerminalProfileClientOnDemand, company
	}
	if err := store.CreateDevice(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	return device
}

// call faz uma chamada da API com o login dado e devolve a resposta.
func call(mux http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func userOf(t *testing.T, cfg *config.Config, token string) uuid.UUID {
	t.Helper()
	claims, err := auth.ValidateToken(cfg.JWTSecret, token)
	if err != nil {
		t.Fatal(err)
	}
	return claims.UserID
}

func TestRevokingTheGrantCutsTheMaster(t *testing.T) {
	mux, store, cfg, tenant, _, hub := setupTestHub(t)
	admin := loginAs(t, store, cfg, tenant.ID, database.RoleCompanyAdmin)
	master := loginAs(t, store, cfg, uuid.Nil, database.RolePlatformProvider)
	grant := func(manager, scope string) string {
		rr := call(mux, http.MethodPost, "/api/v1/break-glass/grants", manager, map[string]any{
			"provider_user_id": userOf(t, cfg, master), "scope": scope, "reason": "Impressora fora do ar", "ttl_minutes": 60,
		})
		var got struct{ ID string }
		if _ = json.Unmarshal(rr.Body.Bytes(), &got); rr.Code != http.StatusCreated {
			t.Fatalf("liberação: %d %s", rr.Code, rr.Body)
		}
		return got.ID
	}
	revoke := func(manager, id string) {
		if rr := call(mux, http.MethodPost, "/api/v1/break-glass/grants/"+id+"/revoke", manager, nil); rr.Code != http.StatusOK {
			t.Fatalf("revogar: %d %s", rr.Code, rr.Body)
		}
	}
	support, auditing := grant(admin, database.BreakGlassScopeSupportDiagnostics), grant(admin, database.BreakGlassScopeAuditInspection)
	session := openSession(t, hub, store, newDevice(t, store, tenant.ID, nil), master)

	revoke(admin, auditing)
	if n := hub.GetStats().ActiveSessions; n != 1 {
		t.Fatalf("revogar outra liberação não pode derrubar o atendimento: %d", n)
	}

	beta := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := store.CreateTenant(context.Background(), beta); err != nil {
		t.Fatal(err)
	}
	betaAdmin := loginAs(t, store, cfg, beta.ID, database.RoleCompanyAdmin)
	revoke(betaAdmin, grant(betaAdmin, database.BreakGlassScopeSupportDiagnostics))
	if n := hub.GetStats().ActiveSessions; n != 1 {
		t.Fatalf("a Beta derrubou o atendimento de outra empresa: %d", n)
	}

	revoke(admin, support)
	session.expectCut()
}
