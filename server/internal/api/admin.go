package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

// AdminHandler gerencia operações exclusivas de administração master (Super-Admin) e tenants
type AdminHandler struct {
	store database.Store
	team  *TeamHandler
}

// NewAdminHandler inicializa o handler de administração
func NewAdminHandler(store database.Store, team *TeamHandler) *AdminHandler {
	return &AdminHandler{store: store, team: team}
}

// HandleAdminTenants gerencia a listagem e criação de empresas pelo Super-Admin
func (h *AdminHandler) HandleAdminTenants(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		tenants, err := h.store.ListTenants(r.Context())
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar empresas")
			return
		}

		// Popula contador de computadores para cada tenant
		for i := range tenants {
			count, _ := h.store.CountDevicesByTenant(r.Context(), tenants[i].ID)
			tenants[i].DeviceCount = count
		}

		JSONResponse(w, http.StatusOK, tenants)

	case http.MethodPost:
		var req struct {
			Name         string `json:"name"`
			Slug         string `json:"slug"`
			PrimaryColor string `json:"primary_color"`
			LogoURL      string `json:"logo_url"`
			MaxDevices   int    `json:"max_devices"`
			Status       string `json:"status"`
			AdminEmail   string `json:"admin_email"`
			AdminName    string `json:"admin_name"`
		}

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}

		req.Name = strings.TrimSpace(req.Name)
		req.Slug = strings.TrimSpace(strings.ToLower(req.Slug))
		if req.Name == "" || req.Slug == "" {
			ErrorResponse(w, http.StatusBadRequest, "Nome e slug da empresa são obrigatórios")
			return
		}

		req.AdminEmail = strings.TrimSpace(req.AdminEmail)
		req.AdminName = cmp.Or(strings.TrimSpace(req.AdminName), "Administrador "+req.Name)
		if req.AdminEmail != "" {
			if _, problem := h.team.checkNewUser(r, req.AdminName, req.AdminEmail); problem != "" {
				ErrorResponse(w, http.StatusBadRequest, problem)
				return
			}
		}

		if req.PrimaryColor == "" {
			req.PrimaryColor = "#2563EB"
		}
		if req.MaxDevices <= 0 {
			req.MaxDevices = 50
		}
		if req.Status == "" {
			req.Status = database.TenantStatusActive
		}

		tenant := &database.Tenant{
			ID:           uuid.New(),
			Name:         req.Name,
			Slug:         req.Slug,
			PrimaryColor: req.PrimaryColor,
			LogoURL:      req.LogoURL,
			MaxDevices:   req.MaxDevices,
			Status:       req.Status,
		}

		if err := h.store.CreateTenant(r.Context(), tenant); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Slug já existente ou falha ao salvar empresa")
			return
		}

		resp := struct {
			*database.Tenant
			AdminPassword string `json:"admin_password,omitempty"`
		}{Tenant: tenant}
		if req.AdminEmail != "" {
			manager, status, problem := h.team.newUser(r, tenant.ID, req.AdminName, req.AdminEmail, database.RoleCompanyAdmin)
			if manager == nil {
				ErrorResponse(w, status, "Empresa criada, mas sem o gerente. "+problem+" Crie o gerente na aba Usuários.")
				return
			}
			resp.AdminPassword = manager.Password
		}
		JSONResponse(w, http.StatusCreated, resp)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleAdminTenantByID edita ou consulta uma empresa específica pelo ID
func (h *AdminHandler) HandleAdminTenantByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/v1/admin/tenants/")
	idStr = strings.Trim(idStr, "/")

	tenantID, err := uuid.Parse(idStr)
	if err != nil {
		ErrorResponse(w, http.StatusBadRequest, "ID de empresa inválido")
		return
	}

	switch r.Method {
	case http.MethodGet:
		tenant, err := h.store.GetTenantByID(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusNotFound, "Empresa não encontrada")
			return
		}
		count, _ := h.store.CountDevicesByTenant(r.Context(), tenant.ID)
		tenant.DeviceCount = count
		JSONResponse(w, http.StatusOK, tenant)

	case http.MethodPut:
		var req struct {
			Name         string `json:"name"`
			Slug         string `json:"slug"`
			PrimaryColor string `json:"primary_color"`
			LogoURL      string `json:"logo_url"`
			MaxDevices   int    `json:"max_devices"`
			Status       string `json:"status"`
		}

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}

		tenant, err := h.store.GetTenantByID(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusNotFound, "Empresa não encontrada")
			return
		}

		if req.Name != "" {
			tenant.Name = strings.TrimSpace(req.Name)
		}
		if req.Slug != "" {
			tenant.Slug = strings.TrimSpace(strings.ToLower(req.Slug))
		}
		if req.PrimaryColor != "" {
			tenant.PrimaryColor = req.PrimaryColor
		}
		if req.LogoURL != "" {
			tenant.LogoURL = req.LogoURL
		}
		if req.MaxDevices > 0 {
			tenant.MaxDevices = req.MaxDevices
		}
		if req.Status != "" {
			tenant.Status = strings.ToUpper(req.Status)
		}

		if err := h.store.UpdateTenant(r.Context(), tenant); err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao atualizar empresa")
			return
		}

		count, _ := h.store.CountDevicesByTenant(r.Context(), tenant.ID)
		tenant.DeviceCount = count
		JSONResponse(w, http.StatusOK, tenant)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleAdminUsers lista as contas e cria ou recupera só o que a empresa não consegue sozinha:
