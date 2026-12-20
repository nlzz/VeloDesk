package hub

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

func TestRealtimeHubTenantAndTicketBroadcast(t *testing.T) {
	h := NewRealtimeHub()
	tenantA := uuid.New()
	tenantB := uuid.New()
	company1 := uuid.New()
	company2 := uuid.New()
	ticket1 := uuid.New()

	subAgentA1 := NewSubscriber("agent-a1", tenantA, database.RoleSupportAgent)
	subAgentA1.UserID = uuid.New()
	subAgentA1.SetPortfolio([]uuid.UUID{company1})

	subAgentA2 := NewSubscriber("agent-a2", tenantA, database.RoleSupportAgent)
	subAgentA2.UserID = uuid.New()
	subAgentA2.SetPortfolio([]uuid.UUID{company2})

	subInternal := NewSubscriber("it-a", tenantA, database.RoleInternalITSupport)
	subAdminA := NewSubscriber("admin-a", tenantA, database.RoleCompanyAdmin)
	subTechB := NewSubscriber("tech-b", tenantB, database.RoleSupportAgent)
	subAnon := NewSubscriber("anon", tenantA, "ANONYMOUS")
	subClient := NewSubscriber("client-1", uuid.Nil, "CLIENT")

	h.Register(subAgentA1)
	h.Register(subAgentA2)
	h.Register(subInternal)
	h.Register(subAdminA)
	h.Register(subTechB)
	h.Register(subAnon)
	h.Register(subClient)

	h.SubscribeTicket("client-1", ticket1)
	h.SubscribeTicket("agent-a1", ticket1)

	// 1. Evento de suporte da company1 -> agentA1 e adminA recebem; agentA2, internal, tenantB e anon NÃO recebem
	h.BroadcastToTenant(tenantA, HubMessage{
		Type:            TypeNewTicket,
		TenantID:        tenantA.String(),
		Category:        CategorySupport,
		TargetProfile:   database.TerminalProfileClientOnDemand,
		ClientCompanyID: company1.String(),
		Payload:         map[string]string{"subject": "Ajuda com ERP"},
	})

	for _, sub := range []*Subscriber{subAgentA1, subAdminA} {
		select {
		case msg := <-sub.Send:
			var hm HubMessage
			if err := json.Unmarshal(msg, &hm); err != nil || hm.Type != TypeNewTicket {
				t.Fatalf("%s recebeu mensagem inválida: %s", sub.ID, string(msg))
			}
		case <-time.After(300 * time.Millisecond):
			t.Fatalf("%s deveria ter recebido evento da company1", sub.ID)
		}
	}
	for _, sub := range []*Subscriber{subAgentA2, subInternal, subTechB, subAnon} {
		select {
		case msg := <-sub.Send:
			t.Fatalf("Vazamento! %s recebeu evento indevido: %s", sub.ID, string(msg))
		default:
		}
	}

	// 2. Evento de auditoria/monitoramento -> apenas adminA recebe
	h.BroadcastToTenant(tenantA, HubMessage{
		Type:     TypeDeviceStatus,
		TenantID: tenantA.String(),
		Category: CategoryMonitoring,
		Payload:  map[string]string{"event": "corp_activity"},
	})
	select {
	case <-subAdminA.Send:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("adminA deveria receber evento de monitoramento")
	}
	for _, sub := range []*Subscriber{subAgentA1, subAgentA2, subInternal, subAnon} {
		select {
		case msg := <-sub.Send:
			t.Fatalf("Violação RBAC! %s recebeu monitoramento: %s", sub.ID, string(msg))
		default:
		}
	}

	// 3. Evento CORPORATE_MANAGED -> internal e adminA recebem; SUPPORT_AGENT NÃO recebe
	h.BroadcastToTenant(tenantA, HubMessage{
		Type:          TypeDeviceStatus,
		TenantID:      tenantA.String(),
		Category:      CategoryCorporate,
		TargetProfile: database.TerminalProfileCorporateManaged,
		Payload:       map[string]string{"status": "ONLINE"},
	})
	for _, sub := range []*Subscriber{subInternal, subAdminA} {
		select {
		case <-sub.Send:
		case <-time.After(300 * time.Millisecond):
			t.Fatalf("%s deveria receber evento CORPORATE_MANAGED", sub.ID)
		}
	}
	for _, sub := range []*Subscriber{subAgentA1, subAgentA2, subAnon} {
		select {
		case msg := <-sub.Send:
			t.Fatalf("Vazamento CORPORATE_MANAGED para %s: %s", sub.ID, string(msg))
		default:
		}
	}

	// 4. Broadcast dinâmico após revogar carteira
	h.UpdateSubscriberPortfolio(tenantA, subAgentA1.UserID, []uuid.UUID{})
	h.BroadcastToTenant(tenantA, HubMessage{
		Type:            TypeTicketUpdate,
		TenantID:        tenantA.String(),
		Category:        CategorySupport,
		TargetProfile:   database.TerminalProfileClientOnDemand,
		ClientCompanyID: company1.String(),
		Payload:         map[string]string{"status": "RESOLVED"},
	})
	select {
	case msg := <-subAgentA1.Send:
		t.Fatalf("agentA1 recebeu evento após revogação de carteira: %s", string(msg))
	default:
	}

	// 5. Broadcast direto de ticket para cliente inscrito
	h.BroadcastToTicket(ticket1, HubMessage{
		Type:     TypeTicketMessage,
		TicketID: ticket1.String(),
		Payload:  map[string]string{"sender": "Suporte", "message": "Olá!"},
	})
	select {
	case <-subClient.Send:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("Cliente não recebeu mensagem do ticket")
	}

	for _, sub := range []*Subscriber{subAgentA1, subAgentA2, subInternal, subAdminA, subTechB, subAnon, subClient} {
		h.Unregister(sub)
	}
}
