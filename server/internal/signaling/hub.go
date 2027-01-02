package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

var jsonMarshal = json.Marshal

// Hub gerencia agentes registrados, visualizadores conectados e sessões ativas
type Hub struct {
	config    *config.Config
	store     database.Store
	auditMgr  *audit.Manager
	agents    map[uuid.UUID]*Client // device_id -> Client
	viewers   map[string]*Client    // viewer_id -> Client
	sessions  map[string]*Session   // session_id -> Session
	watchers  map[*Client]uuid.UUID // painel aberto -> tenant que ele acompanha
	notices   map[uuid.UUID]bool    // tenants com aviso já marcado
	startTime time.Time
	mu        sync.RWMutex
}

// NewHub instancia um novo Hub central de sinalização
func NewHub(cfg *config.Config, store database.Store, auditMgr *audit.Manager) *Hub {
	return &Hub{
		config:    cfg,
		store:     store,
		auditMgr:  auditMgr,
		agents:    make(map[uuid.UUID]*Client),
		viewers:   make(map[string]*Client),
		sessions:  make(map[string]*Session),
		watchers:  make(map[*Client]uuid.UUID),
		notices:   make(map[uuid.UUID]bool),
		startTime: time.Now(),
	}
}

// Stats armazena métricas operacionais para o endpoint /api/v1/health
type Stats struct {
	UptimeSeconds  int64 `json:"uptime_seconds"`
	ActiveAgents   int   `json:"active_agents"`
	ActiveViewers  int   `json:"active_viewers"`
	ActiveSessions int   `json:"active_sessions"`
}

// GetStats retorna as estatísticas em tempo real
func (h *Hub) GetStats() Stats {
	h.mu.RLock()
	defer h.mu.RUnlock()

	return Stats{
		UptimeSeconds:  int64(time.Since(h.startTime).Seconds()),
		ActiveAgents:   len(h.agents),
		ActiveViewers:  len(h.viewers),
		ActiveSessions: len(h.sessions),
	}
}

// Presence informa se o terminal tem uma conexão aberta agora e quem o está atendendo por ela.
func (h *Hub) Presence(deviceID uuid.UUID) (online bool, attendedBy string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	agent := h.agents[deviceID]
	if agent == nil {
		return false, ""
	}
	for _, session := range h.sessions {
		if session.Agent == agent && session.Approved {
			return true, operatorName(session.Viewer.User)
		}
	}
	return true, ""
}

// handleWatch inscreve um painel nos avisos da empresa. O primeiro sai na hora: a lista dele pode já estar velha.
func (h *Hub) handleWatch(c *Client, raw []byte) {
	var msg WatchMessage
	if c.User == nil || json.Unmarshal(raw, &msg) != nil {
		return
	}
	tenantID := c.User.TenantID
	if database.IsPlatformProviderRole(c.User.Role) {
		tenantID, _ = uuid.Parse(msg.TenantID)
	}
	h.mu.Lock()
	h.watchers[c] = tenantID
	h.mu.Unlock()
	c.SendJSON(MessageEnvelope{Type: TypeChanged})
}

// Changed avisa os painéis da empresa de que a lista ou a fila mudou, no máximo uma vez por segundo.
// Não diz o quê: quem recebe busca de novo, e a busca confere o acesso.
func (h *Hub) Changed(tenantID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.notices[tenantID] {
		return
	}
	h.notices[tenantID] = true
	time.AfterFunc(time.Second, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.notices, tenantID)
		for panel, watched := range h.watchers {
			if watched == tenantID {
				panel.SendJSON(MessageEnvelope{Type: TypeChanged})
			}
		}
	})
}

// isCurrent diz se esta é a conexão em uso do terminal, e não uma que outra já substituiu.
func (h *Hub) isCurrent(c *Client) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return c.Role == RoleAgent && h.agents[c.Device.ID] == c
}

// handleGoodbye anota por que o terminal vai sumir e fecha a conexão, para o painel saber na hora.
func (h *Hub) handleGoodbye(c *Client, raw []byte) {
	var msg GoodbyeMessage
	if json.Unmarshal(raw, &msg) != nil || c.Role != RoleAgent {
		return
	}
	if slices.Contains(goodbyeReasons, msg.Reason) {
		c.Device.Goodbye = msg.Reason
	}
	c.Close()
}

