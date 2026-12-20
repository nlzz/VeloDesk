package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

type DeviceHandler struct {
	store database.Store
}

func NewDeviceHandler(store database.Store) *DeviceHandler {
	return &DeviceHandler{store: store}
}

// HandleDevices lida com a listagem escopada por perfil/carteira e registro de dispositivos.
func (h *DeviceHandler) HandleDevices(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		devices, err := h.store.ListDevices(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar dispositivos")
			return
		}

		filtered := make([]database.Device, 0, len(devices))
		switch role {
		case database.RoleSupportAgent:
			allowed, err := allowedCompanySet(r.Context(), h.store, tenantID, claims)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
				return
			}
			for _, d := range devices {
				if d.TerminalProfile == database.TerminalProfileClientOnDemand &&
					d.ClientCompanyID != nil &&
					allowed[*d.ClientCompanyID] {
					filtered = append(filtered, d)
				}
			}
		case database.RoleInternalITSupport:
			for _, d := range devices {
				if d.TerminalProfile == database.TerminalProfileCorporateManaged {
					filtered = append(filtered, d)
				}
			}
		default:
			filtered = devices
		}

		JSONResponse(w, http.StatusOK, filtered)

	case http.MethodPost:
		// SUPPORT_AGENT e CORPORATE_AUDITOR não podem cadastrar/alterar dispositivos manualmente.
		if role != database.RoleCompanyAdmin && role != database.RoleInternalITSupport && role != database.RolePlatformProvider {
			ErrorResponse(w, http.StatusForbidden, "Permissão insuficiente para registrar dispositivos")
			return
		}

		var req struct {
			AgentID                string     `json:"agent_id"`
			Hostname               string     `json:"hostname"`
			OSInfo                 string     `json:"os_info"`
			Status                 string     `json:"status"`
			GroupID                *uuid.UUID `json:"group_id,omitempty"`
			TerminalProfile        string     `json:"terminal_profile"`
			ClientCompanyID        *uuid.UUID `json:"client_company_id,omitempty"`
			AssignedEmployeeUserID *uuid.UUID `json:"assigned_employee_user_id,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		if req.AgentID == "" || req.Hostname == "" {
			ErrorResponse(w, http.StatusBadRequest, "AgentID e Hostname são obrigatórios")
			return
		}
		if req.TerminalProfile == "" {
			if req.ClientCompanyID != nil && *req.ClientCompanyID != uuid.Nil {
				req.TerminalProfile = database.TerminalProfileClientOnDemand
			} else {
				req.TerminalProfile = database.TerminalProfileCorporateManaged
			}
		}
		if role == database.RoleInternalITSupport && req.TerminalProfile != database.TerminalProfileCorporateManaged {
			ErrorResponse(w, http.StatusForbidden, "Suporte interno só pode registrar terminais CORPORATE_MANAGED")
			return
		}

		device := &database.Device{
			TenantID:               tenantID,
			AgentID:                req.AgentID,
			Hostname:               req.Hostname,
			OSInfo:                 req.OSInfo,
			Status:                 req.Status,
			GroupID:                req.GroupID,
			TerminalProfile:        req.TerminalProfile,
			ClientCompanyID:        req.ClientCompanyID,
			AssignedEmployeeUserID: req.AssignedEmployeeUserID,
		}

		if err := h.store.UpsertDevice(r.Context(), device); err != nil {
			if err == database.ErrInvalidScope {
				ErrorResponse(w, http.StatusBadRequest, "Vínculo inválido entre terminal_profile e client_company_id")
				return
			}
			ErrorResponse(w, http.StatusInternalServerError, "Falha ao registrar dispositivo")
			return
		}

		JSONResponse(w, http.StatusOK, device)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleGroups gerencia grupos hierárquicos escopados por perfil e carteira.
func (h *DeviceHandler) HandleGroups(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		groups, err := h.store.ListDeviceGroups(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao buscar grupos")
			return
		}

		filtered := make([]database.DeviceGroup, 0, len(groups))
		switch role {
		case database.RoleSupportAgent:
			allowed, err := allowedCompanySet(r.Context(), h.store, tenantID, claims)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
				return
			}
			for _, g := range groups {
				if g.TerminalProfile == database.TerminalProfileClientOnDemand &&
					g.ClientCompanyID != nil &&
					allowed[*g.ClientCompanyID] {
					filtered = append(filtered, g)
				}
			}
		case database.RoleInternalITSupport:
			for _, g := range groups {
				if g.TerminalProfile == database.TerminalProfileCorporateManaged {
					filtered = append(filtered, g)
				}
			}
		default:
			filtered = groups
		}
		JSONResponse(w, http.StatusOK, filtered)

	case http.MethodPost:
		if role != database.RoleCompanyAdmin && role != database.RolePlatformProvider {
			ErrorResponse(w, http.StatusForbidden, "Apenas a gerência pode criar grupos")
			return
		}
		var req struct {
			Name            string     `json:"name"`
			ParentID        *uuid.UUID `json:"parent_id,omitempty"`
			TerminalProfile string     `json:"terminal_profile,omitempty"`
			ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		if req.Name == "" {
			ErrorResponse(w, http.StatusBadRequest, "Nome do grupo é obrigatório")
			return
		}
		if req.TerminalProfile == "" {
			if req.ClientCompanyID != nil && *req.ClientCompanyID != uuid.Nil {
				req.TerminalProfile = database.TerminalProfileClientOnDemand
			} else {
				req.TerminalProfile = database.TerminalProfileCorporateManaged
			}
		}

		group := &database.DeviceGroup{
			TenantID:        tenantID,
			Name:            req.Name,
			ParentID:        req.ParentID,
			TerminalProfile: req.TerminalProfile,
			ClientCompanyID: req.ClientCompanyID,
		}

		if err := h.store.CreateDeviceGroup(r.Context(), group); err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao salvar grupo")
			return
		}
		JSONResponse(w, http.StatusCreated, group)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleTags gerencia etiquetas coloridas escopadas por perfil e carteira.
func (h *DeviceHandler) HandleTags(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		tags, err := h.store.ListTags(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar tags")
			return
		}

		filtered := make([]database.Tag, 0, len(tags))
		switch role {
		case database.RoleSupportAgent:
			allowed, err := allowedCompanySet(r.Context(), h.store, tenantID, claims)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
				return
			}
			for _, t := range tags {
				if t.TerminalProfile == database.TerminalProfileClientOnDemand &&
					t.ClientCompanyID != nil &&
					allowed[*t.ClientCompanyID] {
					filtered = append(filtered, t)
				}
			}
		case database.RoleInternalITSupport:
			for _, t := range tags {
				if t.TerminalProfile == database.TerminalProfileCorporateManaged {
					filtered = append(filtered, t)
				}
			}
		default:
			filtered = tags
		}
		JSONResponse(w, http.StatusOK, filtered)

	case http.MethodPost:
		if role != database.RoleCompanyAdmin && role != database.RolePlatformProvider {
			ErrorResponse(w, http.StatusForbidden, "Apenas a gerência pode criar tags")
			return
		}
		var req struct {
			Name            string     `json:"name"`
			ColorHex        string     `json:"color_hex"`
			TerminalProfile string     `json:"terminal_profile,omitempty"`
			ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		if req.Name == "" {
			ErrorResponse(w, http.StatusBadRequest, "Nome da tag é obrigatório")
			return
		}
		if req.ColorHex == "" {
			req.ColorHex = "#3B82F6"
		}
		if req.TerminalProfile == "" {
			if req.ClientCompanyID != nil && *req.ClientCompanyID != uuid.Nil {
				req.TerminalProfile = database.TerminalProfileClientOnDemand
			} else {
				req.TerminalProfile = database.TerminalProfileCorporateManaged
			}
		}

		tag := &database.Tag{
			TenantID:        tenantID,
			Name:            req.Name,
			ColorHex:        req.ColorHex,
			TerminalProfile: req.TerminalProfile,
			ClientCompanyID: req.ClientCompanyID,
		}

		if err := h.store.CreateTag(r.Context(), tag); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Tag já existe ou erro ao criar")
			return
		}
		JSONResponse(w, http.StatusCreated, tag)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleDeviceTagAssign vincula uma tag a um dispositivo (restrito à gerência).
func (h *DeviceHandler) HandleDeviceTagAssign(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)
	if role != database.RoleCompanyAdmin && role != database.RolePlatformProvider {
		ErrorResponse(w, http.StatusForbidden, "Apenas a gerência pode vincular tags")
		return
	}

	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/devices/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[1] != "tags" {
		ErrorResponse(w, http.StatusBadRequest, "URL inválida")
		return
	}

	deviceID, err := uuid.Parse(parts[0])
	if err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Device ID inválido")
		return
	}

	var req struct {
		TagID uuid.UUID `json:"tag_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
		return
	}

	if err := h.store.AssignDeviceTag(r.Context(), tenantID, deviceID, req.TagID); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Falha ao associar tag")
		return
	}

	JSONResponse(w, http.StatusOK, map[string]bool{"success": true})
}
