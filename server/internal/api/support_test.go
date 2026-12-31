package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

func TestOnlyTheManagerChangesTheSupportButton(t *testing.T) {
	mux, store, cfg, tenant, user := setupTestServer(t)
	ctx := context.Background()
	other := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := store.CreateTenant(ctx, other); err != nil {
		t.Fatal(err)
	}
	mine := &database.ClientCompany{TenantID: tenant.ID, Name: "Minha", Slug: "minha"}
	foreign := &database.ClientCompany{TenantID: other.ID, Name: "Alheia", Slug: "alheia"}
	for _, cc := range []*database.ClientCompany{mine, foreign} {
		if err := store.CreateClientCompany(ctx, cc); err != nil {
			t.Fatal(err)
		}
	}
	do := func(method, role string, body any) *httptest.ResponseRecorder {
		t.Helper()
		jwt, err := auth.GenerateToken(cfg.JWTSecret, tenant.ID, user.ID, "U", "u@alfa.com", role, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1/support-button", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+jwt)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	list := func() map[uuid.UUID]bool {
		t.Helper()
		rr := do(http.MethodGet, database.RoleCompanyAdmin, nil)
		var items []supportButton
		if err := json.Unmarshal(rr.Body.Bytes(), &items); err != nil || rr.Code != http.StatusOK {
			t.Fatalf("lista: %d %s", rr.Code, rr.Body)
		}
		enabled := map[uuid.UUID]bool{}
		for _, item := range items {
			enabled[item.ClientCompanyID] = item.Enabled
		}
		return enabled
	}

	off := func(id uuid.UUID) supportButton { return supportButton{ClientCompanyID: id} }
	for _, role := range []string{database.RoleSupportAgent, database.RoleInternalITSupport, database.RoleCorporateAuditor} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			if rr := do(method, role, off(mine.ID)); rr.Code != http.StatusForbidden {
				t.Errorf("%s %s: esperava 403, obteve %d", role, method, rr.Code)
			}
		}
	}
	if got := list(); len(got) != 2 || !got[mine.ID] || !got[uuid.Nil] {
		t.Fatalf("deveria nascer ligado para a empresa e os internos: %v", got)
	}

	if rr := do(http.MethodPut, database.RoleCompanyAdmin, off(foreign.ID)); rr.Code != http.StatusNotFound {
		t.Fatalf("empresa de outro tenant: esperava 404, obteve %d", rr.Code)
	}
	if rr := do(http.MethodPut, database.RoleCompanyAdmin, off(mine.ID)); rr.Code != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d: %s", rr.Code, rr.Body)
	}
	if got := list(); got[mine.ID] || !got[uuid.Nil] {
		t.Fatalf("desligou o que não devia: %v", got)
	}
	if events, _ := store.ListAuditEvents(ctx, tenant.ID); len(events) == 0 || events[len(events)-1].EventType != "SUPPORT_BUTTON_CHANGED" {
		t.Fatalf("a mudança não foi registrada: %+v", events)
	}
}