// UnregisterClient limpa referências do cliente ao desconectar
func (h *Hub) UnregisterClient(c *Client) {
	// Uma conexão já substituída não grava mais nada: a versão e a despedida são da atual.
	if h.isCurrent(c) {
		h.touch(c)
	}

	h.mu.Lock()
	delete(h.watchers, c)
	// Compara a conexão: após uma reconexão, o terminal já pertence ao cliente novo.
	lost := c.Role == RoleAgent && h.agents[c.Device.ID] == c
	if lost {
		delete(h.agents, c.Device.ID)
		log.Printf("[Signaling] Agente desconectado: ID %s", c.ID)
	} else if c.Role == RoleViewer && c.ID != "" {
		delete(h.viewers, c.ID)
		log.Printf("[Signaling] Viewer desconectado: ID %s", c.ID)
	}
	var ended []*Session
	for id, session := range h.sessions {
		if session.peerOf(c) != nil {
			delete(h.sessions, id)
			ended = append(ended, session)
		}
	}
	h.mu.Unlock()
	if lost {
		h.Changed(c.Device.TenantID)
	}

	for _, session := range ended {
		session.peerOf(c).SendJSON(DisconnectMessage{
			Type:      TypeDisconnect,
			SessionID: session.ID,
			Reason:    "peer_disconnected",
		})
		h.recordEnd(session, c)
		log.Printf("[Signaling] Sessão encerrada por desconexão: %s", session.ID)
	}
}

// HandleMessage processa e roteia mensagens JSON recebidas de um cliente
func (h *Hub) HandleMessage(c *Client, raw []byte) {
	var env MessageEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		log.Printf("[Signaling] Mensagem inválida recebida: %v", err)
		return
	}

	switch env.Type {
	case TypeRegister:
		h.handleRegister(c, raw)

	case TypeConnectRequest:
		h.handleConnectRequest(c, raw)

	case TypeConsentApproved, TypeConsentDenied:
		h.handleConsent(c, raw)

	case TypeWebRTCOffer:
		h.forwardToPeer(c, raw, TypeWebRTCOffer)

	case TypeWebRTCAnswer:
		h.forwardToPeer(c, raw, TypeWebRTCAnswer)

	case TypeICECandidate:
		h.forwardToPeer(c, raw, TypeICECandidate)

	case TypeAssistRequest:
		h.handleAssistRequest(c, raw)

	case TypeAssistReport:
		h.forwardToPeer(c, raw, TypeAssistReport)

	case TypeSupportRequest:
		h.handleSupportRequest(c, raw)

	case TypeDisconnect:
		h.handleDisconnect(c, raw)

	case TypeWatch:
		h.handleWatch(c, raw)

	case TypeGoodbye:
		h.handleGoodbye(c, raw)

	case TypePing:
		c.SendJSON(HeartbeatMessage{Type: TypePong})
		h.offerUpdate(c)

	default:
		log.Printf("[Signaling] Tipo de mensagem desconhecido: %s", env.Type)
	}
}

// handleRegister registra o Host Agent e gera credenciais TURN
func (h *Hub) handleRegister(c *Client, raw []byte) {
	var msg RegisterMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		c.SendJSON(RegisterAckMessage{
			Type:    TypeRegisterAck,
			Status:  "error",
			Message: "Payload de registro malformado",
		})
		return
	}

	var credential string
	if c.Enrollment != nil && c.Device == nil {
		device, cred, err := h.enroll(c.Enrollment, msg.Hostname)
		if err != nil {
			log.Printf("[Signaling] Cadastro de terminal recusado: %v", err)
			reason := enrollRefusal("erro interno, tente novamente")
			errors.As(err, &reason)
			c.SendJSON(RegisterAckMessage{
				Type:    TypeRegisterAck,
				Status:  "error",
				Message: "Cadastro recusado: " + reason.Error(),
			})
			return
		}
		c.Device, credential = device, cred
	}
	if c.Device == nil {
		c.SendJSON(RegisterAckMessage{
			Type:    TypeRegisterAck,
			Status:  "error",
			Message: "Esta conexão não pertence a um terminal cadastrado",
		})
		return
	}
	if msg.Hostname != "" {
		c.Device.Hostname = msg.Hostname
	}
	c.Device.AgentVersion, c.Device.Goodbye = cleanVersion(msg.Version), ""

	h.mu.Lock()
	c.ID = c.Device.AgentID
	c.Role = RoleAgent
	h.agents[c.Device.ID] = c
	h.mu.Unlock()
	h.touch(c)
	h.Changed(c.Device.TenantID)

	turnCreds := auth.GenerateTURNCredentials(
		h.config.TurnSecret,
		h.config.StunURL,
		h.config.TurnURL,
		c.ID,
		h.config.TurnTTL,
	)

	c.SendJSON(RegisterAckMessage{
		Type:            TypeRegisterAck,
		Status:          "ok",
		AgentID:         c.ID,
		Credential:      credential,
		TURNCredentials: turnCreds,
		SupportEnabled:  h.supportEnabled(c.Device),
		SupportCompany:  h.supportCompany(c.Device),
	})
	h.offerUpdate(c)

	log.Printf("[Signaling] Agente registrado: ID=%s, Host=%s, Versão=%s", c.ID, c.Device.Hostname, c.Device.AgentVersion)
}

