package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

func TestOnlyTheManagerChangesTheSupportButton(t *testing.T) {
	mux, store, cfg, tenant, _ := setupTestServer(t)
	ctx := context.Background()
	other := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := store.CreateTenant(ctx, other); err != nil {
		t.Fatal(err)
	}
	mine := &database.ClientCompany{TenantID: tenant.ID, Name: "Minha", Slug: "minha"}
	foreign := &database.ClientCompany{TenantID: other.ID, Name: "Alheia", Slug: "alheia"}
	for _, cc := range []*database.ClientCompany{mine, foreign} {
		if err := store.CreateClientCompany(ctx, cc); err != nil {
			t.Fatal(err)
		}
	}
	do := func(method, role string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1/support-button", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+loginAs(t, store, cfg, tenant.ID, role))
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	list := func() map[uuid.UUID]bool {
		t.Helper()
		rr := do(http.MethodGet, database.RoleCompanyAdmin, nil)
		var items []supportButton
		if err := json.Unmarshal(rr.Body.Bytes(), &items); err != nil || rr.Code != http.StatusOK {
			t.Fatalf("lista: %d %s", rr.Code, rr.Body)
		}
		enabled := map[uuid.UUID]bool{}
		for _, item := range items {
			enabled[item.ClientCompanyID] = item.Enabled
		}
		return enabled
	}

	off := func(id uuid.UUID) supportButton { return supportButton{ClientCompanyID: id} }
	for _, role := range []string{database.RoleSupportAgent, database.RoleInternalITSupport, database.RoleCorporateAuditor} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			if rr := do(method, role, off(mine.ID)); rr.Code != http.StatusForbidden {
				t.Errorf("%s %s: esperava 403, obteve %d", role, method, rr.Code)
			}
		}
	}
	if got := list(); len(got) != 2 || !got[mine.ID] || !got[uuid.Nil] {
		t.Fatalf("deveria nascer ligado para a empresa e os internos: %v", got)
	}

	if rr := do(http.MethodPut, database.RoleCompanyAdmin, off(foreign.ID)); rr.Code != http.StatusNotFound {
		t.Fatalf("empresa de outro tenant: esperava 404, obteve %d", rr.Code)
	}
	if rr := do(http.MethodPut, database.RoleCompanyAdmin, off(mine.ID)); rr.Code != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d: %s", rr.Code, rr.Body)
	}
	if got := list(); got[mine.ID] || !got[uuid.Nil] {
		t.Fatalf("desligou o que não devia: %v", got)
	}
	if events, _ := store.ListAuditEvents(ctx, tenant.ID); len(events) == 0 || events[len(events)-1].EventType != "SUPPORT_BUTTON_CHANGED" {
		t.Fatalf("a mudança não foi registrada: %+v", events)
	}
}

func TestSuspendAndRenameACompany(t *testing.T) {
	tt := newTeamTest(t)
	company, other := tt.company("Padaria"), tt.company("Oficina")
	path := "/api/v1/client-companies/" + company.ID.String()
	put := func(body map[string]any) *httptest.ResponseRecorder {
		return tt.as(tt.admin, http.MethodPut, path, body)
	}
	_, technician := tt.create("Téo", database.RoleSupportAgent)
	link := map[string]any{"client_company_id": company.ID}
	ticket := map[string]any{"subject": "Ajuda", "requester_name": "Caixa", "client_company_id": company.ID}

	tt.want("nome em branco", put(map[string]any{"name": "  "}), http.StatusBadRequest)
	tt.want("nome repetido", put(map[string]any{"name": "Oficina"}), http.StatusConflict)
	tt.want("status inventado", put(map[string]any{"status": "FERIAS"}), http.StatusBadRequest)
	tt.want("empresa nova com nome repetido", tt.as(tt.admin, http.MethodPost, "/api/v1/client-companies", map[string]any{"name": "Oficina", "slug": "nova"}), http.StatusConflict)
	if got := tt.want("renomear", put(map[string]any{"name": " Padaria Real "}), http.StatusOK); got["name"] != "Padaria Real" || got["status"] != "ACTIVE" {
		t.Errorf("renomear: %v", got)
	}

	if got := tt.want("suspender", put(map[string]any{"status": "SUSPENDED"}), http.StatusOK); got["name"] != "Padaria Real" || got["status"] != "SUSPENDED" {
		t.Errorf("suspender: %v", got)
	}
	tt.want("link novo", tt.as(tt.admin, http.MethodPost, "/api/v1/devices/enrollment-links", link), http.StatusConflict)
	tt.want("chamado novo", tt.as(tt.admin, http.MethodPost, "/api/v1/tickets", ticket), http.StatusConflict)
	tt.want("quem não atende a empresa não descobre", tt.as(technician, http.MethodPost, "/api/v1/devices/enrollment-links", link), http.StatusForbidden)
	link["client_company_id"] = other.ID
	tt.want("as outras seguem", tt.as(tt.admin, http.MethodPost, "/api/v1/devices/enrollment-links", link), http.StatusCreated)

	tt.want("reativar", put(map[string]any{"status": "ACTIVE"}), http.StatusOK)
	tt.want("chamado depois de reativar", tt.as(tt.admin, http.MethodPost, "/api/v1/tickets", ticket), http.StatusCreated)

	events, _ := tt.store.ListAuditEvents(context.Background(), tt.tenant.ID)
	seen := map[any]int{}
	for _, e := range events {
		if e.EventType == "CLIENT_COMPANY_UPDATED" && e.Details["name"] == "Padaria Real" && e.Details["actor_name"] == "U" {
			seen[e.Details["status"]]++
		}
	}
	if seen["SUSPENDED"] != 1 || seen["ACTIVE"] != 2 {
		t.Errorf("auditoria das mudanças: %v", seen)
	}
}

func TestSuspendHidesTheButtonOnTheConnectedTerminal(t *testing.T) {
	tt := newTeamTest(t)
	company := tt.company("Padaria")
	session := openSession(t, tt.hub, tt.store, newDevice(t, tt.store, tt.tenant.ID, &company.ID), tt.admin)
	tt.want("suspender", tt.as(tt.admin, http.MethodPut, "/api/v1/client-companies/"+company.ID.String(), map[string]any{"status": "SUSPENDED"}), http.StatusOK)
	if msg := session.expect(session.agent, "support_policy"); msg["enabled"] == true {
		t.Errorf("o botão continuou: %v", msg)
	}
	if tt.hub.GetStats().ActiveSessions != 1 {
		t.Error("suspender derrubou o atendimento em andamento")
	}
}
