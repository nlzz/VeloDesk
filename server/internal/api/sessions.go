package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
)

type SessionHandler struct {
	store    database.Store
	auditMgr *audit.Manager
}

func NewSessionHandler(store database.Store, auditMgr *audit.Manager) *SessionHandler {
	return &SessionHandler{
		store:    store,
		auditMgr: auditMgr,
	}
}

func (h *SessionHandler) canAccessSession(r *http.Request, tenantID uuid.UUID, s *database.SessionLog) bool {
	claims := getClaims(r)
	role := canonicalRole(claims)
	switch role {
	case database.RoleCompanyAdmin, database.RoleCorporateAuditor, database.RolePlatformProvider:
		return true
	case database.RoleInternalITSupport:
		return s.TerminalProfile == database.TerminalProfileCorporateManaged
	case database.RoleSupportAgent:
		if s.TerminalProfile != database.TerminalProfileClientOnDemand || s.ClientCompanyID == nil {
			return false
		}
		ok, err := h.store.HasActivePortfolioAssignment(r.Context(), tenantID, claims.UserID, *s.ClientCompanyID)
		return err == nil && ok
	default:
		return false
	}
}

// HandleSessions gerencia listagem escopada e início de sessões de controle remoto.
func (h *SessionHandler) HandleSessions(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		sessions, err := h.store.ListSessions(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar sessões")
			return
		}

		filtered := make([]database.SessionLog, 0, len(sessions))
		switch role {
		case database.RoleSupportAgent:
			allowed, err := allowedCompanySet(r.Context(), h.store, tenantID, claims)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
				return
			}
			for _, s := range sessions {
				if s.TerminalProfile == database.TerminalProfileClientOnDemand &&
					s.ClientCompanyID != nil &&
					allowed[*s.ClientCompanyID] {
					filtered = append(filtered, s)
				}
			}
		case database.RoleInternalITSupport:
			for _, s := range sessions {
				if s.TerminalProfile == database.TerminalProfileCorporateManaged {
					filtered = append(filtered, s)
				}
			}
		default:
			filtered = sessions
		}
		JSONResponse(w, http.StatusOK, filtered)

	case http.MethodPost:
		if role == database.RoleCorporateAuditor {
			ErrorResponse(w, http.StatusForbidden, "Auditor possui apenas permissão de leitura")
			return
		}
		var req struct {
			SessionID string `json:"session_id"`
			AgentID   string `json:"agent_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		if req.SessionID == "" || req.AgentID == "" {
			ErrorResponse(w, http.StatusBadRequest, "session_id e agent_id são obrigatórios")
			return
		}

		dev, err := h.store.GetDeviceByAgentID(r.Context(), tenantID, req.AgentID)
		if err != nil {
			ErrorResponse(w, http.StatusNotFound, "Dispositivo não encontrado neste tenant")
			return
		}

		if role == database.RoleSupportAgent {
			if dev.TerminalProfile != database.TerminalProfileClientOnDemand || dev.ClientCompanyID == nil {
				ErrorResponse(w, http.StatusForbidden, "SUPPORT_AGENT não pode iniciar sessão em terminal corporativo")
				return
			}
			ok, err := h.store.HasActivePortfolioAssignment(r.Context(), tenantID, claims.UserID, *dev.ClientCompanyID)
			if err != nil || !ok {
				ErrorResponse(w, http.StatusForbidden, "Dispositivo fora da sua carteira")
				return
			}
		} else if role == database.RoleInternalITSupport && dev.TerminalProfile != database.TerminalProfileCorporateManaged {
			ErrorResponse(w, http.StatusForbidden, "INTERNAL_IT_SUPPORT só pode iniciar sessão em terminais CORPORATE_MANAGED")
			return
		}

		var techUserID *uuid.UUID
		var techName string
		if claims != nil {
			uid := claims.UserID
			techUserID = &uid
			techName = claims.Name
		}

		session := &database.SessionLog{
			ID:              uuid.New(),
			TenantID:        tenantID,
			SessionID:       req.SessionID,
			AgentID:         dev.AgentID,
			TerminalProfile: dev.TerminalProfile,
			ClientCompanyID: dev.ClientCompanyID,
			TechUserID:      techUserID,
			TechName:        techName,
			Status:          "ACTIVE",
			StartedAt:       time.Now().UTC(),
		}

		if err := h.store.CreateSession(r.Context(), session); err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Falha ao registrar sessão")
			return
		}

		techIDStr := ""
		if techUserID != nil {
			techIDStr = techUserID.String()
		}
		_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventSessionStarted, map[string]interface{}{
			"session_id":       session.SessionID,
			"agent_id":         session.AgentID,
			"terminal_profile": session.TerminalProfile,
			"tech_id":          techIDStr,
			"tech_name":        techName,
		})

		JSONResponse(w, http.StatusCreated, session)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleSessionOperations lida com /api/v1/sessions/:id/*.
func (h *SessionHandler) HandleSessionOperations(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/sessions/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		ErrorResponse(w, http.StatusBadRequest, "SessionID ausente")
		return
	}
	sessionID := parts[0]

	sess, err := h.store.GetSessionBySessionID(r.Context(), tenantID, sessionID)
	if err != nil {
		ErrorResponse(w, http.StatusNotFound, "Sessão não encontrada")
		return
	}
	if !h.canAccessSession(r, tenantID, sess) {
		ErrorResponse(w, http.StatusForbidden, "Sessão fora do seu escopo ou carteira")
		return
	}

	if len(parts) >= 2 && parts[1] == "close" {
		if r.Method != http.MethodPost {
			ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
			return
		}
		var req struct {
			Status          string `json:"status"`
			DurationSeconds int    `json:"duration_seconds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Status == "" {
			req.Status = "CLOSED"
		}

		if err := h.store.CloseSession(r.Context(), tenantID, sessionID, req.Status, req.DurationSeconds); err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Falha ao encerrar sessão")
			return
		}

		_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventSessionEnded, map[string]interface{}{
			"session_id":       sessionID,
			"status":           req.Status,
			"duration_seconds": req.DurationSeconds,
		})

		JSONResponse(w, http.StatusOK, map[string]bool{"closed": true})
		return
	}

	if len(parts) >= 2 && parts[1] == "transfers" {
		switch r.Method {
		case http.MethodGet:
			transfers, err := h.store.ListFileTransfers(r.Context(), tenantID, sessionID)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao buscar transferências")
				return
			}
			if transfers == nil {
				transfers = []database.FileTransfer{}
			}
			JSONResponse(w, http.StatusOK, transfers)

		case http.MethodPost:
			if canonicalRole(getClaims(r)) == database.RoleCorporateAuditor {
				ErrorResponse(w, http.StatusForbidden, "Auditor possui apenas permissão de leitura")
				return
			}
			var req struct {
				Filename   string `json:"filename"`
				FileSize   int64  `json:"file_size"`
				SHA256Hash string `json:"sha256_hash"`
				Direction  string `json:"direction"`
				Status     string `json:"status"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
				return
			}

			ft := &database.FileTransfer{
				ID:         uuid.New(),
				TenantID:   tenantID,
				SessionID:  sessionID,
				Filename:   req.Filename,
				FileSize:   req.FileSize,
				SHA256Hash: req.SHA256Hash,
				Direction:  req.Direction,
				Status:     req.Status,
			}

			if err := h.store.CreateFileTransfer(r.Context(), ft); err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao registrar transferência")
				return
			}

			_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventFileTransfer, map[string]interface{}{
				"session_id":  sessionID,
				"filename":    req.Filename,
				"file_size":   req.FileSize,
				"sha256_hash": req.SHA256Hash,
				"direction":   req.Direction,
				"status":      req.Status,
			})

			JSONResponse(w, http.StatusCreated, ft)

		default:
			ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		}
		return
	}

	ErrorResponse(w, http.StatusNotFound, "Rota de sessão não encontrada")
}
