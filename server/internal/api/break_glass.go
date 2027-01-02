package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

const (
	defaultBreakGlassTTLMinutes = 60
	maxBreakGlassTTLMinutes     = 240 // 4 horas
)

// BreakGlassHandler permite que COMPANY_ADMIN conceda e revogue acesso temporário auditado ao provedor.
type BreakGlassHandler struct {
	store    database.Store
	auditMgr *audit.Manager
	sigHub   *signaling.Hub
}

// NewBreakGlassHandler inicializa o handler de governança break-glass.
func NewBreakGlassHandler(store database.Store, auditMgr *audit.Manager, sigHub *signaling.Hub) *BreakGlassHandler {
	return &BreakGlassHandler{store: store, auditMgr: auditMgr, sigHub: sigHub}
}

// HandleGrants lista ou cria concessões break-glass do tenant.
func (h *BreakGlassHandler) HandleGrants(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)

	switch r.Method {
	case http.MethodGet:
		grants, err := h.store.ListBreakGlassGrants(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar concessões break-glass")
			return
		}
		JSONResponse(w, http.StatusOK, grants)

	case http.MethodPost:
		var req struct {
			ProviderUserID uuid.UUID `json:"provider_user_id"`
			ProviderEmail  string    `json:"provider_email"` // alternativa ao ID, que o administrador não conhece
			Scope          string    `json:"scope"`
			Reason         string    `json:"reason"`
			TTLMinutes     int       `json:"ttl_minutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		req.Scope = strings.ToUpper(strings.TrimSpace(req.Scope))
		req.Reason = strings.TrimSpace(req.Reason)
		if email := strings.ToLower(strings.TrimSpace(req.ProviderEmail)); email != "" {
			provider, err := h.store.GetUserByEmailGlobal(r.Context(), email)
			if err != nil || !database.IsPlatformProviderRole(provider.Role) {
				ErrorResponse(w, http.StatusBadRequest, "Este e-mail não é de um usuário master da plataforma")
				return
			}
			req.ProviderUserID = provider.ID
		}
		if req.ProviderUserID == uuid.Nil || !database.IsValidBreakGlassScope(req.Scope) || req.Reason == "" {
			ErrorResponse(w, http.StatusBadRequest, "provider_user_id, scope válido e reason são obrigatórios")
			return
		}

		ttlMin := req.TTLMinutes
		if ttlMin <= 0 {
			ttlMin = defaultBreakGlassTTLMinutes
		}
		if ttlMin > maxBreakGlassTTLMinutes {
			ttlMin = maxBreakGlassTTLMinutes
		}

		grant := &database.ProviderBreakGlassGrant{
			ID:               uuid.New(),
			TenantID:         tenantID,
			ProviderUserID:   req.ProviderUserID,
			ApprovedByUserID: claims.UserID,
			Scope:            req.Scope,
			Reason:           req.Reason,
			ExpiresAt:        time.Now().UTC().Add(time.Duration(ttlMin) * time.Minute),
		}

		if err := h.store.CreateBreakGlassGrant(r.Context(), grant); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Falha ao registrar concessão break-glass")
			return
		}

		if h.auditMgr != nil {
			if _, err := h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventBreakGlassGranted, map[string]interface{}{
				"grant_id":         grant.ID.String(),
				"provider_user_id": grant.ProviderUserID.String(),
				"approved_by":      grant.ApprovedByUserID.String(),
				"scope":            grant.Scope,
				"reason":           grant.Reason,
				"expires_at":       grant.ExpiresAt.Format(time.RFC3339),
			}); err != nil {
				log.Printf("[Auditoria] Falha ao registrar concessão break-glass: %v", err)
			}
		}

		JSONResponse(w, http.StatusCreated, grant)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleGrantAction revoga uma concessão (/api/v1/break-glass/grants/{id}/revoke).
func (h *BreakGlassHandler) HandleGrantAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		return
	}
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/break-glass/grants/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || parts[1] != "revoke" {
		ErrorResponse(w, http.StatusBadRequest, "Rota inválida")
		return
	}
	grantID, err := uuid.Parse(parts[0])
	if err != nil {
		ErrorResponse(w, http.StatusBadRequest, "ID de concessão inválido")
		return
	}

	grants, err := h.store.ListBreakGlassGrants(r.Context(), tenantID)
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar as liberações")
		return
	}
	if err := h.store.RevokeBreakGlassGrant(r.Context(), tenantID, grantID); err != nil {
		ErrorResponse(w, http.StatusNotFound, "Concessão break-glass não encontrada")
		return
	}
	for _, g := range grants {
		if g.ID == grantID && g.Scope == database.BreakGlassScopeSupportDiagnostics {
			h.sigHub.CutUser(g.ProviderUserID, tenantID)
		}
	}

	if h.auditMgr != nil {
		if _, err := h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventBreakGlassRevoked, map[string]interface{}{
			"grant_id":   grantID.String(),
			"revoked_by": claims.UserID.String(),
		}); err != nil {
			log.Printf("[Auditoria] Falha ao registrar revogação break-glass: %v", err)
		}
	}

	JSONResponse(w, http.StatusOK, map[string]bool{"revoked": true})
}
