package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

const enrollmentTTL = 7 * 24 * time.Hour

// EnrollmentHandler emite o link que cadastra um terminal e serve o executável do agente.
type EnrollmentHandler struct {
	store    database.Store
	cfg      *config.Config
	auditMgr *audit.Manager
}

// NewEnrollmentHandler monta o handler de cadastro de terminais.
func NewEnrollmentHandler(store database.Store, cfg *config.Config, auditMgr *audit.Manager) *EnrollmentHandler {
	return &EnrollmentHandler{store: store, cfg: cfg, auditMgr: auditMgr}
}

// HandleIssueLink emite o token de cadastro. Sem client_company_id o terminal será corporativo,
// o que é exclusivo da gerência; SUPPORT_AGENT só emite para empresas da própria carteira.
func (h *EnrollmentHandler) HandleIssueLink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		return
	}
	var req struct {
		ClientCompanyID uuid.UUID `json:"client_company_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
		return
	}
	claims := getClaims(r)

	suspended := false
	if req.ClientCompanyID != uuid.Nil {
		company, err := h.store.GetClientCompanyByID(r.Context(), claims.TenantID, req.ClientCompanyID)
		if errors.Is(err, database.ErrNotFound) {
			ErrorResponse(w, http.StatusNotFound, "Empresa-cliente não encontrada")
			return
		}
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao consultar empresa-cliente")
			return
		}
		suspended = company.Status != database.ClientCompanyStatusActive
	}
	if canonicalRole(claims) == database.RoleSupportAgent {
		allowed, err := h.store.HasActivePortfolioAssignment(r.Context(), claims.TenantID, claims.UserID, req.ClientCompanyID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar carteira")
			return
		}
		if !allowed {
			ErrorResponse(w, http.StatusForbidden, "Empresa-cliente fora da sua carteira")
			return
		}
	}
	if suspended {
		ErrorResponse(w, http.StatusConflict, companySuspended)
		return
	}

	expiresAt := time.Now().Add(enrollmentTTL)
	if _, err := h.auditMgr.RecordEvent(r.Context(), h.store, claims.TenantID, audit.EventEnrollmentIssued, map[string]interface{}{
		"actor_user_id":     claims.UserID.String(),
		"client_company_id": req.ClientCompanyID.String(),
		"expires_at":        expiresAt.UTC().Format(time.RFC3339),
	}); err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Falha ao registrar auditoria")
		return
	}
	JSONResponse(w, http.StatusCreated, map[string]interface{}{
		"token": auth.GenerateEnrollmentToken(h.cfg.JWTSecret, auth.EnrollmentClaims{
			TenantID:        claims.TenantID,
			ClientCompanyID: req.ClientCompanyID,
			ExpiresAt:       expiresAt,
		}),
		"expires_at": expiresAt,
	})
}

// HandleDownload serve o mesmo executável assinado para todos; só o nome do arquivo muda.
func (h *EnrollmentHandler) HandleDownload(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	token := strings.TrimSuffix(strings.TrimPrefix(file, "velodesk-"), ".exe")
	if _, err := auth.ValidateEnrollmentToken(h.cfg.JWTSecret, token); err != nil {
		ErrorResponse(w, http.StatusNotFound, "Link inválido ou expirado. Peça um novo ao seu técnico.")
		return
	}
	if _, err := os.Stat(h.cfg.AgentBinary); err != nil {
		ErrorResponse(w, http.StatusNotFound, "O executável do agente ainda não foi publicado neste servidor.")
		return
	}
	// O WriteTimeout global de 15s cortaria o download em conexões lentas.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="velodesk-%s.exe"`, token))
	http.ServeFile(w, r, h.cfg.AgentBinary)
}
