package database

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPortfolioAndTerminalProfileIsolation(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()

	tenantA := &Tenant{Name: "Tenant A", Slug: "tenant-a"}
	tenantB := &Tenant{Name: "Tenant B", Slug: "tenant-b"}
	if err := store.CreateTenant(ctx, tenantA); err != nil {
		t.Fatalf("CreateTenant A: %v", err)
	}
	if err := store.CreateTenant(ctx, tenantB); err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	// Empresas-clientes no Tenant A
	cc1 := &ClientCompany{TenantID: tenantA.ID, Name: "Cliente XYZ", Slug: "xyz"}
	cc2 := &ClientCompany{TenantID: tenantA.ID, Name: "Cliente WZ", Slug: "wz"}
	if err := store.CreateClientCompany(ctx, cc1); err != nil {
		t.Fatalf("CreateClientCompany cc1: %v", err)
	}
	if err := store.CreateClientCompany(ctx, cc2); err != nil {
		t.Fatalf("CreateClientCompany cc2: %v", err)
	}

	// Dispositivo CLIENT_ON_DEMAND sem client_company_id deve falhar
	invalidDev := &Device{
		TenantID:        tenantA.ID,
		AgentID:         "invalid-1",
		Hostname:        "PC-INVALIDO",
		TerminalProfile: TerminalProfileClientOnDemand,
	}
	if err := store.CreateDevice(ctx, invalidDev); err != ErrInvalidScope {
		t.Fatalf("Esperava ErrInvalidScope para CLIENT_ON_DEMAND sem client_company_id, obteve %v", err)
	}

	// Dispositivo CORPORATE_MANAGED com client_company_id deve falhar
	invalidCorp := &Device{
		TenantID:        tenantA.ID,
		AgentID:         "invalid-2",
		Hostname:        "PC-CORP-INVALIDO",
		TerminalProfile: TerminalProfileCorporateManaged,
		ClientCompanyID: &cc1.ID,
	}
	if err := store.CreateDevice(ctx, invalidCorp); err != ErrInvalidScope {
		t.Fatalf("Esperava ErrInvalidScope para CORPORATE_MANAGED com client_company_id, obteve %v", err)
	}

	// Dispositivo com mesmo agent_id em tenants diferentes não deve colidir
	devA := &Device{
		TenantID:        tenantA.ID,
		AgentID:         "100-200-300",
		Hostname:        "PC-A",
		TerminalProfile: TerminalProfileClientOnDemand,
		ClientCompanyID: &cc1.ID,
	}
	devB := &Device{
		TenantID:        tenantB.ID,
		AgentID:         "100-200-300",
		Hostname:        "PC-B",
		TerminalProfile: TerminalProfileCorporateManaged,
	}
	if err := store.CreateDevice(ctx, devA); err != nil {
		t.Fatalf("CreateDevice A: %v", err)
	}
	if err := store.CreateDevice(ctx, devB); err != nil {
		t.Fatalf("CreateDevice B com mesmo agent_id: %v", err)
	}

	// Carteira somente permite SUPPORT_AGENT
	auditor := &User{TenantID: tenantA.ID, Name: "Auditor", Email: "aud@a.com", PasswordHash: "x", Role: RoleCorporateAuditor}
	agent1 := &User{TenantID: tenantA.ID, Name: "Suporte 1", Email: "s1@a.com", PasswordHash: "x", Role: RoleSupportAgent}
	_ = store.CreateUser(ctx, auditor)
	_ = store.CreateUser(ctx, agent1)

	if err := store.AssignPortfolio(ctx, &PortfolioAssignment{
		TenantID:        tenantA.ID,
		UserID:          auditor.ID,
		ClientCompanyID: cc1.ID,
	}); err != ErrInvalidScope {
		t.Fatalf("Esperava ErrInvalidScope ao atribuir carteira para AUDITOR, obteve %v", err)
	}

	pa := &PortfolioAssignment{TenantID: tenantA.ID, UserID: agent1.ID, ClientCompanyID: cc1.ID}
	if err := store.AssignPortfolio(ctx, pa); err != nil {
		t.Fatalf("AssignPortfolio: %v", err)
	}

	if ok, _ := store.HasActivePortfolioAssignment(ctx, tenantA.ID, agent1.ID, cc1.ID); !ok {
		t.Fatal("Deveria possuir acesso ativo à cc1")
	}
	if ok, _ := store.HasActivePortfolioAssignment(ctx, tenantA.ID, agent1.ID, cc2.ID); ok {
		t.Fatal("Não deveria possuir acesso à cc2")
	}

	if err := store.RevokePortfolio(ctx, tenantA.ID, pa.ID); err != nil {
		t.Fatalf("RevokePortfolio: %v", err)
	}
	if ok, _ := store.HasActivePortfolioAssignment(ctx, tenantA.ID, agent1.ID, cc1.ID); ok {
		t.Fatal("Acesso à cc1 deveria estar revogado")
	}
}

func TestAppendAuditEventAtomicConcurrency(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	tenantID := uuid.New()

	const workers = 20
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			defer wg.Done()
			_, err := store.AppendAuditEventAtomic(ctx, tenantID, func(last *AuditEvent) (*AuditEvent, error) {
				var seq int64 = 1
				prev := ""
				if last != nil {
					seq = last.SequenceNumber + 1
					prev = last.HMACSHA256
				}
				return &AuditEvent{
					TenantID:          tenantID,
					SequenceNumber:    seq,
					PreviousEventHash: prev,
					HMACSHA256:        fmt.Sprintf("mac-%d", seq),
					EventType:         "TEST",
					Details:           map[string]interface{}{"worker": i},
					CreatedAt:         time.Now().UTC(),
				}, nil
			})
			if err != nil {
				t.Errorf("AppendAuditEventAtomic falhou: %v", err)
			}
		}()
	}
	wg.Wait()

	events, err := store.ListAuditEvents(ctx, tenantID)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(events) != workers {
		t.Fatalf("Esperava %d eventos, obteve %d", workers, len(events))
	}
	for i, e := range events {
		if e.SequenceNumber != int64(i+1) {
			t.Fatalf("Sequência quebrada no índice %d: %d", i, e.SequenceNumber)
		}
	}
}
