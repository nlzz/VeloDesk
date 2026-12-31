package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

func TestM1RBACStrictIsolationAndBreakGlass(t *testing.T) {
	ctx := context.Background()
	mux, store, cfg, tenant, _ := setupTestServer(t)

	// Segundo tenant para testar isolamento cross-tenant
	tenantB := &database.Tenant{Name: "Beta", Slug: "beta"}
	_ = store.CreateTenant(ctx, tenantB)

	// Cria usuários canônicos
	mkUser := func(tid uuid.UUID, email, role string) (*database.User, string) {
		u := &database.User{
			ID:           uuid.New(),
			TenantID:     tid,
			Name:         email,
			Email:        email,
			PasswordHash: "hash",
			Role:         role,
			Status:       database.UserStatusActive,
		}
		if err := store.CreateUser(ctx, u); err != nil {
			t.Fatalf("CreateUser %s: %v", email, err)
		}
		tok, err := auth.GenerateToken(cfg.JWTSecret, tid, u.ID, u.Name, u.Email, role, time.Hour)
		if err != nil {
			t.Fatalf("GenerateToken %s: %v", email, err)
		}
		return u, tok
	}

	_, providerTok := mkUser(uuid.Nil, "provider@velodesk.global", database.RolePlatformProvider)
	providerUser, _ := store.GetUserByEmailGlobal(ctx, "provider@velodesk.global")
	adminUser, adminTok := mkUser(tenant.ID, "admin@alfa.com", database.RoleCompanyAdmin)
	_, auditorTok := mkUser(tenant.ID, "auditor@alfa.com", database.RoleCorporateAuditor)
	_, internalTok := mkUser(tenant.ID, "it@alfa.com", database.RoleInternalITSupport)
	supportUser, supportTok := mkUser(tenant.ID, "agent1@alfa.com", database.RoleSupportAgent)

	// Cria empresas-clientes XYZ (na carteira) e WZ (fora da carteira)
	ccXYZ := &database.ClientCompany{TenantID: tenant.ID, Name: "Empresa XYZ", Slug: "xyz"}
	ccWZ := &database.ClientCompany{TenantID: tenant.ID, Name: "Empresa WZ", Slug: "wz"}
	_ = store.CreateClientCompany(ctx, ccXYZ)
	_ = store.CreateClientCompany(ctx, ccWZ)

	_ = store.AssignPortfolio(ctx, &database.PortfolioAssignment{
		TenantID:        tenant.ID,
		UserID:          supportUser.ID,
		ClientCompanyID: ccXYZ.ID,
		AssignedBy:      &adminUser.ID,
	})

	// Cria 3 dispositivos: XYZ (carteira), WZ (fora da carteira), CORP (interno)
	devXYZ := &database.Device{TenantID: tenant.ID, AgentID: "XYZ-01", Hostname: "PC-XYZ", Status: "ONLINE", TerminalProfile: database.TerminalProfileClientOnDemand, ClientCompanyID: &ccXYZ.ID}
	devWZ := &database.Device{TenantID: tenant.ID, AgentID: "WZ-01", Hostname: "PC-WZ", Status: "ONLINE", TerminalProfile: database.TerminalProfileClientOnDemand, ClientCompanyID: &ccWZ.ID}
	devCorp := &database.Device{TenantID: tenant.ID, AgentID: "CORP-01", Hostname: "PC-CORP", Status: "ONLINE", TerminalProfile: database.TerminalProfileCorporateManaged}
	_ = store.CreateDevice(ctx, devXYZ)
	_ = store.CreateDevice(ctx, devWZ)
	_ = store.CreateDevice(ctx, devCorp)

	// Grupos e tags segregados
	_ = store.CreateDeviceGroup(ctx, &database.DeviceGroup{TenantID: tenant.ID, Name: "Diretoria", TerminalProfile: database.TerminalProfileCorporateManaged})
	_ = store.CreateDeviceGroup(ctx, &database.DeviceGroup{TenantID: tenant.ID, Name: "Clientes XYZ", TerminalProfile: database.TerminalProfileClientOnDemand, ClientCompanyID: &ccXYZ.ID})
	_ = store.CreateTag(ctx, &database.Tag{TenantID: tenant.ID, Name: "Interno", ColorHex: "#000000", TerminalProfile: database.TerminalProfileCorporateManaged})
	_ = store.CreateTag(ctx, &database.Tag{TenantID: tenant.ID, Name: "XYZ-VIP", ColorHex: "#10B981", TerminalProfile: database.TerminalProfileClientOnDemand, ClientCompanyID: &ccXYZ.ID})

	req := func(method, path, token string, body interface{}, headers map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		r := httptest.NewRequest(method, path, &buf)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}

	// Critério 1: SUPPORT_AGENT recebe 403 em auditoria, monitoramento e admin
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/audit/events"},
		{http.MethodGet, "/api/v1/audit/verify"},
		{http.MethodGet, "/api/v1/monitoring/policy"},
		{http.MethodGet, "/api/v1/admin/users"},
		{http.MethodGet, "/api/v1/admin/tenants"},
	} {
		rr := req(tc.method, tc.path, supportTok, map[string]string{"agent_id": "X", "hostname": "Y"}, nil)
		if rr.Code != http.StatusForbidden {
			t.Errorf("SUPPORT_AGENT %s %s: esperava 403, obteve %d (%s)", tc.method, tc.path, rr.Code, rr.Body.String())
		}
	}

	// Critério 2: SUPPORT_AGENT vê apenas CLIENT_ON_DEMAND da carteira (devXYZ), grupos e tags da carteira
	devRR := req(http.MethodGet, "/api/v1/devices", supportTok, nil, nil)
	var visibleDevs []database.Device
	_ = json.Unmarshal(devRR.Body.Bytes(), &visibleDevs)
	if len(visibleDevs) != 1 || visibleDevs[0].AgentID != "XYZ-01" {
		t.Fatalf("SUPPORT_AGENT deveria ver apenas XYZ-01, obteve: %+v", visibleDevs)
	}

	grpRR := req(http.MethodGet, "/api/v1/groups", supportTok, nil, nil)
	var visibleGroups []database.DeviceGroup
	_ = json.Unmarshal(grpRR.Body.Bytes(), &visibleGroups)
	if len(visibleGroups) != 1 || visibleGroups[0].Name != "Clientes XYZ" {
		t.Fatalf("SUPPORT_AGENT viu grupos indevidos: %+v", visibleGroups)
	}

	// Critério 3: INTERNAL_IT_SUPPORT recebe 403 em auditoria/monitoramento e vê apenas CORPORATE_MANAGED
	for _, path := range []string{"/api/v1/audit/events", "/api/v1/audit/verify", "/api/v1/monitoring/policy"} {
		if rr := req(http.MethodGet, path, internalTok, nil, nil); rr.Code != http.StatusForbidden {
			t.Errorf("INTERNAL_IT_SUPPORT %s: esperava 403, obteve %d", path, rr.Code)
		}
	}
	itDevRR := req(http.MethodGet, "/api/v1/devices", internalTok, nil, nil)
	var itDevs []database.Device
	_ = json.Unmarshal(itDevRR.Body.Bytes(), &itDevs)
	if len(itDevs) != 1 || itDevs[0].AgentID != "CORP-01" {
		t.Fatalf("INTERNAL_IT_SUPPORT deveria ver apenas CORP-01, obteve: %+v", itDevs)
	}

	// Critério 4: COMPANY_ADMIN recebe 403 em /api/v1/admin/users e não cria PLATFORM_PROVIDER em /api/v1/tenants/users
	if rr := req(http.MethodGet, "/api/v1/admin/users", adminTok, nil, nil); rr.Code != http.StatusForbidden {
		t.Errorf("COMPANY_ADMIN em /api/v1/admin/users: esperava 403, obteve %d", rr.Code)
	}
	if rr := req(http.MethodPost, "/api/v1/tenants/users", adminTok, map[string]string{
		"name": "Evil", "email": "evil@alfa.com", "password": "Password123!", "role": "SUPERADMIN",
	}, nil); rr.Code != http.StatusForbidden {
		t.Errorf("COMPANY_ADMIN criando SUPERADMIN: esperava 403, obteve %d", rr.Code)
	}

	// Critério 5: admin.go preserva CORPORATE_AUDITOR e INTERNAL_IT_SUPPORT e rejeita role inválida com 400
	if rr := req(http.MethodPost, "/api/v1/admin/users", providerTok, map[string]string{
		"tenant_id": tenant.ID.String(), "name": "Bad", "email": "bad@alfa.com", "password": "Password123!", "role": "PAPEL_INEXISTENTE",
	}, nil); rr.Code != http.StatusBadRequest {
		t.Errorf("Role inválida em /admin/users: esperava 400, obteve %d", rr.Code)
	}
	audRR := req(http.MethodPost, "/api/v1/admin/users", providerTok, map[string]string{
		"tenant_id": tenant.ID.String(), "name": "Novo Auditor", "email": "aud2@alfa.com", "password": "Password123!", "role": "AUDITOR",
	}, nil)
	var audResp map[string]interface{}
	_ = json.Unmarshal(audRR.Body.Bytes(), &audResp)
	if audRR.Code != http.StatusCreated || audResp["role"] != database.RoleCorporateAuditor {
		t.Fatalf("AUDITOR deveria ser normalizado para CORPORATE_AUDITOR, obteve %d %+v", audRR.Code, audResp)
	}

	// CORPORATE_AUDITOR consegue ler auditoria mas não inicia sessão
	if rr := req(http.MethodGet, "/api/v1/audit/events", auditorTok, nil, nil); rr.Code != http.StatusOK {
		t.Errorf("CORPORATE_AUDITOR GET /audit/events: esperava 200, obteve %d", rr.Code)
	}

	// Critério 6: /ws/hub rejeita conexão anônima apenas com ?tenant=<slug>
	wsAnonRR := req(http.MethodGet, "/ws/hub?tenant="+tenant.Slug, "", nil, nil)
	if wsAnonRR.Code != http.StatusUnauthorized {
		t.Errorf("/ws/hub anônimo: esperava 401, obteve %d", wsAnonRR.Code)
	}

	// Critério 7: PLATFORM_PROVIDER bloqueado sem break-glass e auditado com grant ativo
	headers := map[string]string{"X-Tenant-Slug": tenant.Slug}
	if rr := req(http.MethodGet, "/api/v1/audit/events", providerTok, nil, headers); rr.Code != http.StatusForbidden {
		t.Errorf("PLATFORM_PROVIDER sem break-glass em /audit/events: esperava 403, obteve %d", rr.Code)
	}
	if rr := req(http.MethodGet, "/api/v1/audit/verify", providerTok, nil, headers); rr.Code != http.StatusOK {
		t.Errorf("PLATFORM_PROVIDER em /audit/verify (sem payloads nominais): esperava 200, obteve %d", rr.Code)
	}

	grantRR := req(http.MethodPost, "/api/v1/break-glass/grants", adminTok, map[string]interface{}{
		"provider_user_id": providerUser.ID.String(),
		"scope":            database.BreakGlassScopeAuditInspection,
		"reason":           "Auditoria técnica conjunta",
		"ttl_minutes":      60,
	}, nil)
	if grantRR.Code != http.StatusCreated {
		t.Fatalf("Falha ao criar grant break-glass: %d %s", grantRR.Code, grantRR.Body.String())
	}

	if rr := req(http.MethodGet, "/api/v1/audit/events", providerTok, nil, headers); rr.Code != http.StatusOK {
		t.Fatalf("PLATFORM_PROVIDER com break-glass em /audit/events: esperava 200, obteve %d %s", rr.Code, rr.Body.String())
	}

	// O administrador conhece o e-mail do provedor, não o ID; e só um provedor pode ser liberado.
	byEmail := func(email string) int {
		return req(http.MethodPost, "/api/v1/break-glass/grants", adminTok, map[string]interface{}{
			"provider_email": email, "scope": database.BreakGlassScopeSupportDiagnostics, "reason": "Impressora fora do ar",
		}, nil).Code
	}
	for _, email := range []string{"agent1@alfa.com", "ninguem@velodesk.global", ""} {
		if code := byEmail(email); code != http.StatusBadRequest {
			t.Errorf("liberação para %q: esperava 400, obteve %d", email, code)
		}
	}
	if rr := req(http.MethodGet, "/api/v1/devices", providerTok, nil, headers); rr.Code != http.StatusForbidden {
		t.Errorf("provedor sem liberação de suporte em /devices: esperava 403, obteve %d", rr.Code)
	}
	if code := byEmail("  Provider@VeloDesk.global "); code != http.StatusCreated {
		t.Fatalf("liberação por e-mail: esperava 201, obteve %d", code)
	}
	if rr := req(http.MethodGet, "/api/v1/devices", providerTok, nil, headers); rr.Code != http.StatusOK {
		t.Errorf("provedor liberado em /devices: esperava 200, obteve %d", rr.Code)
	}

	events, _ := store.ListAuditEvents(ctx, tenant.ID)
	foundBG := false
	for _, e := range events {
		if e.EventType == audit.EventBreakGlassAccess {
			foundBG = true
			break
		}
	}
	if !foundBG {
		t.Fatal("Evento PROVIDER_BREAK_GLASS_ACCESS não foi registrado na cadeia imutável")
	}

	// Ticket cross-tenant device attachment deve ser bloqueado e ticket_token deve validar acesso sem JWT
	if rr := req(http.MethodPost, "/api/v1/tickets", "", map[string]string{"subject": "Spam", "requester_name": "X"}, map[string]string{"X-Tenant-Slug": tenant.Slug}); rr.Code != http.StatusUnauthorized {
		t.Errorf("chamado sem login: esperava 401, obteve %d", rr.Code)
	}
	_, adminBTok := mkUser(tenantB.ID, "admin@beta.com", database.RoleCompanyAdmin)
	badTicketRR := req(http.MethodPost, "/api/v1/tickets", adminBTok, map[string]interface{}{
		"subject": "Tentativa", "requester_name": "X", "device_id": devXYZ.ID.String(),
	}, map[string]string{"X-Tenant-Slug": tenantB.Slug})
	if badTicketRR.Code != http.StatusForbidden {
		t.Errorf("Cross-tenant device attachment em ticket: esperava 403, obteve %d", badTicketRR.Code)
	}

	okTicketRR := req(http.MethodPost, "/api/v1/tickets", adminTok, map[string]interface{}{
		"subject": "Ajuda XYZ", "requester_name": "Cliente XYZ", "device_id": devXYZ.ID.String(),
	}, map[string]string{"X-Tenant-Slug": tenant.Slug})
	if okTicketRR.Code != http.StatusCreated {
		t.Fatalf("POST /tickets válido falhou: %d %s", okTicketRR.Code, okTicketRR.Body.String())
	}
	var ticketResp map[string]interface{}
	_ = json.Unmarshal(okTicketRR.Body.Bytes(), &ticketResp)
	tID := ticketResp["id"].(string)
	tTok := ticketResp["ticket_token"].(string)

	// Sem JWT e sem ticket_token -> 401
	if rr := req(http.MethodGet, "/api/v1/tickets/"+tID, "", nil, headers); rr.Code != http.StatusUnauthorized {
		t.Errorf("GET /tickets/:id anônimo sem ticket_token: esperava 401, obteve %d", rr.Code)
	}
	// Com ticket_token válido -> 200
	if rr := req(http.MethodGet, "/api/v1/tickets/"+tID, "", nil, map[string]string{"X-Tenant-Slug": tenant.Slug, "X-Ticket-Token": tTok}); rr.Code != http.StatusOK {
		t.Errorf("GET /tickets/:id com ticket_token válido: esperava 200, obteve %d", rr.Code)
	}

	// Sessões e transferências segregadas por perfil e carteira
	for _, s := range []database.SessionLog{
		{TenantID: tenant.ID, SessionID: "sess-xyz", AgentID: "XYZ-01", TerminalProfile: devXYZ.TerminalProfile, ClientCompanyID: &ccXYZ.ID, Status: "ACTIVE"},
		{TenantID: tenant.ID, SessionID: "sess-corp", AgentID: "CORP-01", TerminalProfile: devCorp.TerminalProfile, Status: "ACTIVE"},
	} {
		if err := store.CreateSession(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	if rr := req(http.MethodPost, "/api/v1/sessions", supportTok, map[string]string{"session_id": "falsa", "agent_id": "XYZ-01"}, nil); rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("um usuário declarou uma sessão que o terminal não aprovou: obteve %d", rr.Code)
	}
	if rr := req(http.MethodGet, "/api/v1/sessions/sess-corp/transfers", supportTok, nil, nil); rr.Code != http.StatusForbidden {
		t.Errorf("SUPPORT_AGENT acessando transfers de sessão corporativa: esperava 403, obteve %d", rr.Code)
	}
	// CORPORATE_AUDITOR é estritamente somente leitura em mensagens de ticket e criação de transferências
	if rr := req(http.MethodPost, "/api/v1/tickets/"+tID+"/messages", auditorTok, map[string]string{
		"sender_type": "TECH", "sender_name": "Auditor", "message": "Teste",
	}, headers); rr.Code != http.StatusForbidden {
		t.Errorf("CORPORATE_AUDITOR POST /tickets/:id/messages: esperava 403, obteve %d", rr.Code)
	}
	if rr := req(http.MethodPost, "/api/v1/sessions/sess-corp/transfers", auditorTok, map[string]interface{}{
		"filename": "a.txt", "file_size": 10, "sha256_hash": "abc", "direction": "VIEWER_TO_AGENT", "status": "COMPLETED",
	}, headers); rr.Code != http.StatusForbidden {
		t.Errorf("CORPORATE_AUDITOR POST /sessions/:id/transfers: esperava 403, obteve %d", rr.Code)
	}
	sessListRR := req(http.MethodGet, "/api/v1/sessions", supportTok, nil, nil)
	var sessList []database.SessionLog
	_ = json.Unmarshal(sessListRR.Body.Bytes(), &sessList)
	if len(sessList) != 1 || sessList[0].SessionID != "sess-xyz" {
		t.Fatalf("SUPPORT_AGENT deveria ver apenas sess-xyz, obteve: %+v", sessList)
	}

	// Revogação de carteira remove imediatamente acesso do SUPPORT_AGENT a dispositivos e sessões da empresa revogada
	listPA, _ := store.ListPortfolioAssignments(ctx, tenant.ID, &supportUser.ID)
	if len(listPA) != 1 {
		t.Fatalf("Esperava 1 vínculo de carteira, obteve %d", len(listPA))
	}
	if rr := req(http.MethodDelete, "/api/v1/portfolios/"+listPA[0].ID.String(), adminTok, nil, nil); rr.Code != http.StatusOK {
		t.Fatalf("Falha ao revogar carteira: %d %s", rr.Code, rr.Body.String())
	}
	afterRevokeDevsRR := req(http.MethodGet, "/api/v1/devices", supportTok, nil, nil)
	var afterRevokeDevs []database.Device
	_ = json.Unmarshal(afterRevokeDevsRR.Body.Bytes(), &afterRevokeDevs)
	if len(afterRevokeDevs) != 0 {
		t.Fatalf("Após revogar carteira, SUPPORT_AGENT não deveria ver dispositivos: %+v", afterRevokeDevs)
	}
}
