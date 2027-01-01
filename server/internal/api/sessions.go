package api

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

type SessionHandler struct {
	store database.Store
}

func NewSessionHandler(store database.Store) *SessionHandler {
	return &SessionHandler{store: store}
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

// HandleSessions lista as sessões do escopo do usuário. Quem as registra é a sinalização, na aprovação do terminal.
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

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleSessionOperations lida com /api/v1/sessions/:id/*. Os envios são só para leitura: o navegador não prova que um arquivo chegou.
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

		default:
			ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		}
		return
	}

	ErrorResponse(w, http.StatusNotFound, "Rota de sessão não encontrada")
}
