package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

const (
	passwordPath        = "/api/v1/auth/password"
	minPasswordLength   = 15 // NIST SP 800-63B-4: 15 quando a senha é o único fator
	provisionalLifetime = 72 * time.Hour
)

// newProvisionalPassword gera uma senha de 80 bits no formato ABCD-EFGH-IJKL-MNOP; os hífens fazem parte dela.
func newProvisionalPassword() (password, hash string, until time.Time, err error) {
	letters := rand.Text()
	password = letters[:4] + "-" + letters[4:8] + "-" + letters[8:12] + "-" + letters[12:16]
	hash, err = auth.HashPassword(password, auth.DefaultArgon2Params)
	return password, hash, time.Now().UTC().Add(provisionalLifetime), err
}

// accessDetails identifica na auditoria quem fez e quem sofreu uma mudança de acesso.
func accessDetails(actor *auth.JWTClaims, target *database.User) map[string]any {
	return map[string]any{
		"actor_user_id": actor.UserID.String(),
		"actor_name":    actor.Name,
		"user_id":       target.ID.String(),
		"user_name":     target.Name,
	}
}

// HandleChangePassword troca a senha de quem está logado e encerra os outros logins dele.
func (h *AuthHandler) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		ErrorResponse(w, http.StatusMethodNotAllowed, "Método não permitido")
		return
	}
	var req struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorResponse(w, http.StatusBadRequest, "Pedido inválido")
		return
	}
	if utf8.RuneCountInString(req.New) < minPasswordLength {
		ErrorResponse(w, http.StatusBadRequest, "A senha nova precisa ter pelo menos 15 caracteres.")
		return
	}

	claims := getClaims(r)
	attempts := claims.UserID.String() // por usuário: errar aqui não trava o login do escritório
	if !h.limiter.take(attempts) {
		ErrorResponse(w, http.StatusTooManyRequests, "Muitas tentativas. Aguarde 15 minutos e tente de novo.")
		return
	}
	user, err := h.store.GetUserByIDGlobal(r.Context(), claims.UserID)
	if err != nil {
		h.limiter.giveBack(attempts)
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao carregar o usuário")
		return
	}
	if ok, err := auth.VerifyPassword(req.Current, user.PasswordHash); err != nil || !ok {
		ErrorResponse(w, http.StatusBadRequest, "A senha atual não confere.")
		return
	}
	h.limiter.giveBack(attempts)
	if req.New == req.Current {
		ErrorResponse(w, http.StatusBadRequest, "A senha nova precisa ser diferente da atual.")
		return
	}

	hash, err := auth.HashPassword(req.New, auth.DefaultArgon2Params)
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao gravar a senha")
		return
	}
	err = h.store.ChangeUserAccess(r.Context(), database.AccessChange{
		TenantID: user.TenantID, TargetID: user.ID, ActorID: user.ID, ActorVersion: claims.Version, PasswordHash: hash,
	})
	if errors.Is(err, database.ErrStaleActor) {
		ErrorResponse(w, http.StatusConflict, "Seu acesso mudou enquanto você trocava a senha. Entre de novo.")
		return
	}
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Erro ao gravar a senha")
		return
	}
	h.sigHub.CutUser(user.ID)
	if user.TenantID != uuid.Nil {
		if _, err := h.auditMgr.RecordEvent(r.Context(), h.store, user.TenantID, audit.EventUserPasswordChanged, accessDetails(claims, user)); err != nil {
			log.Printf("[Auth] Troca de senha de %s sem registro na auditoria: %v", user.ID, err)
		}
	}

	token, err := auth.GenerateToken(h.cfg.JWTSecret, user.TenantID, user.ID, user.Name, user.Email, claims.Role, claims.Version+1, 24*time.Hour)
	if err != nil {
		ErrorResponse(w, http.StatusInternalServerError, "Senha trocada, mas não foi possível continuar. Entre de novo.")
		return
	}
	JSONResponse(w, http.StatusOK, map[string]string{"token": token})
}
