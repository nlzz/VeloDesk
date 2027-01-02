package signaling

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

// Session liga um técnico a um terminal. Nada trafega entre eles antes de o terminal aprovar.
type Session struct {
	ID        string
	Agent     *Client
	Viewer    *Client
	Approved  bool
	StartedAt time.Time
	record    sync.Mutex // o fim só é gravado depois do início
}

// peerOf devolve o outro lado da sessão, ou nil se c não participa dela.
func (s *Session) peerOf(c *Client) *Client {
	switch c {
	case s.Agent:
		return s.Viewer
	case s.Viewer:
		return s.Agent
	}
	return nil
}

// O terminal informa só o motivo; o texto que o técnico lê é sempre do servidor.
var denialMessages = map[string]string{
	"closed":       "O cliente ainda não permitiu o acesso, ou o código venceu. Peça para ele clicar em \"Permitir acesso\" e informar o código.",
	"invalid_code": "Código incorreto. Confira os números com o cliente.",
	"busy":         "Este computador já está em atendimento.",
}

// handleConsent aplica a decisão do terminal sobre um pedido de acesso.
func (h *Hub) handleConsent(c *Client, raw []byte) {
	var msg ConsentMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}

	h.mu.Lock()
	session := h.sessions[msg.SessionID]
	if session == nil || session.Agent != c || session.Approved {
		h.mu.Unlock()
		return
	}
	if msg.Type != TypeConsentApproved {
		delete(h.sessions, session.ID)
		h.mu.Unlock()
		log.Printf("[Signaling] Terminal %s recusou o acesso de %s: %q", c.ID, session.Viewer.ID, msg.Reason)
		session.Viewer.SendJSON(ConnectErrorMessage{
			Type:    TypeConnectError,
			Message: cmp.Or(denialMessages[msg.Reason], "O computador recusou o acesso."),
		})
		return
	}
	session.Approved = true
	session.StartedAt = time.Now()
	session.record.Lock()
	h.mu.Unlock()
	h.Changed(c.Device.TenantID)
	err := h.recordStart(session)
	session.record.Unlock()

	if err != nil {
		log.Printf("[Signaling] Sessão %s encerrada: não foi possível registrá-la: %v", session.ID, err)
		h.mu.Lock()
		delete(h.sessions, session.ID)
		h.mu.Unlock()
		c.SendJSON(DisconnectMessage{Type: TypeDisconnect, SessionID: session.ID, Reason: "server_error"})
		session.Viewer.SendJSON(ConnectErrorMessage{Type: TypeConnectError, Message: "Não foi possível registrar o atendimento. Tente novamente."})
		h.recordEnd(session, c)
		return
	}

	session.Viewer.SendJSON(ConnectAckMessage{
		Type:      TypeConnectAck,
		SessionID: session.ID,
		TargetID:  c.ID,
		TURNCredentials: auth.GenerateTURNCredentials(
			h.config.TurnSecret,
			h.config.StunURL,
			h.config.TurnURL,
			session.Viewer.ID,
			h.config.TurnTTL,
		),
	})
	log.Printf("[Signaling] Sessão %s aprovada pelo terminal %s para %s", session.ID, c.ID, session.Viewer.ID)
}

// recordStart grava quem entrou, em qual computador, de onde e com qual consentimento.
func (h *Hub) recordStart(s *Session) error {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()

	device, user := s.Agent.Device, s.Viewer.User
	if err := h.store.CreateSession(ctx, &database.SessionLog{
		TenantID:        device.TenantID,
		SessionID:       s.ID,
		AgentID:         device.AgentID,
		TerminalProfile: device.TerminalProfile,
		ClientCompanyID: device.ClientCompanyID,
		TechUserID:      &user.UserID,
		TechName:        operatorName(user),
		Status:          "ACTIVE",
		StartedAt:       s.StartedAt.UTC(),
	}); err != nil {
		return err
	}
	_, err := h.auditMgr.RecordEvent(ctx, h.store, device.TenantID, audit.EventSessionStarted, map[string]interface{}{
		"session_id":       s.ID,
		"agent_id":         device.AgentID,
		"terminal_profile": device.TerminalProfile,
		"tech_id":          user.UserID.String(),
		"tech_name":        operatorName(user),
		"consent":          "SWITCH_AND_CODE",
		"ip":               s.Viewer.IP,
	})
	return err
}

