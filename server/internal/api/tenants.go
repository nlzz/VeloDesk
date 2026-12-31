package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

type TenantHandler struct {
	store    database.Store
	auditMgr *audit.Manager
}

func NewTenantHandler(store database.Store, auditMgr *audit.Manager) *TenantHandler {
	return &TenantHandler{store: store, auditMgr: auditMgr}
}

// HandleGetPublicTenant retorna informações visuais do tenant para login e branding.
func (h *TenantHandler) HandleGetPublicTenant(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/tenants/")
	slug := strings.Trim(path, "/")
	if slug == "" {
		ErrorResponse(w, http.StatusBadRequest, "Slug do tenant não informado")
		return
	}

	tenant, err := h.store.GetTenantBySlug(r.Context(), slug)
	if err != nil {
		ErrorResponse(w, http.StatusNotFound, "Tenant não encontrado")
		return
	}

	JSONResponse(w, http.StatusOK, map[string]interface{}{
		"id":            tenant.ID,
		"name":          tenant.Name,
		"slug":          tenant.Slug,
		"logo_url":      tenant.LogoURL,
		"primary_color": tenant.PrimaryColor,
		"max_devices":   tenant.MaxDevices,
	})
}

// HandleTenantUsers gerencia usuários dentro de um Tenant (bloqueando criação de PLATFORM_PROVIDER).
func (h *TenantHandler) HandleTenantUsers(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)

	switch r.Method {
	case http.MethodGet:
		users, err := h.store.ListUsers(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar usuários")
			return
		}
		if users == nil {
			users = []database.User{}
		}
		JSONResponse(w, http.StatusOK, users)

	case http.MethodPost:
		var req struct {
			Name     string `json:"name"`
			Email    string `json:"email"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}

		req.Name = strings.TrimSpace(req.Name)
		req.Email = strings.TrimSpace(req.Email)
		if req.Name == "" || req.Email == "" || req.Password == "" || req.Role == "" {
			ErrorResponse(w, http.StatusBadRequest, "Todos os campos são obrigatórios")
			return
		}

		normRole, ok := database.NormalizeRole(req.Role)
		if !ok {
			ErrorResponse(w, http.StatusBadRequest, "Papel (role) inválido")
			return
		}
		if normRole == database.RolePlatformProvider {
			ErrorResponse(w, http.StatusForbidden, "Não é permitido criar usuário PLATFORM_PROVIDER neste escopo")
			return
		}

		passHash, err := auth.HashPassword(req.Password, auth.DefaultArgon2Params)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Falha ao gerar hash da senha")
			return
		}

		user := &database.User{
			ID:           uuid.New(),
			TenantID:     tenantID,
			Name:         req.Name,
			Email:        req.Email,
			PasswordHash: passHash,
			Role:         normRole,
			Status:       database.UserStatusActive,
		}

		if err := h.store.CreateUser(r.Context(), user); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Usuário já existente ou erro ao salvar")
			return
		}

		if h.auditMgr != nil && claims != nil {
			_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventUserCreated, map[string]interface{}{
				"user_id":       user.ID.String(),
				"email":         user.Email,
				"role":          user.Role,
				"actor_user_id": claims.UserID.String(),
			})
		}

		JSONResponse(w, http.StatusCreated, map[string]interface{}{
			"id":        user.ID,
			"tenant_id": user.TenantID,
			"name":      user.Name,
			"email":     user.Email,
			"role":      user.Role,
			"status":    user.Status,
		})

	case http.MethodPut:
		var req struct {
			UserID uuid.UUID `json:"user_id"`
			Status string    `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		req.Status = strings.ToUpper(strings.TrimSpace(req.Status))
		if req.UserID == uuid.Nil || (req.Status != database.UserStatusActive && req.Status != database.UserStatusBlocked) {
			ErrorResponse(w, http.StatusBadRequest, "user_id e status válido (ACTIVE/BLOCKED) são obrigatórios")
			return
		}
		if err := h.store.ChangeUserAccess(r.Context(), database.AccessChange{TenantID: tenantID, TargetID: req.UserID, Status: req.Status}); err != nil {
			ErrorResponse(w, http.StatusNotFound, "Usuário não encontrado")
			return
		}
		if h.auditMgr != nil && claims != nil && req.Status == database.UserStatusBlocked {
			_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventUserBlocked, map[string]interface{}{
				"user_id":       req.UserID.String(),
				"status":        req.Status,
				"actor_user_id": claims.UserID.String(),
			})
		}
		JSONResponse(w, http.StatusOK, map[string]interface{}{"user_id": req.UserID, "status": req.Status})

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}
