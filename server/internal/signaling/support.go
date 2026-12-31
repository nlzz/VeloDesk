package signaling

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
)

// maxSupportText é o tamanho do pedido em letras; o agente usa o mesmo limite.
const maxSupportText = 200

// handleSupportRequest põe um pedido do terminal na fila de chamados. Não libera acesso nenhum.
func (h *Hub) handleSupportRequest(c *Client, raw []byte) {
	var msg SupportRequestMessage
	if c.Device == nil || json.Unmarshal(raw, &msg) != nil {
		return
	}
	text := strings.Join(strings.Fields(msg.Description), " ")
	reason := "Descreva o problema em até 200 letras."
	switch {
	case !h.supportEnabled(c.Device):
		reason = "O suporte desta empresa atende por outro canal."
	case text != "" && utf8.RuneCountInString(text) <= maxSupportText:
		reason = h.openTicket(c.Device, text)
	}
	c.SendJSON(SupportAckMessage{Type: TypeSupportAck, Error: reason})
}

// supportEnabled diz se a empresa do terminal usa o botão "Chamar o suporte". Na dúvida, não.
func (h *Hub) supportEnabled(device *database.Device) bool {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if device.ClientCompanyID != nil {
		company, err := h.store.GetClientCompanyByID(ctx, device.TenantID, *device.ClientCompanyID)
		return err == nil && !company.SupportDisabled
	}
	tenant, err := h.store.GetTenantByID(ctx, device.TenantID)
	return err == nil && !tenant.SupportDisabled
}

// SetSupportEnabled liga ou desliga o botão de uma empresa-cliente, ou dos computadores internos
// com uuid.Nil, e avisa os terminais conectados.
func (h *Hub) SetSupportEnabled(ctx context.Context, tenantID, companyID uuid.UUID, enabled bool) error {
	if companyID == uuid.Nil {
		tenant, err := h.store.GetTenantByID(ctx, tenantID)
		if err != nil {
			return err
		}
		tenant.SupportDisabled = !enabled
		if err := h.store.UpdateTenant(ctx, tenant); err != nil {
			return err
		}
	} else {
		company, err := h.store.GetClientCompanyByID(ctx, tenantID, companyID)
		if err != nil {
			return err
		}
		company.SupportDisabled = !enabled
		if err := h.store.UpdateClientCompany(ctx, company); err != nil {
			return err
		}
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, agent := range h.agents {
		var owner uuid.UUID
		if agent.Device.ClientCompanyID != nil {
			owner = *agent.Device.ClientCompanyID
		}
		if agent.Device.TenantID == tenantID && owner == companyID {
			agent.SendJSON(SupportPolicyMessage{Type: TypeSupportPolicy, Enabled: enabled})
		}
	}
	return nil
}

// openTicket devolve o motivo da recusa, ou vazio se o chamado entrou na fila.
// shortcut: lê os chamados da empresa a cada pedido; consultar só os do terminal quando a fila for grande.
func (h *Hub) openTicket(device *database.Device, text string) string {
	const failed = "Não foi possível enviar o pedido agora. Tente de novo."
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()

	tickets, err := h.store.ListTickets(ctx, device.TenantID)
	if err != nil {
		log.Printf("[Signaling] Fila de chamados indisponível: %v", err)
		return failed
	}
	for _, t := range tickets {
		if t.DeviceID != nil && *t.DeviceID == device.ID && t.Status == database.TicketPending {
			return "Você já tem um pedido na fila. O suporte vai falar com você."
		}
	}

	ticket := &database.Ticket{
		TenantID:        device.TenantID,
		DeviceID:        &device.ID,
		AgentID:         device.AgentID,
		TerminalProfile: device.TerminalProfile,
		ClientCompanyID: device.ClientCompanyID,
		RequesterName:   device.Hostname,
		Subject:         text,
		Status:          database.TicketPending,
	}
	if err := h.store.CreateTicket(ctx, ticket); err != nil {
		log.Printf("[Signaling] Chamado do terminal %s não gravado: %v", device.AgentID, err)
		return failed
	}
	if _, err := h.auditMgr.RecordEvent(ctx, h.store, device.TenantID, audit.EventTicketCreated, map[string]interface{}{
		"ticket_id":        ticket.ID.String(),
		"subject":          ticket.Subject,
		"requester":        ticket.RequesterName,
		"agent_id":         ticket.AgentID,
		"terminal_profile": ticket.TerminalProfile,
	}); err != nil {
		log.Printf("[Signaling] Chamado %s sem registro na auditoria: %v", ticket.ID, err)
	}
	return ""
}
