package database_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/database"
)

// TestPostgresTenantIsolation exige TEST_DATABASE_URL apontando para um Postgres descartável.
func TestPostgresTenantIsolation(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL não definida")
	}
	ctx := context.Background()
	store, err := database.NewPostgresStore(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i := 0; i < 2; i++ { // a segunda passada prova que a migração é idempotente
		if err := store.Migrate(ctx, database.SchemaSQL); err != nil {
			t.Fatal(err)
		}
	}

	const agentID = "111-222-333" // mesmo código nos dois tenants, de propósito
	tenants := make([]uuid.UUID, 2)
	devices := make([]uuid.UUID, 2)
	for i := range tenants {
		tenant := &database.Tenant{Name: "T", Slug: uuid.NewString()}
		if err := store.CreateTenant(ctx, tenant); err != nil {
			t.Fatal(err)
		}
		device := &database.Device{TenantID: tenant.ID, AgentID: agentID, Hostname: "pc", SecretHash: tenant.Slug}
		if err := store.CreateDevice(ctx, device); err != nil {
			t.Fatal(err)
		}
		tenants[i], devices[i] = tenant.ID, device.ID

		device.Hostname, device.AgentVersion, device.Goodbye = "pc-novo", "1.1.0", "suspend"
		if err := store.TouchDevice(ctx, device); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetDeviceByIDGlobal(ctx, device.ID)
		if err != nil || got.TenantID != tenant.ID || got.SecretHash != tenant.Slug || got.Hostname != "pc-novo" {
			t.Fatalf("a autenticação do terminal depende da busca global: %+v (%v)", got, err)
		}
		repeated := &database.Device{TenantID: tenant.ID, AgentID: agentID, Hostname: "intruso"}
		if err := store.CreateDevice(ctx, repeated); !errors.Is(err, database.ErrAlreadyExists) {
			t.Fatalf("um código repetido não pode substituir o terminal existente: %v", err)
		}
	}
	if _, err := store.GetDeviceByIDGlobal(ctx, uuid.New()); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("esperava ErrNotFound: %v", err)
	}

	for i, tenantID := range tenants {
		list, err := store.ListDevices(ctx, tenantID)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].ID != devices[i] {
			t.Fatalf("tenant %d deveria ver só o próprio dispositivo, viu %+v", i, list)
		}
		if list[0].AgentVersion != "1.1.0" || list[0].Goodbye != "suspend" {
			t.Fatalf("versão ou despedida não voltou do banco: %+v", list[0])
		}
	}
	if _, err := store.GetDeviceByID(ctx, tenants[0], devices[1]); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("dispositivo de outro tenant acessível por ID: %v", err)
	}
	if list, err := store.ListDevices(ctx, uuid.Nil); err != nil || len(list) != 0 {
		t.Fatalf("sem tenant nada pode ser visível: %d itens, err=%v", len(list), err)
	}

	email := uuid.NewString() + "@teste.local"
	user := &database.User{TenantID: tenants[0], Name: "U", Email: email, PasswordHash: "x", Role: database.RoleCompanyAdmin}
	if err := store.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetUserByEmailGlobal(ctx, email); err != nil || got.ID != user.ID {
		t.Fatalf("login sem slug depende da busca global: %v", err)
	}
	if _, err := store.GetUserByEmail(ctx, tenants[1], email); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("usuário de outro tenant acessível: %v", err)
	}

	mgr := audit.NewManager([]byte("k"))
	for i := 0; i < 2; i++ {
		if _, err := mgr.RecordEvent(ctx, store, tenants[0], audit.EventAuthLogin, map[string]interface{}{"n": i}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := store.ListAuditEvents(ctx, tenants[0])
	if err != nil || len(events) != 2 {
		t.Fatalf("esperava 2 eventos, obteve %d (%v)", len(events), err)
	}
	if ok, err := mgr.VerifyChain(events); !ok {
		t.Fatalf("cadeia íntegra acusada de adulteração após ida e volta no banco: %v", err)
	}
}
