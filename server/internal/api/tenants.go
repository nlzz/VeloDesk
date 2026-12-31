package api

import (
	"net/http"
	"strings"

	"velodesk-server/internal/database"
)

type TenantHandler struct {
	store database.Store
}

func NewTenantHandler(store database.Store) *TenantHandler {
	return &TenantHandler{store: store}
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
