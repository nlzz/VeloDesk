package hub

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"velodesk-server/internal/database"
)

// Message types for real-time hub
const (
	TypeNewTicket     = "new_ticket"
	TypeTicketUpdate  = "ticket_update"
	TypeTicketMessage = "ticket_message"
	TypeSessionChat   = "session_chat"
	TypeDeviceStatus  = "device_status"
	TypeFileTransfer  = "file_transfer_alert"
)

// Categorias de roteamento usadas para filtragem estrita por papel e carteira.
const (
	CategorySupport    = "support"
	CategoryCorporate  = "corporate"
	CategoryAudit      = "audit"
	CategoryMonitoring = "monitoring"
	CategorySystem     = "system"
)

// HubMessage envelope padrão para mensagens em tempo real.
type HubMessage struct {
	Type            string      `json:"type"`
	TenantID        string      `json:"tenant_id,omitempty"`
	TicketID        string      `json:"ticket_id,omitempty"`
	SessionID       string      `json:"session_id,omitempty"`
	Category        string      `json:"category,omitempty"`
	TargetProfile   string      `json:"target_profile,omitempty"`
	ClientCompanyID string      `json:"client_company_id,omitempty"`
	Payload         interface{} `json:"payload"`
	Timestamp       time.Time   `json:"timestamp"`
}

// Subscriber representa um cliente conectado escutando eventos em tempo real.
type Subscriber struct {
	ID                string
	TenantID          uuid.UUID
	UserID            uuid.UUID
	Role              string
	AllowedCompanyIDs map[uuid.UUID]bool
	Send              chan []byte
	TicketIDs         map[uuid.UUID]bool
	mu                sync.RWMutex
}

// NewSubscriber cria um novo assinante sem permissão implícita de carteira.
func NewSubscriber(id string, tenantID uuid.UUID, role string) *Subscriber {
	normRole := role
	if canonical, ok := database.NormalizeRole(role); ok {
		normRole = canonical
	}
	return &Subscriber{
		ID:                id,
		TenantID:          tenantID,
		Role:              normRole,
		AllowedCompanyIDs: make(map[uuid.UUID]bool),
		Send:              make(chan []byte, 128),
		TicketIDs:         make(map[uuid.UUID]bool),
	}
}

// SetPortfolio atualiza a lista de empresas-clientes permitidas para um assinante.
func (s *Subscriber) SetPortfolio(companyIDs []uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := make(map[uuid.UUID]bool, len(companyIDs))
	for _, id := range companyIDs {
		if id != uuid.Nil {
			m[id] = true
		}
	}
	s.AllowedCompanyIDs = m
}

func (s *Subscriber) hasCompanyAccess(companyID uuid.UUID) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.AllowedCompanyIDs[companyID]
}

// RealtimeHub gerencia broadcast e mensageria em tempo real com isolamento estrito.
type RealtimeHub struct {
	subscribers map[string]*Subscriber
	tenantSubs  map[uuid.UUID]map[string]*Subscriber
	ticketSubs  map[uuid.UUID]map[string]*Subscriber
	mu          sync.RWMutex
}

// NewRealtimeHub inicializa o hub de mensageria.
func NewRealtimeHub() *RealtimeHub {
	return &RealtimeHub{
		subscribers: make(map[string]*Subscriber),
		tenantSubs:  make(map[uuid.UUID]map[string]*Subscriber),
		ticketSubs:  make(map[uuid.UUID]map[string]*Subscriber),
	}
}

// Register adiciona um assinante ao hub. Assinantes anônimos ou sem papel autenticado
// nunca são adicionados ao índice de broadcasts do tenant.
func (h *RealtimeHub) Register(sub *Subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.subscribers[sub.ID] = sub

	if sub.TenantID != uuid.Nil && isTenantBroadcastEligibleRole(sub.Role) {
		if h.tenantSubs[sub.TenantID] == nil {
			h.tenantSubs[sub.TenantID] = make(map[string]*Subscriber)
		}
		h.tenantSubs[sub.TenantID][sub.ID] = sub
	}
}

// Unregister remove um assinante e fecha seu canal de envio.
func (h *RealtimeHub) Unregister(sub *Subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.subscribers, sub.ID)

	if sub.TenantID != uuid.Nil && h.tenantSubs[sub.TenantID] != nil {
		delete(h.tenantSubs[sub.TenantID], sub.ID)
		if len(h.tenantSubs[sub.TenantID]) == 0 {
			delete(h.tenantSubs, sub.TenantID)
		}
	}

	sub.mu.RLock()
	ticketIDs := make([]uuid.UUID, 0, len(sub.TicketIDs))
	for tid := range sub.TicketIDs {
		ticketIDs = append(ticketIDs, tid)
	}
	sub.mu.RUnlock()

	for _, ticketID := range ticketIDs {
		if h.ticketSubs[ticketID] != nil {
			delete(h.ticketSubs[ticketID], sub.ID)
			if len(h.ticketSubs[ticketID]) == 0 {
				delete(h.ticketSubs, ticketID)
			}
		}
	}

	close(sub.Send)
}