// outro master, o primeiro gerente e a senha do único gerente. O resto da equipe é com o gerente.
func (h *AdminHandler) HandleAdminUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var users []database.User
		var err error
		if tenantIDStr := r.URL.Query().Get("tenant_id"); tenantIDStr != "" {
			tenantID, parseErr := uuid.Parse(tenantIDStr)
			if parseErr != nil {
				ErrorResponse(w, http.StatusBadRequest, "tenant_id inválido")
				return
			}
			users, err = h.store.ListUsers(r.Context(), tenantID)
		} else {
			users, err = h.store.ListAllUsers(r.Context())
		}
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar usuários")
			return
		}
		if users == nil {
			users = []database.User{}
		}
		JSONResponse(w, http.StatusOK, users)

	case http.MethodPost:
		h.createUser(w, r)

	case http.MethodPut:
		h.resetManager(w, r)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

func (h *AdminHandler) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TenantID uuid.UUID `json:"tenant_id"`
		Name     string    `json:"name"`
		Email    string    `json:"email"`
		Role     string    `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
		return
	}
	role, ok := database.NormalizeRole(req.Role)
	if !ok {
		ErrorResponse(w, http.StatusBadRequest, "Papel (role) inválido")
		return
	}
	switch role {
	case database.RolePlatformProvider:
		req.TenantID = uuid.Nil
	case database.RoleCompanyAdmin:
		if req.TenantID == uuid.Nil {
			ErrorResponse(w, http.StatusBadRequest, "Escolha a empresa do gerente.")
			return
		}
		if _, err := h.store.GetTenantByID(r.Context(), req.TenantID); err != nil {
			ErrorResponse(w, http.StatusNotFound, "Empresa não encontrada")
			return
		}
		if !h.withoutReadyManager(w, r, req.TenantID, uuid.Nil) {
			return
		}
	default:
		ErrorResponse(w, http.StatusForbidden, "O resto da equipe é criado pelo gerente da empresa.")
		return
	}
	h.team.create(w, r, req.TenantID, req.Name, req.Email, role)
}

// resetManager dá senha provisória ao gerente quando ninguém na empresa pode ajudar.
func (h *AdminHandler) resetManager(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID uuid.UUID `json:"user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
		return
	}
	target, err := h.store.GetUserByIDGlobal(r.Context(), req.UserID)
	if errors.Is(err, database.ErrNotFound) {
		ErrorResponse(w, http.StatusNotFound, "Usuário não encontrado")
		return
	}
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar o usuário")
		return
	}
	if target.TenantID == uuid.Nil {
		ErrorResponse(w, http.StatusForbidden, "A senha de um master só é redefinida por comando no servidor.")
		return
	}
	if !database.IsCompanyAdminRole(target.Role) || target.Status != database.UserStatusActive {
		ErrorResponse(w, http.StatusConflict, "Aqui só se redefine a senha de um gerente ativo.")
		return
	}
	if h.withoutReadyManager(w, r, target.TenantID, target.ID) {
		h.team.resetPassword(w, r, target, database.AccessChange{TenantID: target.TenantID, TargetID: target.ID})
	}
}

// withoutReadyManager exige que a empresa não tenha outro gerente ativo que já entrou. Se tiver, já respondeu.
func (h *AdminHandler) withoutReadyManager(w http.ResponseWriter, r *http.Request, tenantID, except uuid.UUID) bool {
	users, err := h.store.ListUsers(r.Context(), tenantID)
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar a equipe da empresa")
		return false
	}
	for _, u := range users {
		if u.ID != except && database.IsCompanyAdminRole(u.Role) && u.Status == database.UserStatusActive && u.ProvisionalUntil == nil {
			ErrorResponse(w, http.StatusConflict, "Esta empresa já tem gerente. Peça a "+u.Name+".")
			return false
		}
	}
	return true
}
