package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

const (
	companyTaken     = "Já existe uma empresa com este nome."
	companySuspended = "Esta empresa está suspensa. Um gerente pode reativá-la em Configurações."
)

// PortfolioHandler gerencia empresas-clientes (client_companies) e carteiras de atendimento.
type PortfolioHandler struct {
	store    database.Store
	auditMgr *audit.Manager
	sigHub   *signaling.Hub
}

func NewPortfolioHandler(store database.Store, auditMgr *audit.Manager, sigHub *signaling.Hub) *PortfolioHandler {
	return &PortfolioHandler{store: store, auditMgr: auditMgr, sigHub: sigHub}
}

// HandleClientCompanies lista ou cria empresas-clientes do tenant.
func (h *PortfolioHandler) HandleClientCompanies(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		all, err := h.store.ListClientCompanies(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar empresas-clientes")
			return
		}
		if role == database.RoleSupportAgent {
			allowed, err := allowedCompanySet(r.Context(), h.store, tenantID, claims)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
				return
			}
			filtered := make([]database.ClientCompany, 0)
			for _, cc := range all {
				if allowed[cc.ID] {
					filtered = append(filtered, cc)
				}
			}
			JSONResponse(w, http.StatusOK, filtered)
			return
		}
		JSONResponse(w, http.StatusOK, all)

	case http.MethodPost:
		if role != database.RoleCompanyAdmin && role != database.RolePlatformProvider {
			ErrorResponse(w, http.StatusForbidden, "Apenas a gerência pode cadastrar empresas-clientes")
			return
		}

		var req struct {
			Name                 string `json:"name"`
			Slug                 string `json:"slug"`
			DocumentNumber       string `json:"document_number"`
			DefaultConsentPolicy string `json:"default_consent_policy"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		req.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
		if req.Name == "" || req.Slug == "" {
			ErrorResponse(w, http.StatusBadRequest, "Nome e slug da empresa-cliente são obrigatórios")
			return
		}
		if req.DefaultConsentPolicy == "" {
			req.DefaultConsentPolicy = database.ConsentPolicySwitchAndCode
		}
		if !database.IsValidConsentPolicy(req.DefaultConsentPolicy) {
			ErrorResponse(w, http.StatusBadRequest, "Política de consentimento inválida")
			return
		}

		cc := &database.ClientCompany{
			ID:                   uuid.New(),
			TenantID:             tenantID,
			Name:                 req.Name,
			Slug:                 req.Slug,
			DocumentNumber:       strings.TrimSpace(req.DocumentNumber),
			DefaultConsentPolicy: req.DefaultConsentPolicy,
			Status:               database.ClientCompanyStatusActive,
		}
		if err := h.store.CreateClientCompany(r.Context(), cc); errors.Is(err, database.ErrAlreadyExists) {
			ErrorResponse(w, http.StatusConflict, companyTaken)
			return
		} else if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao criar a empresa")
			return
		}

		if h.auditMgr != nil {
			_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventClientCompanyCreated, map[string]interface{}{
				"client_company_id":      cc.ID.String(),
				"name":                   cc.Name,
				"default_consent_policy": cc.DefaultConsentPolicy,
				"actor_user_id":          claims.UserID.String(),
			})
		}

		JSONResponse(w, http.StatusCreated, cc)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandleClientCompanyByID consulta ou atualiza uma empresa-cliente específica.
func (h *PortfolioHandler) HandleClientCompanyByID(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	idStr := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/client-companies/"), "/")
	ccID, err := uuid.Parse(idStr)
	if err != nil {
		ErrorResponse(w, http.StatusBadRequest, "ID de empresa-cliente inválido")
		return
	}

	switch r.Method {
	case http.MethodGet:
		if role == database.RoleSupportAgent {
			ok, err := h.store.HasActivePortfolioAssignment(r.Context(), tenantID, claims.UserID, ccID)
			if err != nil || !ok {
				ErrorResponse(w, http.StatusForbidden, "Empresa-cliente fora da sua carteira")
				return
			}
		}
		cc, err := h.store.GetClientCompanyByID(r.Context(), tenantID, ccID)
		if err != nil {
			ErrorResponse(w, http.StatusNotFound, "Empresa-cliente não encontrada")
			return
		}
		JSONResponse(w, http.StatusOK, cc)

	case http.MethodPut:
		if role != database.RoleCompanyAdmin && role != database.RolePlatformProvider {
			ErrorResponse(w, http.StatusForbidden, "Apenas a gerência pode atualizar empresas-clientes")
			return
		}
		cc, err := h.store.GetClientCompanyByID(r.Context(), tenantID, ccID)
		if err != nil {
			ErrorResponse(w, http.StatusNotFound, "Empresa-cliente não encontrada")
			return
		}
		previous := cc.Status
		var req struct {
			Name                 *string `json:"name"`
			Slug                 string  `json:"slug"`
			DocumentNumber       string  `json:"document_number"`
			DefaultConsentPolicy string  `json:"default_consent_policy"`
			Status               string  `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		if req.Name != nil {
			cc.Name = strings.TrimSpace(*req.Name)
		}
		if cc.Name == "" {
			ErrorResponse(w, http.StatusBadRequest, "O nome da empresa não pode ficar em branco.")
			return
		}
		if req.Slug != "" {
			cc.Slug = req.Slug
		}
		if req.DocumentNumber != "" {
			cc.DocumentNumber = req.DocumentNumber
		}
		if req.DefaultConsentPolicy != "" {
			if !database.IsValidConsentPolicy(req.DefaultConsentPolicy) {
				ErrorResponse(w, http.StatusBadRequest, "Política de consentimento inválida")
				return
			}
			cc.DefaultConsentPolicy = req.DefaultConsentPolicy
		}
		if req.Status != "" {
			cc.Status = strings.ToUpper(req.Status)
		}
		if cc.Status != database.ClientCompanyStatusActive && cc.Status != database.ClientCompanyStatusSuspended {
			ErrorResponse(w, http.StatusBadRequest, "Status inválido: use ACTIVE ou SUSPENDED.")
			return
		}

		if err := h.store.UpdateClientCompany(r.Context(), cc); errors.Is(err, database.ErrAlreadyExists) {
			ErrorResponse(w, http.StatusConflict, companyTaken)
			return
		} else if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao atualizar empresa-cliente")
			return
		}
		if cc.Status != previous {
			h.sigHub.PushSupportPolicy(r.Context(), tenantID, cc.ID)
		}

		if h.auditMgr != nil {
			_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventClientCompanyUpdated, map[string]interface{}{
				"client_company_id":      cc.ID.String(),
				"name":                   cc.Name,
				"status":                 cc.Status,
				"default_consent_policy": cc.DefaultConsentPolicy,
				"actor_user_id":          claims.UserID.String(),
				"actor_name":             claims.Name,
			})
		}

		JSONResponse(w, http.StatusOK, cc)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandlePortfolios lista ou atribui empresas-clientes à carteira de um SUPPORT_AGENT.
