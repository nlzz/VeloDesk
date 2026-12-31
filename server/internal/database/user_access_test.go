package database_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

// stores roda o mesmo contrato na memória e, com TEST_DATABASE_URL, num Postgres descartável.
func stores(t *testing.T, contract func(*testing.T, database.Store)) {
	t.Run("memória", func(t *testing.T) { contract(t, database.NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("TEST_DATABASE_URL")
		if dsn == "" {
			t.Skip("TEST_DATABASE_URL não definida")
		}
		store, err := database.NewPostgresStore(dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if err := store.Migrate(context.Background(), database.SchemaSQL); err != nil {
			t.Fatal(err)
		}
		contract(t, store)
	})
}

func TestPostgresAndMemoryChangeUserAccess(t *testing.T) {
	stores(t, func(t *testing.T, store database.Store) {
		ctx := context.Background()
		tenants := make([]uuid.UUID, 2)
		for i := range tenants {
			tenant := &database.Tenant{Name: "T", Slug: uuid.NewString()}
			if err := store.CreateTenant(ctx, tenant); err != nil {
				t.Fatal(err)
			}
			tenants[i] = tenant.ID
		}
		create := func(tenant uuid.UUID, role string, until *time.Time) uuid.UUID {
			t.Helper()
			user := &database.User{TenantID: tenant, Name: "U", Email: uuid.NewString() + "@alfa.test", PasswordHash: "h0", Role: role, ProvisionalUntil: until}
			if err := store.CreateUser(ctx, user); err != nil {
				t.Fatal(err)
			}
			return user.ID
		}
		read := func(id uuid.UUID) *database.User {
			t.Helper()
			user, err := store.GetUserByIDGlobal(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return user
		}
		until := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
		ana := create(tenants[0], database.RoleCompanyAdmin, nil)
		tec := create(tenants[0], database.RoleSupportAgent, &until)
		stranger := create(tenants[1], database.RoleCompanyAdmin, nil)
		if got := read(tec).ProvisionalUntil; got == nil || !got.Equal(until) {
			t.Fatalf("o cadastro perdeu a validade da provisória: %v", got)
		}
		company := &database.ClientCompany{TenantID: tenants[0], Name: "C", Slug: "c"}
		if err := store.CreateClientCompany(ctx, company); err != nil {
			t.Fatal(err)
		}
		if err := store.AssignPortfolio(ctx, &database.PortfolioAssignment{TenantID: tenants[0], UserID: tec, ClientCompanyID: company.ID}); err != nil {
			t.Fatal(err)
		}

		change := func(c database.AccessChange) error {
			if c.TenantID == uuid.Nil {
				c.TenantID = tenants[0]
			}
			return store.ChangeUserAccess(ctx, c)
		}
		for why, tc := range map[string]struct {
			change database.AccessChange
			want   error
		}{
			"alvo de outra empresa":      {database.AccessChange{TargetID: stranger, ActorID: ana, Status: database.UserStatusBlocked}, database.ErrNotFound},
			"autor de outra empresa":     {database.AccessChange{TargetID: tec, ActorID: stranger, Status: database.UserStatusBlocked}, database.ErrStaleActor},
			"autor que não é gerente":    {database.AccessChange{TargetID: ana, ActorID: tec, Status: database.UserStatusBlocked}, database.ErrStaleActor},
			"autor com login já trocado": {database.AccessChange{TargetID: tec, ActorID: ana, ActorVersion: 7, Status: database.UserStatusBlocked}, database.ErrStaleActor},
		} {
			if err := change(tc.change); !errors.Is(err, tc.want) {
				t.Errorf("%s: esperava %v, obteve %v", why, tc.want, err)
			}
		}
		if got := read(tec); got.TokenVersion != 0 || got.Status != database.UserStatusActive {
			t.Fatalf("mudança recusada deixou rastro: %+v", got)
		}

		// A própria senha: vale para quem não é gerente e encerra a provisória.
		if err := change(database.AccessChange{TargetID: tec, ActorID: tec, PasswordHash: "h1"}); err != nil {
			t.Fatal(err)
		}
		if got := read(tec); got.PasswordHash != "h1" || got.ProvisionalUntil != nil || got.TokenVersion != 1 || got.Role != database.RoleSupportAgent {
			t.Errorf("troca da própria senha: %+v", got)
		}
		// Uma troca pedida antes de outra mudança perde.
		if err := change(database.AccessChange{TargetID: tec, ActorID: tec, ActorVersion: 0, PasswordHash: "h2"}); !errors.Is(err, database.ErrStaleActor) {
			t.Errorf("troca atrasada: %v", err)
		}
		if err := change(database.AccessChange{TargetID: tec, ActorID: ana, Role: database.RoleCorporateAuditor}); err != nil {
			t.Fatal(err)
		}
		if ok, _ := store.HasActivePortfolioAssignment(ctx, tenants[0], tec, company.ID); ok || read(tec).Role != database.RoleCorporateAuditor {
			t.Error("quem deixou de ser técnico manteve a carteira")
		}

		master := create(uuid.Nil, database.RolePlatformProvider, nil)
		if err := store.ChangeUserAccess(ctx, database.AccessChange{TargetID: master, PasswordHash: "h3", ProvisionalUntil: &until}); err != nil {
			t.Fatal(err)
		}
		if got := read(master); got.PasswordHash != "h3" || got.ProvisionalUntil == nil || got.TokenVersion != 1 {
			t.Errorf("senha do master: %+v", got)
		}
		if err := store.ChangeUserAccess(ctx, database.AccessChange{TargetID: ana, PasswordHash: "h4"}); !errors.Is(err, database.ErrNotFound) {
			t.Errorf("o caminho do master alcançou alguém de uma empresa: %v", err)
		}
	})
}

func TestPostgresAndMemoryKeepEmailUnique(t *testing.T) {
	stores(t, func(t *testing.T, store database.Store) {
		ctx := context.Background()
		email := uuid.NewString() + "@alfa.test"
		tenants := []uuid.UUID{uuid.Nil}
		for range 2 {
			tenant := &database.Tenant{Name: "T", Slug: uuid.NewString()}
			if err := store.CreateTenant(ctx, tenant); err != nil {
				t.Fatal(err)
			}
			tenants = append(tenants, tenant.ID)
		}
		if err := store.CreateUser(ctx, &database.User{TenantID: tenants[1], Name: "U", Email: email, Role: database.RoleCompanyAdmin}); err != nil {
			t.Fatal(err)
		}
		for _, tenant := range tenants {
			err := store.CreateUser(ctx, &database.User{TenantID: tenant, Name: "U", Email: strings.ToUpper(email), Role: database.RolePlatformProvider})
			if !errors.Is(err, database.ErrAlreadyExists) {
				t.Errorf("e-mail repetido na empresa %s: %v", tenant, err)
			}
		}
		if _, err := store.GetUserByEmail(ctx, tenants[1], strings.ToUpper(email)); err != nil {
			t.Errorf("busca na empresa: %v", err)
		}
		if _, err := store.GetUserByEmailGlobal(ctx, strings.ToUpper(email)); err != nil {
			t.Errorf("busca global: %v", err)
		}
	})
}

func TestMutualBlockKeepsOneManager(t *testing.T) {
	stores(t, func(t *testing.T, store database.Store) {
		ctx := context.Background()
		tenant := &database.Tenant{Name: "T", Slug: uuid.NewString()}
		if err := store.CreateTenant(ctx, tenant); err != nil {
			t.Fatal(err)
		}
		managers := make([]uuid.UUID, 2)
		for i := range managers {
			user := &database.User{TenantID: tenant.ID, Name: "G", Email: uuid.NewString() + "@alfa.test", Role: database.RoleCompanyAdmin}
			if err := store.CreateUser(ctx, user); err != nil {
				t.Fatal(err)
			}
			managers[i] = user.ID
		}
		for range 20 {
			versions, errs := make([]int, 2), make([]error, 2)
			for i, id := range managers {
				user, err := store.GetUserByIDGlobal(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				versions[i] = user.TokenVersion
			}
			var wg sync.WaitGroup
			for i := range managers {
				wg.Go(func() {
					errs[i] = store.ChangeUserAccess(ctx, database.AccessChange{
						TenantID: tenant.ID, ActorID: managers[i], ActorVersion: versions[i], TargetID: managers[1-i], Status: database.UserStatusBlocked,
					})
				})
			}
			wg.Wait()
			if (errs[0] == nil) == (errs[1] == nil) {
				t.Fatalf("exatamente um dos dois bloqueios precisa perder: %v", errs)
			}
			for _, id := range managers {
				if err := store.ChangeUserAccess(ctx, database.AccessChange{TenantID: tenant.ID, TargetID: id, Status: database.UserStatusActive}); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

func TestPostgresAndMemoryRefuseTheSameCompanyName(t *testing.T) {
	stores(t, func(t *testing.T, store database.Store) {
		ctx := context.Background()
		tenant := &database.Tenant{Name: "T", Slug: uuid.NewString()}
		if err := store.CreateTenant(ctx, tenant); err != nil {
			t.Fatal(err)
		}
		company := func(name string) (*database.ClientCompany, error) {
			cc := &database.ClientCompany{TenantID: tenant.ID, Name: name, Slug: uuid.NewString()}
			return cc, store.CreateClientCompany(ctx, cc)
		}
		if _, err := company("Oficina Central"); err != nil {
			t.Fatal(err)
		}
		if _, err := company("oficina central"); !errors.Is(err, database.ErrAlreadyExists) {
			t.Errorf("criar só trocando as maiúsculas: %v", err)
		}
		other, err := company("Padaria")
		if err != nil {
			t.Fatal(err)
		}
		other.Name = "OFICINA CENTRAL"
		if err := store.UpdateClientCompany(ctx, other); !errors.Is(err, database.ErrAlreadyExists) {
			t.Errorf("renomear só trocando as maiúsculas: %v", err)
		}
		other.Name = "PADARIA"
		if err := store.UpdateClientCompany(ctx, other); err != nil {
			t.Errorf("corrigir as maiúsculas do próprio nome: %v", err)
		}
	})
}