// recordEnd fecha o registro de uma sessão aprovada; by é o lado que encerrou ou caiu, ou nil se o acesso foi cortado.
// shortcut: se o servidor cair, a sessão fica ACTIVE no banco; fechar as órfãs no início se a lista passar a ser exibida.
func (h *Hub) recordEnd(s *Session, by *Client) {
	if !s.Approved {
		return
	}
	h.Changed(s.Agent.Device.TenantID)
	s.record.Lock()
	defer s.record.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()

	endedBy := accessRevoked
	switch by {
	case s.Viewer:
		endedBy = "operator"
	case s.Agent:
		endedBy = "terminal"
	}
	tenantID, seconds := s.Agent.Device.TenantID, int(time.Since(s.StartedAt).Seconds())
	if err := h.store.CloseSession(ctx, tenantID, s.ID, "CLOSED", seconds); err != nil {
		log.Printf("[Signaling] Falha ao fechar o registro da sessão %s: %v", s.ID, err)
	}
	if _, err := h.auditMgr.RecordEvent(ctx, h.store, tenantID, audit.EventSessionEnded, map[string]interface{}{
		"session_id":       s.ID,
		"ended_by":         endedBy,
		"duration_seconds": seconds,
	}); err != nil {
		log.Printf("[Signaling] Falha ao auditar o fim da sessão %s: %v", s.ID, err)
	}
}

// handleAssistRequest pede ao terminal o diagnóstico que o provedor leva ao Claude.
// Só sai depois de registrado, e a liberação é conferida de novo: pode ter vencido na sessão.
func (h *Hub) handleAssistRequest(c *Client, raw []byte) {
	var msg AssistRequestMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	h.mu.RLock()
	session := h.sessions[msg.SessionID]
	open := session != nil && session.Viewer == c && session.Approved
	h.mu.RUnlock()
	if !open {
		return
	}

	refuse := func(reason string) {
		c.SendJSON(AssistReportMessage{Type: TypeAssistReport, SessionID: session.ID, Error: reason})
	}
	if !database.IsPlatformProviderRole(c.User.Role) {
		refuse("Só o usuário master pode levar um atendimento ao Claude.")
		return
	}
	_, err := h.deviceForUser(c.User, session.Agent.ID)
	if errors.Is(err, database.ErrNotFound) {
		refuse("A liberação de acesso a esta empresa venceu ou foi revogada.")
		return
	}
	if err == nil {
		err = h.recordAssist(session)
	}
	if err != nil {
		log.Printf("[Signaling] Diagnóstico da sessão %s não pedido, sem registro: %v", session.ID, err)
		refuse("Não foi possível registrar o envio na auditoria. Tente novamente.")
		return
	}
	session.Agent.SendJSON(AssistRequestMessage{Type: TypeAssistRequest, SessionID: session.ID})
}

func (h *Hub) recordAssist(session *Session) error {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	_, err := h.auditMgr.RecordEvent(ctx, h.store, session.Agent.Device.TenantID, audit.EventAssistantShared, map[string]interface{}{
		"session_id":       session.ID,
		"agent_id":         session.Agent.ID,
		"provider_user_id": session.Viewer.User.UserID.String(),
		"destination":      "Claude (Anthropic)",
		"content":          "screen, diagnostics",
	})
	return err
}

func operatorName(user *auth.JWTClaims) string {
	return cmp.Or(user.Name, user.Email)
}
