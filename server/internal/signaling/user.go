package signaling

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

const (
	accessRevoked = "access_revoked"
	accessChanged = "Seu acesso mudou. Entre de novo no painel."
)

// AuthenticateUser valida um login do painel. É a única porta: REST e /ws passam por aqui.
// auth.ErrInvalidToken é login recusado; qualquer outro erro é falha do servidor.
func (h *Hub) AuthenticateUser(ctx context.Context, token string) (*auth.JWTClaims, error) {
	claims, err := auth.ValidateToken(h.config.JWTSecret, token)
	if err != nil {
		return nil, auth.ErrInvalidToken
	}
	return h.currentUser(ctx, claims)
}

// currentUser troca o que o token diz pelo que o banco diz agora. O token só prova quem é.
func (h *Hub) currentUser(ctx context.Context, claims *auth.JWTClaims) (*auth.JWTClaims, error) {
	user, err := h.store.GetUserByIDGlobal(ctx, claims.UserID)
	if errors.Is(err, database.ErrNotFound) {
		return nil, auth.ErrInvalidToken
	}
	if err != nil {
		return nil, err
	}
	role, known := database.NormalizeRole(user.Role)
	if !known || user.Status != database.UserStatusActive || user.TenantID != claims.TenantID || user.TokenVersion != claims.Version ||
		(user.ProvisionalUntil != nil && time.Now().After(*user.ProvisionalUntil)) {
		return nil, auth.ErrInvalidToken
	}
	if user.TenantID != uuid.Nil {
		tenant, err := h.store.GetTenantByID(ctx, user.TenantID)
		if err != nil {
			return nil, err
		}
		if tenant.Status == database.TenantStatusBlocked {
			return nil, auth.ErrInvalidToken
		}
	}
	current := *claims
	current.Name, current.Email, current.Role = user.Name, user.Email, role
	current.MustChangePassword = user.ProvisionalUntil != nil
	return &current, nil
}

// CutUser encerra os atendimentos de um usuário numa empresa, ou em todas com uuid.Nil, e recusa os pedidos
// dele que ainda estejam sendo conferidos. Chamar depois de gravar a mudança no banco.
func (h *Hub) CutUser(userID, tenantID uuid.UUID) {
	h.mu.Lock()
	for id, viewer := range h.viewers {
		if viewer.User.UserID == userID {
			delete(h.viewers, id)
		}
	}
	var ended []*Session
	for id, session := range h.sessions {
		if session.Viewer.User.UserID == userID && (tenantID == uuid.Nil || session.Agent.Device.TenantID == tenantID) {
			delete(h.sessions, id)
			ended = append(ended, session)
		}
	}
	h.mu.Unlock()

	for _, session := range ended {
		msg := DisconnectMessage{Type: TypeDisconnect, SessionID: session.ID, Reason: accessRevoked}
		session.Agent.SendJSON(msg)
		session.Viewer.SendJSON(msg)
		h.recordEnd(session, nil)
		log.Printf("[Signaling] Sessão %s encerrada: o acesso de quem atendia foi cortado", session.ID)
	}
}