// handleConnectRequest leva ao terminal o pedido de um técnico. Quem responde ao técnico é handleConsent.
func (h *Hub) handleConnectRequest(c *Client, raw []byte) {
	var msg ConnectRequestMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		c.SendJSON(ConnectErrorMessage{
			Type:    TypeConnectError,
			Message: "Payload de conexão malformado",
		})
		return
	}

	if c.User == nil {
		c.SendJSON(ConnectErrorMessage{
			Type:    TypeConnectError,
			Message: "Apenas usuários do painel podem iniciar sessões",
		})
		return
	}
	h.mu.Lock()
	if c.ID == "" {
		c.ID = "viewer-" + uuid.New().String()[:8]
	}
	c.Role = RoleViewer
	// Entra em viewers antes de o usuário ser lido: ou a leitura já vê um bloqueio, ou CutUser o tira daqui.
	h.viewers[c.ID] = c
	h.mu.Unlock()

	refuse := func(message string) {
		c.SendJSON(ConnectErrorMessage{Type: TypeConnectError, Message: message})
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	user, err := h.currentUser(ctx, c.User)
	if err != nil || user.MustChangePassword {
		if err != nil && !errors.Is(err, auth.ErrInvalidToken) {
			log.Printf("[Signaling] Falha ao conferir o login de %s: %v", c.ID, err)
			refuse("Não foi possível conferir o seu acesso agora. Tente de novo.")
			return
		}
		refuse(accessChanged)
		return
	}
	device, err := h.deviceForUser(user, msg.TargetID)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		log.Printf("[Signaling] Falha ao autorizar acesso ao terminal %s: %v", msg.TargetID, err)
	}
	if device != nil && device.ClientCompanyID != nil {
		company, err := h.store.GetClientCompanyByID(ctx, device.TenantID, *device.ClientCompanyID)
		if err != nil {
			log.Printf("[Signaling] Falha ao conferir a empresa do terminal %s: %v", msg.TargetID, err)
			refuse("Não foi possível conferir a empresa agora. Tente de novo.")
			return
		}
		if company.Status != database.ClientCompanyStatusActive {
			refuse("O atendimento a esta empresa está suspenso. Fale com o gerente.")
			return
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.viewers[c.ID] != c {
		refuse(accessChanged)
		return
	}

	var agent *Client
	if device != nil {
		agent = h.agents[device.ID]
	}
	// Mesma resposta para inexistente, offline e sem permissão: não revela quais códigos existem.
	if agent == nil {
		c.SendJSON(ConnectErrorMessage{
			Type:    TypeConnectError,
			Message: fmt.Sprintf("Agente com ID %s não encontrado ou está offline.", msg.TargetID),
		})
		return
	}

	for _, session := range h.sessions {
		if session.Viewer == c {
			c.SendJSON(ConnectErrorMessage{
				Type:    TypeConnectError,
				Message: "Já existe um pedido de acesso em andamento nesta conexão.",
			})
			return
		}
	}

	session := &Session{ID: "sess_" + uuid.New().String(), Agent: agent, Viewer: c}
	h.sessions[session.ID] = session
	agent.SendJSON(IncomingConnectionMessage{
		Type:         TypeIncomingConnection,
		SessionID:    session.ID,
		OperatorName: operatorName(c.User),
		Code:         msg.Code,
	})
	log.Printf("[Signaling] Pedido de acesso %s: %s -> terminal %s", session.ID, c.ID, agent.ID)
}

// forwardToPeer encaminha mensagens WebRTC (Offer, Answer, Candidate) diretamente ao outro lado da sessão
func (h *Hub) forwardToPeer(c *Client, raw []byte, msgType string) {
	var base struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &base); err != nil || base.SessionID == "" {
		log.Printf("[Signaling] Falha ao extrair session_id para %s", msgType)
		return
	}

	h.mu.RLock()
	session := h.sessions[base.SessionID]
	approved := session != nil && session.Approved
	h.mu.RUnlock()
	if !approved {
		log.Printf("[Signaling] Sessão %s inexistente ou não aprovada: %s descartada", base.SessionID, msgType)
		return
	}
	if peer := session.peerOf(c); peer != nil {
		peer.enqueue(raw)
	}
}

// handleDisconnect encerra uma sessão ativa
func (h *Hub) handleDisconnect(c *Client, raw []byte) {
	var msg DisconnectMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}

	h.mu.Lock()
	session := h.sessions[msg.SessionID]
	// Quem não participa da sessão não pode encerrá-la.
	if session == nil || session.peerOf(c) == nil {
		h.mu.Unlock()
		return
	}
	delete(h.sessions, session.ID)
	h.mu.Unlock()

	session.peerOf(c).SendJSON(DisconnectMessage{
		Type:      TypeDisconnect,
		SessionID: session.ID,
		Reason:    msg.Reason,
	})
	h.recordEnd(session, c)
	log.Printf("[Signaling] Sessão %s encerrada por %s", session.ID, c.ID)
}
