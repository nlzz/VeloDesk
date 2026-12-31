package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

const (
	unrecorded = "Não foi possível registrar na auditoria, então nada foi mudado. Tente de novo."
	emailTaken = "Já existe alguém com este e-mail."
)

// TeamHandler cuida de quem trabalha na empresa: cadastro, papel, bloqueio e senha.
type TeamHandler struct {
	store    database.Store
	auditMgr *audit.Manager
	sigHub   *signaling.Hub
}

// HandleUsers atende /api/v1/tenants/users. O master só lê: criar alguém aqui sobreviveria à liberação dele.
func (h *TeamHandler) HandleUsers(w http.ResponseWriter, r *http.Request) {
	tenantID := GetEffectiveTenantID(r)
	if tenantID == uuid.Nil {
		ErrorResponse(w, http.StatusBadRequest, "Tenant não identificado")
		return
	}
	if r.Method == http.MethodGet {
		users, err := h.store.ListUsers(r.Context(), tenantID)
		if err != nil {
			ErrorResponse(w, http.StatusInternalServerError, "Erro ao listar a equipe")
			return
		}
		if users == nil {
			users = []database.User{}
		}
		JSONResponse(w, http.StatusOK, users)
		return
	}
	if !database.IsCompanyAdminRole(getClaims(r).Role) {
		ErrorResponse(w, http.StatusForbidden, "Só um gerente da empresa pode mudar a equipe.")
		return
	}

	switch r.Method {
	case http.MethodPost:
		var req struct {
			Name  string `json:"name"`
			Email string `json:"email"`
			Role  string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorResponse(w, http.StatusBadRequest, "Pedido inválido")
			return
		}
		if role, ok := teamRole(w, req.Role); ok {
			h.create(w, r, tenantID, req.Name, req.Email, role)
		}
	case http.MethodPut:
		h.update(w, r, tenantID)
	default:
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
	}
}

// newUser é a única resposta que traz a senha provisória.
type newUser struct {
	*database.User
	Password string `json:"provisional_password"`
}

func (h *TeamHandler) create(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID, name, email, role string) {
	created, status, problem := h.newUser(r, tenantID, strings.TrimSpace(name), strings.TrimSpace(email), role)
	if created == nil {
		ErrorResponse(w, status, problem)
		return
	}
	JSONResponse(w, http.StatusCreated, created)
}

// newUser cria alguém com senha provisória; sem usuário, devolve o status e o motivo da recusa.
func (h *TeamHandler) newUser(r *http.Request, tenantID uuid.UUID, name, email, role string) (*newUser, int, string) {
	// Conferir antes evita registrar a criação de quem já existe.
	if status, problem := h.checkNewUser(r, name, email); problem != "" {
		return nil, status, problem
	}
	password, hash, until, err := auth.NewProvisionalPassword()
	if err != nil {
		return nil, http.StatusInternalServerError, "Erro ao gerar a senha provisória"
	}
	user := &database.User{ID: uuid.New(), TenantID: tenantID, Name: name, Email: email, PasswordHash: hash,
		Role: role, Status: database.UserStatusActive, ProvisionalUntil: &until}
	if h.record(r, audit.EventUserCreated, user, "role", role) != nil {
		return nil, http.StatusServiceUnavailable, unrecorded
	}
	if err := h.store.CreateUser(r.Context(), user); errors.Is(err, database.ErrAlreadyExists) {
		return nil, http.StatusConflict, emailTaken
	} else if err != nil {
		return nil, http.StatusInternalServerError, "Erro ao criar o acesso"
	}
	return &newUser{user, password}, http.StatusCreated, ""
}

func (h *TeamHandler) checkNewUser(r *http.Request, name, email string) (status int, problem string) {
	if address, err := mail.ParseAddress(email); name == "" || err != nil || address.Address != email {
		return http.StatusBadRequest, "Informe o nome e um e-mail válido."
	}
	switch _, err := h.store.GetUserByEmailGlobal(r.Context(), email); {
	case err == nil:
		return http.StatusConflict, emailTaken
	case !errors.Is(err, database.ErrNotFound):
		return http.StatusInternalServerError, "Erro ao conferir o e-mail"
	}
	return 0, ""
}

