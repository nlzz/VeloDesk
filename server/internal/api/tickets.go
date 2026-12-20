package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
	"velodesk-server/internal/hub"
)

type TicketHandler struct {
	store       database.Store
	realtimeHub *hub.RealtimeHub
	auditMgr    *audit.Manager
	jwtSecret   string
}

func NewTicketHandler(store database.Store, realtimeHub *hub.RealtimeHub, auditMgr *audit.Manager, jwtSecret string) *TicketHandler {
	return &TicketHandler{
		store:       store,
		realtimeHub: realtimeHub,
		auditMgr:    auditMgr,
		jwtSecret:   jwtSecret,
	}
}

func extractTicketToken(r *http.Request) string {
	if tok := strings.TrimSpace(r.Header.Get("X-Ticket-Token")); tok != "" {
		return tok
	}
	return strings.TrimSpace(r.URL.Query().Get("ticket_token"))
}

// HandleTickets lida com a listagem escopada e abertura validada de chamados.
func (h *TicketHandler) HandleTickets(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusUnauthorized, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		tickets, err := h.store.ListTickets(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar chamados")
			return
		}

		filtered := make([]database.Ticket, 0, len(tickets))
		switch role {
		case database.RoleSupportAgent:
			allowed, err := allowedCompanySet(r.Context(), h.store, tenantID, claims)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
				return
			}
			for _, t := range tickets {
				if t.TerminalProfile == database.TerminalProfileClientOnDemand &&
					t.ClientCompanyID != nil &&
					allowed[*t.ClientCompanyID] {
					filtered = append(filtered, t)
				}
			}
		case database.RoleInternalITSupport:
			for _, t := range tickets {
				if t.TerminalProfile == database.TerminalProfileCorporateManaged {
					filtered = append(filtered, t)
				}
			}
		default:
			filtered = tickets
		}
		JSONResponse(w, http.StatusOK, filtered)

	case http.MethodPost:
		var req struct {
			Subject         string     `json:"subject"`
			RequesterName   string     `json:"requester_name"`
			DeviceID        *uuid.UUID `json:"device_id,omitempty"`
			AgentID         string     `json:"agent_id,omitempty"`
			ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
			ScreenshotData  string     `json:"screenshot_data,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}

		if strings.TrimSpace(req.Subject) == "" || strings.TrimSpace(req.RequesterName) == "" {
			ErrorResponse(w, http.StatusBadRequest, "Assunto e solicitante são obrigatórios")
			return
		}

		// Validação autoritativa de dispositivo e herança de perfil/empresa-cliente.
		terminalProfile := database.TerminalProfileClientOnDemand
		clientCompanyID := req.ClientCompanyID
		agentID := strings.TrimSpace(req.AgentID)
		var deviceID *uuid.UUID

		var dev *database.Device
		var err error
		if req.DeviceID != nil && *req.DeviceID != uuid.Nil {
			dev, err = h.store.GetDeviceByID(r.Context(), tenantID, *req.DeviceID)
			if err != nil {
				ErrorResponse(w, http.StatusForbidden, "Dispositivo não pertence ao tenant efetivo")
				return
			}
		} else if agentID != "" {
			dev, err = h.store.GetDeviceByAgentID(r.Context(), tenantID, agentID)
			if err != nil {
				// Permite abertura manual sem dispositivo pré-cadastrado somente se client_company_id for válido.
				dev = nil
			}
		}

		if dev != nil {
			idCopy := dev.ID
			deviceID = &idCopy
			agentID = dev.AgentID
			terminalProfile = dev.TerminalProfile
			clientCompanyID = dev.ClientCompanyID
		} else if clientCompanyID != nil && *clientCompanyID != uuid.Nil {
			if _, err := h.store.GetClientCompanyByID(r.Context(), tenantID, *clientCompanyID); err != nil {
				ErrorResponse(w, http.StatusForbidden, "Empresa-cliente inválida para este tenant")
				return
			}
		}

		// Se autenticado como SUPPORT_AGENT ou INTERNAL_IT_SUPPORT, impede criação fora do escopo.
		if claims != nil {
			switch role {
			case database.RoleCorporateAuditor:
				ErrorResponse(w, http.StatusForbidden, "Auditor possui apenas permissão de leitura")
				return
			case database.RoleSupportAgent:
				if terminalProfile != database.TerminalProfileClientOnDemand || clientCompanyID == nil {
					ErrorResponse(w, http.StatusForbidden, "SUPPORT_AGENT só pode abrir chamado para CLIENT_ON_DEMAND da carteira")
					return
				}
				if ok, err := h.store.HasActivePortfolioAssignment(r.Context(), tenantID, claims.UserID, *clientCompanyID); err != nil || !ok {
					ErrorResponse(w, http.StatusForbidden, "Empresa-cliente fora da sua carteira")
					return
				}
			case database.RoleInternalITSupport:
				if terminalProfile != database.TerminalProfileCorporateManaged {
					ErrorResponse(w, http.StatusForbidden, "INTERNAL_IT_SUPPORT só pode abrir chamado para CORPORATE_MANAGED")
					return
				}
			}
		}

		ticket := &database.Ticket{
			ID:              uuid.New(),
			TenantID:        tenantID,
			DeviceID:        deviceID,
			AgentID:         agentID,
			TerminalProfile: terminalProfile,
			ClientCompanyID: clientCompanyID,
			RequesterName:   strings.TrimSpace(req.RequesterName),
			Subject:         strings.TrimSpace(req.Subject),
			Status:          database.TicketPending,
			ScreenshotData:  req.ScreenshotData,
		}

		if err := h.store.CreateTicket(r.Context(), ticket); err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao salvar chamado")
			return
		}

		category := hub.CategorySupport
		ccIDStr := ""
		if ticket.TerminalProfile == database.TerminalProfileCorporateManaged {
			category = hub.CategoryCorporate
		}
		if ticket.ClientCompanyID != nil {
			ccIDStr = ticket.ClientCompanyID.String()
		}

		h.realtimeHub.BroadcastToTenant(tenantID, hub.HubMessage{
			Type:            hub.TypeNewTicket,
			TenantID:        tenantID.String(),
			TicketID:        ticket.ID.String(),
			Category:        category,
			TargetProfile:   ticket.TerminalProfile,
			ClientCompanyID: ccIDStr,
			Payload: map[string]interface{}{
				"id":                ticket.ID,
				"subject":           ticket.Subject,
				"requester_name":    ticket.RequesterName,
				"agent_id":          ticket.AgentID,
				"terminal_profile":  ticket.TerminalProfile,
				"client_company_id": ccIDStr,
				"created_at":        ticket.CreatedAt,
			},
		})

		_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventTicketCreated, map[string]interface{}{
			"ticket_id":         ticket.ID.String(),
			"subject":           ticket.Subject,
			"requester":         ticket.RequesterName,
			"agent_id":          ticket.AgentID,
			"terminal_profile":  ticket.TerminalProfile,
			"client_company_id": ccIDStr,
		})

		ticketToken, _ := auth.GenerateTicketToken(h.jwtSecret, tenantID, ticket.ID, 7*24*time.Hour)
		JSONResponse(w, http.StatusCreated, map[string]interface{}{
			"id":                ticket.ID,
			"tenant_id":         ticket.TenantID,
			"device_id":         ticket.DeviceID,
			"agent_id":          ticket.AgentID,
			"terminal_profile":  ticket.TerminalProfile,
			"client_company_id": ticket.ClientCompanyID,
			"requester_name":    ticket.RequesterName,
			"subject":           ticket.Subject,
			"status":            ticket.Status,
			"screenshot_data":   ticket.ScreenshotData,
			"created_at":        ticket.CreatedAt,
			"updated_at":        ticket.UpdatedAt,
			"ticket_token":      ticketToken,
		})

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

func (h *TicketHandler) authorizeTicketAccess(r *http.Request, tenantID uuid.UUID, ticket *database.Ticket) (bool, string) {
	claims := getClaims(r)
	if claims != nil {
		role := canonicalRole(claims)
		switch role {
		case database.RoleCompanyAdmin, database.RoleCorporateAuditor, database.RolePlatformProvider:
			return true, role
		case database.RoleInternalITSupport:
			if ticket.TerminalProfile == database.TerminalProfileCorporateManaged {
				return true, role
			}
			return false, role
		case database.RoleSupportAgent:
			if ticket.TerminalProfile != database.TerminalProfileClientOnDemand || ticket.ClientCompanyID == nil {
				return false, role
			}
			ok, err := h.store.HasActivePortfolioAssignment(r.Context(), tenantID, claims.UserID, *ticket.ClientCompanyID)
			return err == nil && ok, role
		}
		return false, role
	}

	// Caminho sem JWT corporativo: exige obrigatoriamente ticket_token válido e restrito ao ticket_id.
	rawTok := extractTicketToken(r)
	if rawTok == "" {
		return false, ""
	}
	tClaims, err := auth.ValidateTicketToken(h.jwtSecret, rawTok)
	if err != nil || tClaims.TenantID != tenantID || tClaims.TicketID != ticket.ID {
		return false, ""
	}
	return true, "CLIENT"
}

// HandleTicketOperations lida com rotas aninhadas (/api/v1/tickets/:id/*).
func (h *TicketHandler) HandleTicketOperations(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusUnauthorized, "Tenant não identificado")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/tickets/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		ErrorResponse(w, http.StatusBadRequest, "ID do chamado ausente")
		return
	}

	ticketID, err := uuid.Parse(parts[0])
	if err != nil {
		ErrorResponse(w, http.StatusBadRequest, "ID do chamado inválido")
		return
	}

	ticket, err := h.store.GetTicketByID(r.Context(), tenantID, ticketID)
	if err != nil {
		ErrorResponse(w, http.StatusNotFound, "Chamado não encontrado")
		return
	}

	allowed, role := h.authorizeTicketAccess(r, tenantID, ticket)
	if !allowed {
		if getClaims(r) == nil {
			ErrorResponse(w, http.StatusUnauthorized, "Autenticação ou ticket_token válido obrigatório")
			return
		}
		ErrorResponse(w, http.StatusForbidden, "Chamado fora do seu escopo ou carteira")
		return
	}

	// Operações em /api/v1/tickets/:id
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			JSONResponse(w, http.StatusOK, ticket)

		case http.MethodPut:
			if role == "" || role == "CLIENT" || role == database.RoleCorporateAuditor {
				ErrorResponse(w, http.StatusForbidden, "Permissão insuficiente para alterar status do chamado")
				return
			}
			var req struct {
				Status string `json:"status"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				ErrorResponse(w, http.StatusBadRequest, "JSON inválido")
				return
			}
			if err := h.store.UpdateTicketStatus(r.Context(), tenantID, ticketID, req.Status); err != nil {
				ErrorResponse(w, http.StatusBadRequest, "Falha ao atualizar status do chamado")
				return
			}

			category := hub.CategorySupport
			ccIDStr := ""
			if ticket.TerminalProfile == database.TerminalProfileCorporateManaged {
				category = hub.CategoryCorporate
			}
			if ticket.ClientCompanyID != nil {
				ccIDStr = ticket.ClientCompanyID.String()
			}

			h.realtimeHub.BroadcastToTenant(tenantID, hub.HubMessage{
				Type:            hub.TypeTicketUpdate,
				TenantID:        tenantID.String(),
				TicketID:        ticketID.String(),
				Category:        category,
				TargetProfile:   ticket.TerminalProfile,
				ClientCompanyID: ccIDStr,
				Payload:         map[string]string{"status": req.Status},
			})

			JSONResponse(w, http.StatusOK, map[string]string{"status": req.Status})

		default:
			ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		}
		return
	}

	// Operações em /api/v1/tickets/:id/messages
	if parts[1] == "messages" {
		switch r.Method {
		case http.MethodGet:
			msgs, err := h.store.ListTicketMessages(r.Context(), tenantID, ticketID)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao buscar mensagens")
				return
			}
			if msgs == nil {
				msgs = []database.TicketMessage{}
			}
			JSONResponse(w, http.StatusOK, msgs)

		case http.MethodPost:
			if role == database.RoleCorporateAuditor {
				ErrorResponse(w, http.StatusForbidden, "Auditor possui apenas permissão de leitura")
				return
			}
			var req struct {
				SenderType string `json:"sender_type"` // USER, TECH
				SenderName string `json:"sender_name"`
				Message    string `json:"message"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				ErrorResponse(w, http.StatusBadRequest, "JSON inválido")
				return
			}
			if req.Message == "" || req.SenderName == "" {
				ErrorResponse(w, http.StatusBadRequest, "Mensagem e remetente são obrigatórios")
				return
			}
			if role == "CLIENT" {
				req.SenderType = "USER"
			}

			msg := &database.TicketMessage{
				ID:         uuid.New(),
				TenantID:   tenantID,
				TicketID:   ticketID,
				SenderType: req.SenderType,
				SenderName: req.SenderName,
				Message:    req.Message,
			}

			if err := h.store.AddTicketMessage(r.Context(), msg); err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao salvar mensagem")
				return
			}

			h.realtimeHub.BroadcastToTicket(ticketID, hub.HubMessage{
				Type:     hub.TypeTicketMessage,
				TenantID: tenantID.String(),
				TicketID: ticketID.String(),
				Payload:  msg,
			})

			JSONResponse(w, http.StatusCreated, msg)

		default:
			ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		}
		return
	}

	ErrorResponse(w, http.StatusNotFound, "Rota não encontrada")
}
