package api

import (
	"net/http"

	"velodesk-server/internal/audit"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

// SetupRouter monta todas as rotas da API REST (Módulo 01 — RBAC Estrito).
func SetupRouter(
	mux *http.ServeMux,
	store database.Store,
	cfg *config.Config,
	auditMgr *audit.Manager,
	sigHub *signaling.Hub,
) {
	teamHandler := &TeamHandler{store: store, auditMgr: auditMgr, sigHub: sigHub}
	authHandler := NewAuthHandler(store, cfg, auditMgr, sigHub)
	adminHandler := NewAdminHandler(store, teamHandler)
	tenantHandler := NewTenantHandler(store)
	portfolioHandler := NewPortfolioHandler(store, auditMgr, sigHub)
	breakGlassHandler := NewBreakGlassHandler(store, auditMgr, sigHub)
	deviceHandler := NewDeviceHandler(store, sigHub)
	enrollmentHandler := NewEnrollmentHandler(store, cfg, auditMgr)
	ticketHandler := NewTicketHandler(store, auditMgr)
	sessionHandler := NewSessionHandler(store, auditMgr)
	auditHandler := NewAuditHandler(store, auditMgr)

	// Middlewares base
	tenantMiddleware := TenantMiddleware(store)
	authMiddleware := AuthMiddleware(sigHub.AuthenticateUser)

	// Grupos RBAC estritos (sem bypass silencioso para PLATFORM_PROVIDER)
	providerOnly := RequireRoles(database.RolePlatformProvider)
	companyAdminOrBreakGlass := RequireRoles(database.RoleCompanyAdmin, database.RolePlatformProvider)
	operationalRoles := RequireRoles(
		database.RoleCompanyAdmin,
		database.RoleCorporateAuditor,
		database.RoleInternalITSupport,
		database.RoleSupportAgent,
		database.RolePlatformProvider,
	)
	auditEventsRoles := RequireRoles(database.RoleCompanyAdmin, database.RoleCorporateAuditor, database.RolePlatformProvider)
	auditVerifyRoles := RequireRoles(database.RoleCompanyAdmin, database.RoleCorporateAuditor, database.RolePlatformProvider)
	monitoringRoles := RequireRoles(database.RoleCompanyAdmin, database.RoleCorporateAuditor, database.RolePlatformProvider)

	// Middlewares Break-Glass (no-op para usuários de tenant; obrigatórios para PLATFORM_PROVIDER)
	bgSupport := BreakGlassMiddleware(store, auditMgr, database.BreakGlassScopeSupportDiagnostics)
	bgAudit := BreakGlassMiddleware(store, auditMgr, database.BreakGlassScopeAuditInspection)
	bgMonitoring := BreakGlassMiddleware(store, auditMgr, database.BreakGlassScopeMonitoringInspection)

	// 1. Autenticação e Branding Público
	mux.HandleFunc("/api/v1/auth/login", authHandler.HandleTenantLogin)
	mux.Handle("/api/v1/auth/me", authMiddleware(http.HandlerFunc(authHandler.HandleMe)))
	mux.Handle(passwordPath, authMiddleware(http.HandlerFunc(authHandler.HandleChangePassword)))
	mux.HandleFunc("/api/v1/tenants/", tenantHandler.HandleGetPublicTenant)

	// 2. Administração Global Master (Exclusivo PLATFORM_PROVIDER — fecha escalação de COMPANY_ADMIN)
	mux.Handle("/api/v1/admin/tenants", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminTenants))))
	mux.Handle("/api/v1/admin/tenants/", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminTenantByID))))
	mux.Handle("/api/v1/admin/users", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminUsers))))
	mux.Handle("/api/v1/super-admin/tenants", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminTenants))))

	// 3. Governança do Tenant: Usuários, Break-Glass, Empresas-Clientes e Carteiras
	mux.Handle("/api/v1/tenants/users", tenantMiddleware(authMiddleware(companyAdminOrBreakGlass(bgSupport(http.HandlerFunc(teamHandler.HandleUsers))))))
	mux.Handle("/api/v1/break-glass/grants", tenantMiddleware(authMiddleware(RequireRoles(database.RoleCompanyAdmin)(http.HandlerFunc(breakGlassHandler.HandleGrants)))))
	mux.Handle("/api/v1/break-glass/grants/", tenantMiddleware(authMiddleware(RequireRoles(database.RoleCompanyAdmin)(http.HandlerFunc(breakGlassHandler.HandleGrantAction)))))

	mux.Handle("/api/v1/client-companies", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(portfolioHandler.HandleClientCompanies))))))
	mux.Handle("/api/v1/client-companies/", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(portfolioHandler.HandleClientCompanyByID))))))
	mux.Handle("/api/v1/support-button", tenantMiddleware(authMiddleware(companyAdminOrBreakGlass(bgSupport(handleSupportButton(store, sigHub, auditMgr))))))
	mux.Handle("/api/v1/portfolios", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(portfolioHandler.HandlePortfolios))))))
	mux.Handle("/api/v1/portfolios/", tenantMiddleware(authMiddleware(RequireRoles(database.RoleCompanyAdmin)(http.HandlerFunc(portfolioHandler.HandlePortfolioByID)))))

	// 4. Dispositivos, Grupos e Tags (escopados por perfil e carteira)
	mux.Handle("/api/v1/devices", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(deviceHandler.HandleDevices))))))
	mux.Handle("/api/v1/devices/enrollment-links", authMiddleware(RequireRoles(database.RoleCompanyAdmin, database.RoleSupportAgent)(http.HandlerFunc(enrollmentHandler.HandleIssueLink))))
	mux.HandleFunc("GET /download/{file}", enrollmentHandler.HandleDownload)
	mux.Handle("/api/v1/devices/", tenantMiddleware(authMiddleware(companyAdminOrBreakGlass(bgSupport(http.HandlerFunc(deviceHandler.HandleDeviceTagAssign))))))
	mux.Handle("/api/v1/groups", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(deviceHandler.HandleGroups))))))
	mux.Handle("/api/v1/tags", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(deviceHandler.HandleTags))))))

	// 5. Chamados e Chat Helpdesk (exigem JWT). O cliente pede suporte pelo /ws do terminal.
	mux.Handle("/api/v1/tickets", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(ticketHandler.HandleTickets))))))

	mux.Handle("/api/v1/tickets/", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(ticketHandler.HandleTicketOperations))))))

	// 6. Sessões e Transferências (escopadas por perfil e carteira)
	mux.Handle("/api/v1/sessions", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(sessionHandler.HandleSessions))))))
	mux.Handle("/api/v1/sessions/", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(sessionHandler.HandleSessionOperations))))))

	// 7. Auditoria Forense (PROIBIÇÃO TOTAL para SUPPORT_AGENT e INTERNAL_IT_SUPPORT)
	mux.Handle("/api/v1/audit/events", tenantMiddleware(authMiddleware(auditEventsRoles(bgAudit(http.HandlerFunc(auditHandler.HandleAuditEvents))))))
	mux.Handle("/api/v1/audit/verify", tenantMiddleware(authMiddleware(auditVerifyRoles(http.HandlerFunc(auditHandler.HandleAuditVerify)))))

	// 8. Monitoramento Corporativo ("Somente Empresa para Funcionários" — barreira RBAC fail-closed desde M1)
	mux.Handle("/api/v1/monitoring/", tenantMiddleware(authMiddleware(monitoringRoles(bgMonitoring(http.HandlerFunc(HandleMonitoringReserved))))))
}