// update muda uma coisa por vez: status, papel ou senha.
func (h *TeamHandler) update(w http.ResponseWriter, r *http.Request, tenantID uuid.UUID) {
	var req struct {
		UserID        uuid.UUID `json:"user_id"`
		Status        string    `json:"status"`
		Role          string    `json:"role"`
		ResetPassword bool      `json:"reset_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Pedido inválido")
		return
	}
	actor := getClaims(r)
	if req.UserID == actor.UserID {
		ErrorResponse(w, http.StatusForbidden, "Ninguém muda o próprio acesso. Peça a outro gerente.")
		return
	}
	target, err := h.store.GetUserByID(r.Context(), tenantID, req.UserID)
	if errors.Is(err, database.ErrNotFound) {
		ErrorResponse(w, http.StatusNotFound, "Pessoa não encontrada na equipe.")
		return
	}
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar a equipe")
		return
	}

	change := database.AccessChange{TenantID: tenantID, TargetID: target.ID, ActorID: actor.UserID, ActorVersion: actor.Version}
	switch {
	case req.ResetPassword && req.Status == "" && req.Role == "":
		h.resetPassword(w, r, target, change)
	case req.Role != "" && req.Status == "" && !req.ResetPassword:
		role, ok := teamRole(w, req.Role)
		if !ok {
			return
		}
		change.Role = role
		if h.recordAndChange(w, r, audit.EventUserRoleChanged, target, change, "role", role) {
			JSONResponse(w, http.StatusOK, map[string]any{"user_id": target.ID, "role": role})
		}
	case req.Status == database.UserStatusActive && req.Role == "" && !req.ResetPassword:
		change.Status = req.Status
		if h.recordAndChange(w, r, audit.EventUserUnblocked, target, change) {
			JSONResponse(w, http.StatusOK, map[string]any{"user_id": target.ID, "status": req.Status})
		}
	case req.Status == database.UserStatusBlocked && req.Role == "" && !req.ResetPassword:
		// O bloqueio não espera a auditoria: tirar o acesso vem primeiro.
		change.Status = req.Status
		if !h.change(w, r, change) {
			return
		}
		resp := map[string]any{"user_id": target.ID, "status": req.Status}
		if h.record(r, audit.EventUserBlocked, target) != nil {
			resp["warning"] = "Acesso bloqueado, mas o registro na auditoria falhou. Anote o bloqueio."
		}
		JSONResponse(w, http.StatusOK, resp)
	default:
		ErrorResponse(w, http.StatusBadRequest, "Escolha uma mudança: bloquear, desbloquear, papel ou senha.")
	}
}

func (h *TeamHandler) resetPassword(w http.ResponseWriter, r *http.Request, target *database.User, change database.AccessChange) {
	password, hash, until, err := auth.NewProvisionalPassword()
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao gerar a senha provisória")
		return
	}
	change.PasswordHash, change.ProvisionalUntil = hash, &until
	if h.recordAndChange(w, r, audit.EventUserPasswordReset, target, change) {
		JSONResponse(w, http.StatusOK, map[string]any{"user_id": target.ID, "provisional_password": password, "provisional_until": until})
	}
}

// recordAndChange só muda o acesso depois de registrar. Se falhar, já respondeu.
func (h *TeamHandler) recordAndChange(w http.ResponseWriter, r *http.Request, event string, target *database.User, change database.AccessChange, extra ...string) bool {
	if h.record(r, event, target, extra...) != nil {
		ErrorResponse(w, http.StatusServiceUnavailable, unrecorded)
		return false
	}
	return h.change(w, r, change)
}

func (h *TeamHandler) change(w http.ResponseWriter, r *http.Request, change database.AccessChange) bool {
	err := h.store.ChangeUserAccess(r.Context(), change)
	switch {
	case errors.Is(err, database.ErrStaleActor):
		ErrorResponse(w, http.StatusConflict, "Seu acesso mudou. Entre de novo.")
	case errors.Is(err, database.ErrNotFound):
		ErrorResponse(w, http.StatusNotFound, "Pessoa não encontrada na equipe.")
	case err != nil:
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao gravar a mudança")
	default:
		h.sigHub.CutUser(change.TargetID, uuid.Nil)
		return true
	}
	return false
}

// record grava o evento com os nomes de quem fez e de quem sofreu; extra são pares chave e valor.
func (h *TeamHandler) record(r *http.Request, event string, target *database.User, extra ...string) error {
	if target.TenantID == uuid.Nil { // a cadeia de auditoria é por empresa; o master não tem uma
		log.Printf("[Equipe] %s: %s por %s", event, target.ID, getClaims(r).UserID)
		return nil
	}
	details := accessDetails(getClaims(r), target)
	details["email"] = target.Email
	for i := 0; i+1 < len(extra); i += 2 {
		details[extra[i]] = extra[i+1]
	}
	_, err := h.auditMgr.RecordEvent(r.Context(), h.store, target.TenantID, event, details)
	if err != nil {
		log.Printf("[Equipe] Falha ao registrar %s: %v", event, err)
	}
	return err
}

// teamRole aceita só papéis que existem dentro de uma empresa.
func teamRole(w http.ResponseWriter, role string) (string, bool) {
	norm, ok := database.NormalizeRole(role)
	if !ok {
		ErrorResponse(w, http.StatusBadRequest, "Papel inválido.")
		return "", false
	}
	if isPlatformProviderRole(norm) {
		ErrorResponse(w, http.StatusForbidden, "Este papel não existe dentro de uma empresa.")
		return "", false
	}
	return norm, true
}