// SubscribeTicket inscreve um cliente para receber atualizações de um chamado específico.
func (h *RealtimeHub) SubscribeTicket(subID string, ticketID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()

	sub, ok := h.subscribers[subID]
	if !ok {
		return
	}

	sub.mu.Lock()
	sub.TicketIDs[ticketID] = true
	sub.mu.Unlock()

	if h.ticketSubs[ticketID] == nil {
		h.ticketSubs[ticketID] = make(map[string]*Subscriber)
	}
	h.ticketSubs[ticketID][subID] = sub
}

// UpdateSubscriberPortfolio atualiza em tempo real a carteira de todas as conexões ativas de um usuário.
func (h *RealtimeHub) UpdateSubscriberPortfolio(tenantID, userID uuid.UUID, companyIDs []uuid.UUID) {
	h.mu.RLock()
	subsMap := h.tenantSubs[tenantID]
	targets := make([]*Subscriber, 0)
	for _, sub := range subsMap {
		if sub.UserID == userID {
			targets = append(targets, sub)
		}
	}
	h.mu.RUnlock()

	for _, sub := range targets {
		sub.SetPortfolio(companyIDs)
	}
}

func isTenantBroadcastEligibleRole(role string) bool {
	switch role {
	case database.RoleCompanyAdmin,
		database.RoleCorporateAuditor,
		database.RoleInternalITSupport,
		database.RoleSupportAgent,
		database.RolePlatformProvider:
		return true
	default:
		return false
	}
}

// canReceiveTenantMessage aplica as regras RBAC e de carteira antes do enfileiramento.
func canReceiveTenantMessage(sub *Subscriber, msg HubMessage) bool {
	role := sub.Role

	// Proibição total de auditoria e monitoramento para atendimento externo e suporte interno.
	if msg.Category == CategoryAudit || msg.Category == CategoryMonitoring {
		return role == database.RoleCompanyAdmin || role == database.RoleCorporateAuditor
	}

	// Eventos corporativos internos nunca vão para SUPPORT_AGENT.
	if msg.TargetProfile == database.TerminalProfileCorporateManaged || msg.Category == CategoryCorporate {
		return role == database.RoleCompanyAdmin ||
			role == database.RoleCorporateAuditor ||
			role == database.RoleInternalITSupport
	}

	// Eventos de atendimento externo (CLIENT_ON_DEMAND) filtrados por carteira para SUPPORT_AGENT.
	if msg.TargetProfile == database.TerminalProfileClientOnDemand || msg.Category == CategorySupport {
		switch role {
		case database.RoleCompanyAdmin, database.RoleCorporateAuditor:
			return true
		case database.RoleSupportAgent:
			if msg.ClientCompanyID == "" {
				return false
			}
			cid, err := uuid.Parse(msg.ClientCompanyID)
			if err != nil || cid == uuid.Nil {
				return false
			}
			return sub.hasCompanyAccess(cid)
		default:
			return false
		}
	}

	// Mensagens de sistema sem perfil/categoria específica: apenas gerência e auditoria.
	return role == database.RoleCompanyAdmin || role == database.RoleCorporateAuditor
}

// BroadcastToTenant envia mensagem apenas aos assinantes autorizados por papel, perfil e carteira.
func (h *RealtimeHub) BroadcastToTenant(tenantID uuid.UUID, msg HubMessage) {
	h.mu.RLock()
	subsMap := h.tenantSubs[tenantID]
	if len(subsMap) == 0 {
		h.mu.RUnlock()
		return
	}

	channels := make([]chan []byte, 0, len(subsMap))
	for _, sub := range subsMap {
		if canReceiveTenantMessage(sub, msg) {
			channels = append(channels, sub.Send)
		}
	}
	h.mu.RUnlock()

	if len(channels) == 0 {
		return
	}

	msg.Timestamp = time.Now().UTC()
	raw, err := json.Marshal(msg)
	if err != nil {
		log.Printf("[RealtimeHub] Erro ao serializar broadcast de tenant: %v", err)
		return
	}

	for _, ch := range channels {
		select {
		case ch <- raw:
		default:
			// Canal cheio, descarta silenciosamente para não bloquear
		}
	}
}

// BroadcastToTicket envia mensagem para técnicos e clientes inscritos no chamado.
func (h *RealtimeHub) BroadcastToTicket(ticketID uuid.UUID, msg HubMessage) {
	h.mu.RLock()
	subsMap := h.ticketSubs[ticketID]
	if len(subsMap) == 0 {
		h.mu.RUnlock()
		return
	}

	channels := make([]chan []byte, 0, len(subsMap))
	for _, sub := range subsMap {
		channels = append(channels, sub.Send)
	}
	h.mu.RUnlock()

	msg.Timestamp = time.Now().UTC()
	raw, err := json.Marshal(msg)
	if err != nil {
		log.Printf("[RealtimeHub] Erro ao serializar broadcast de ticket: %v", err)
		return
	}

	for _, ch := range channels {
		select {
		case ch <- raw:
		default:
		}
	}
}

// PumpSubscriber escuta mensagens e envia via WebSocket.
func PumpSubscriber(conn *websocket.Conn, sub *Subscriber) {
	for raw := range sub.Send {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			break
		}
	}
}
