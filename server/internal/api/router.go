package api

import (
	"log"
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
	"velodesk-server/internal/hub"
	"velodesk-server/internal/signaling"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Permite Web / PWA Cross-Origin
	},
}

// SetupRouter monta e orquestra todas as rotas da API REST e WebSockets do Hub (Módulo 01 — RBAC Estrito).
func SetupRouter(
	mux *http.ServeMux,
	store database.Store,
	cfg *config.Config,
	realtimeHub *hub.RealtimeHub,
	auditMgr *audit.Manager,
	sigHub *signaling.Hub,
) {
	authHandler := NewAuthHandler(store, cfg, auditMgr)
	adminHandler := NewAdminHandler(store, cfg)
	tenantHandler := NewTenantHandler(store, auditMgr)
	portfolioHandler := NewPortfolioHandler(store, realtimeHub, auditMgr)
	breakGlassHandler := NewBreakGlassHandler(store, auditMgr)
	deviceHandler := NewDeviceHandler(store, sigHub)
	enrollmentHandler := NewEnrollmentHandler(store, cfg, auditMgr)
	ticketHandler := NewTicketHandler(store, realtimeHub, auditMgr, cfg.JWTSecret)
	sessionHandler := NewSessionHandler(store, auditMgr)
	auditHandler := NewAuditHandler(store, auditMgr)

	// Middlewares base
	tenantMiddleware := TenantMiddleware(store)
	authMiddleware := AuthMiddleware(cfg.JWTSecret)
	optionalAuth := OptionalAuthMiddleware(cfg.JWTSecret)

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
	mux.HandleFunc("/api/v1/tenants/", tenantHandler.HandleGetPublicTenant)

	// 2. Administração Global Master (Exclusivo PLATFORM_PROVIDER — fecha escalação de COMPANY_ADMIN)
	mux.Handle("/api/v1/admin/tenants", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminTenants))))
	mux.Handle("/api/v1/admin/tenants/", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminTenantByID))))
	mux.Handle("/api/v1/admin/users", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminUsers))))
	mux.Handle("/api/v1/super-admin/tenants", authMiddleware(providerOnly(http.HandlerFunc(adminHandler.HandleAdminTenants))))

	// 3. Governança do Tenant: Usuários, Break-Glass, Empresas-Clientes e Carteiras
	mux.Handle("/api/v1/tenants/users", tenantMiddleware(authMiddleware(companyAdminOrBreakGlass(bgSupport(http.HandlerFunc(tenantHandler.HandleTenantUsers))))))
	mux.Handle("/api/v1/break-glass/grants", tenantMiddleware(authMiddleware(RequireRoles(database.RoleCompanyAdmin)(http.HandlerFunc(breakGlassHandler.HandleGrants)))))
	mux.Handle("/api/v1/break-glass/grants/", tenantMiddleware(authMiddleware(RequireRoles(database.RoleCompanyAdmin)(http.HandlerFunc(breakGlassHandler.HandleGrantAction)))))

	mux.Handle("/api/v1/client-companies", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(portfolioHandler.HandleClientCompanies))))))
	mux.Handle("/api/v1/client-companies/", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(portfolioHandler.HandleClientCompanyByID))))))
	mux.Handle("/api/v1/portfolios", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(portfolioHandler.HandlePortfolios))))))
	mux.Handle("/api/v1/portfolios/", tenantMiddleware(authMiddleware(companyAdminOrBreakGlass(bgSupport(http.HandlerFunc(portfolioHandler.HandlePortfolioByID))))))

	// 4. Dispositivos, Grupos e Tags (escopados por perfil e carteira)
	mux.Handle("/api/v1/devices", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(deviceHandler.HandleDevices))))))
	mux.Handle("/api/v1/devices/enrollment-links", authMiddleware(RequireRoles(database.RoleCompanyAdmin, database.RoleSupportAgent)(http.HandlerFunc(enrollmentHandler.HandleIssueLink))))
	mux.HandleFunc("GET /download/{file}", enrollmentHandler.HandleDownload)
	mux.Handle("/api/v1/devices/", tenantMiddleware(authMiddleware(companyAdminOrBreakGlass(bgSupport(http.HandlerFunc(deviceHandler.HandleDeviceTagAssign))))))
	mux.Handle("/api/v1/groups", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(deviceHandler.HandleGroups))))))
	mux.Handle("/api/v1/tags", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(deviceHandler.HandleTags))))))

	// 5. Chamados e Chat Helpdesk (GET exige JWT; POST valida device/tenant; /:id exige JWT ou ticket_token)
	mux.HandleFunc("/api/v1/tickets", func(w http.ResponseWriter, r *http.Request) {
		tenantMiddleware(optionalAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(ticketHandler.HandleTickets)))).ServeHTTP(w, r)
				return
			}
			if getClaims(r) != nil && isPlatformProviderRole(getClaims(r).Role) {
				bgSupport(http.HandlerFunc(ticketHandler.HandleTickets)).ServeHTTP(w, r)
				return
			}
			ticketHandler.HandleTickets(w, r)
		}))).ServeHTTP(w, r)
	})

	mux.HandleFunc("/api/v1/tickets/", func(w http.ResponseWriter, r *http.Request) {
		tenantMiddleware(optionalAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if getClaims(r) != nil && isPlatformProviderRole(getClaims(r).Role) {
				bgSupport(http.HandlerFunc(ticketHandler.HandleTicketOperations)).ServeHTTP(w, r)
				return
			}
			ticketHandler.HandleTicketOperations(w, r)
		}))).ServeHTTP(w, r)
	})

	// 6. Sessões e Transferências (escopadas por perfil e carteira)
	mux.Handle("/api/v1/sessions", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(sessionHandler.HandleSessions))))))
	mux.Handle("/api/v1/sessions/", tenantMiddleware(authMiddleware(operationalRoles(bgSupport(http.HandlerFunc(sessionHandler.HandleSessionOperations))))))

	// 7. Auditoria Forense (PROIBIÇÃO TOTAL para SUPPORT_AGENT e INTERNAL_IT_SUPPORT)
	mux.Handle("/api/v1/audit/events", tenantMiddleware(authMiddleware(auditEventsRoles(bgAudit(http.HandlerFunc(auditHandler.HandleAuditEvents))))))
	mux.Handle("/api/v1/audit/verify", tenantMiddleware(authMiddleware(auditVerifyRoles(http.HandlerFunc(auditHandler.HandleAuditVerify)))))

	// 8. Monitoramento Corporativo ("Somente Empresa para Funcionários" — barreira RBAC fail-closed desde M1)
	mux.Handle("/api/v1/monitoring/", tenantMiddleware(authMiddleware(monitoringRoles(bgMonitoring(http.HandlerFunc(HandleMonitoringReserved))))))

	// 9. WebSocket do Hub em Tempo Real (JWT obrigatório para tenantSubs; ticket_token assinado para cliente final)
	mux.HandleFunc("/ws/hub", func(w http.ResponseWriter, r *http.Request) {
		tokenStr := r.URL.Query().Get("token")
		ticketTokenStr := r.URL.Query().Get("ticket_token")
		ticketIDStr := r.URL.Query().Get("ticket_id")

		var (
			subTenantID uuid.UUID
			subUserID   uuid.UUID
			subRole     string
			allowedIDs  []uuid.UUID
			subTicketID uuid.UUID
		)

		if tokenStr != "" {
			claims, err := auth.ValidateToken(cfg.JWTSecret, tokenStr)
			if err != nil {
				ErrorResponse(w, http.StatusUnauthorized, "Token JWT inválido ou expirado")
				return
			}
			normRole, ok := database.NormalizeRole(claims.Role)
			if !ok {
				ErrorResponse(w, http.StatusForbidden, "Papel de usuário inválido")
				return
			}
			subTenantID = claims.TenantID
			subUserID = claims.UserID
			subRole = normRole

			if subRole == database.RoleSupportAgent && subTenantID != uuid.Nil {
				ids, err := store.ListAllowedClientCompanyIDs(r.Context(), subTenantID, subUserID)
				if err == nil {
					allowedIDs = ids
				}
			}
		} else if ticketTokenStr != "" {
			tClaims, err := auth.ValidateTicketToken(cfg.JWTSecret, ticketTokenStr)
			if err != nil {
				ErrorResponse(w, http.StatusUnauthorized, "ticket_token inválido ou expirado")
				return
			}
			subRole = "CLIENT"
			subTicketID = tClaims.TicketID
		} else {
			// Fecha inscrição anônima via ?tenant=<slug>
			ErrorResponse(w, http.StatusUnauthorized, "JWT ou ticket_token válido obrigatório para conectar ao Hub")
			return
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Printf("[RealtimeHub] Erro de upgrade WebSocket: %v", err)
			return
		}

		subID := uuid.New().String()
		subscriber := hub.NewSubscriber(subID, subTenantID, subRole)
		subscriber.UserID = subUserID
		if len(allowedIDs) > 0 {
			subscriber.SetPortfolio(allowedIDs)
		}
		realtimeHub.Register(subscriber)

		if subTicketID != uuid.Nil {
			realtimeHub.SubscribeTicket(subID, subTicketID)
		} else if ticketIDStr != "" && subTenantID != uuid.Nil {
			if tid, err := uuid.Parse(ticketIDStr); err == nil {
				if ticket, err := store.GetTicketByID(r.Context(), subTenantID, tid); err == nil {
					switch subRole {
					case database.RoleCompanyAdmin, database.RoleCorporateAuditor:
						realtimeHub.SubscribeTicket(subID, tid)
					case database.RoleInternalITSupport:
						if ticket.TerminalProfile == database.TerminalProfileCorporateManaged {
							realtimeHub.SubscribeTicket(subID, tid)
						}
					case database.RoleSupportAgent:
						if ticket.TerminalProfile == database.TerminalProfileClientOnDemand && ticket.ClientCompanyID != nil {
							if ok, err := store.HasActivePortfolioAssignment(r.Context(), subTenantID, subUserID, *ticket.ClientCompanyID); err == nil && ok {
								realtimeHub.SubscribeTicket(subID, tid)
							}
						}
					}
				}
			}
		}

		defer func() {
			realtimeHub.Unregister(subscriber)
			_ = conn.Close()
		}()

		go hub.PumpSubscriber(conn, subscriber)

		// Mantém a conexão aberta até o cliente encerrar
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	})
}