func (h *PortfolioHandler) HandlePortfolios(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)
	role := canonicalRole(claims)

	switch r.Method {
	case http.MethodGet:
		var userFilter *uuid.UUID
		if role == database.RoleSupportAgent {
			uid := claims.UserID
			userFilter = &uid
		} else if uidStr := r.URL.Query().Get("user_id"); uidStr != "" {
			parsed, err := uuid.Parse(uidStr)
			if err != nil {
				ErrorResponse(w, http.StatusBadRequest, "user_id inválido")
				return
			}
			userFilter = &parsed
		}

		list, err := h.store.ListPortfolioAssignments(r.Context(), tenantID, userFilter)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar carteiras")
			return
		}
		active := make([]database.PortfolioAssignment, 0, len(list))
		for _, pa := range list {
			if pa.Status == database.PortfolioStatusActive {
				active = append(active, pa)
			}
		}
		JSONResponse(w, http.StatusOK, active)

	case http.MethodPost:
		if role != database.RoleCompanyAdmin { // nem o master: o vínculo sobreviveria à liberação dele
			ErrorResponse(w, http.StatusForbidden, "Apenas a gerência pode atribuir carteiras")
			return
		}
		var req struct {
			UserID          uuid.UUID `json:"user_id"`
			ClientCompanyID uuid.UUID `json:"client_company_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
			return
		}
		if req.UserID == uuid.Nil || req.ClientCompanyID == uuid.Nil {
			ErrorResponse(w, http.StatusBadRequest, "user_id e client_company_id são obrigatórios")
			return
		}

		assignerID := claims.UserID
		pa := &database.PortfolioAssignment{
			TenantID:        tenantID,
			UserID:          req.UserID,
			ClientCompanyID: req.ClientCompanyID,
			AssignedBy:      &assignerID,
		}
		if err := h.store.AssignPortfolio(r.Context(), pa); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Falha ao atribuir carteira (usuário deve ser SUPPORT_AGENT do mesmo tenant)")
			return
		}

		if h.auditMgr != nil {
			_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventPortfolioAssigned, map[string]interface{}{
				"assignment_id":     pa.ID.String(),
				"user_id":           req.UserID.String(),
				"client_company_id": req.ClientCompanyID.String(),
				"assigned_by":       assignerID.String(),
			})
		}

		JSONResponse(w, http.StatusCreated, pa)

	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// HandlePortfolioByID revoga um vínculo de carteira (/api/v1/portfolios/{id}).
func (h *PortfolioHandler) HandlePortfolioByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		return
	}

	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	claims := getClaims(r)

	idStr := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/portfolios/"), "/")
	assignmentID, err := uuid.Parse(idStr)
	if err != nil {
		ErrorResponse(w, http.StatusBadRequest, "ID de carteira inválido")
		return
	}

	// A auditoria registra de quem e de qual empresa era o vínculo.
	existingList, _ := h.store.ListPortfolioAssignments(r.Context(), tenantID, nil)
	var targetUserID uuid.UUID
	var targetCompanyID uuid.UUID
	for _, pa := range existingList {
		if pa.ID == assignmentID {
			targetUserID = pa.UserID
			targetCompanyID = pa.ClientCompanyID
			break
		}
	}

	if err := h.store.RevokePortfolio(r.Context(), tenantID, assignmentID); err != nil {
		ErrorResponse(w, http.StatusNotFound, "Vínculo de carteira não encontrado")
		return
	}

	if h.auditMgr != nil {
		_, _ = h.auditMgr.RecordEvent(r.Context(), h.store, tenantID, audit.EventPortfolioRevoked, map[string]interface{}{
			"assignment_id":     assignmentID.String(),
			"user_id":           targetUserID.String(),
			"client_company_id": targetCompanyID.String(),
			"revoked_by":        claims.UserID.String(),
		})
	}

	JSONResponse(w, http.StatusOK, map[string]bool{"revoked": true})
}
