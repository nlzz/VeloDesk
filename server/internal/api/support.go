package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

// supportButton diz se uma empresa usa o botão "Chamar o suporte" do terminal.
type supportButton struct {
	ClientCompanyID uuid.UUID `json:"client_company_id"` // uuid.Nil: computadores internos
	Name            string    `json:"name,omitempty"`
	Enabled         bool      `json:"enabled"`
}

// handleSupportButton lista a opção de cada empresa ou muda a de uma.
func handleSupportButton(store database.Store, sigHub *signaling.Hub, auditMgr *audit.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := GetEffectiveTenantID(r)
		switch r.Method {
		case http.MethodGet:
			tenant, err := store.GetTenantByID(r.Context(), tenantID)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar as empresas")
				return
			}
			companies, err := store.ListClientCompanies(r.Context(), tenantID)
			if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar as empresas")
				return
			}
			list := []supportButton{{Enabled: !tenant.SupportDisabled}}
			for _, cc := range companies {
				list = append(list, supportButton{ClientCompanyID: cc.ID, Name: cc.Name, Enabled: !cc.SupportDisabled})
			}
			JSONResponse(w, http.StatusOK, list)

		case http.MethodPut:
			var req supportButton
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				ErrorResponse(w, http.StatusBadRequest, "Payload inválido")
				return
			}
			if err := sigHub.SetSupportEnabled(r.Context(), tenantID, req.ClientCompanyID, req.Enabled); errors.Is(err, database.ErrNotFound) {
				ErrorResponse(w, http.StatusNotFound, "Empresa-cliente não encontrada")
				return
			} else if err != nil {
				ErrorResponse(w, http.StatusInternalServerError, "Erro ao salvar a opção")
				return
			}
			if _, err := auditMgr.RecordEvent(r.Context(), store, tenantID, audit.EventSupportButton, map[string]interface{}{
				"client_company_id": req.ClientCompanyID.String(),
				"enabled":           req.Enabled,
				"actor_user_id":     getClaims(r).UserID.String(),
			}); err != nil {
				log.Printf("[Support] Mudança do botão sem registro na auditoria: %v", err)
			}
			JSONResponse(w, http.StatusOK, req)

		default:
			ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		}
	}
}
