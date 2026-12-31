package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

func TestEnrollmentLinkFollowsRoleAndPortfolio(t *testing.T) {
	mux, store, cfg, tenant, support := setupTestServer(t)
	ctx := context.Background()
	mine := &database.ClientCompany{TenantID: tenant.ID, Name: "Minha", Slug: "minha"}
	notMine := &database.ClientCompany{TenantID: tenant.ID, Name: "Outra", Slug: "outra"}
	other := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := store.CreateTenant(ctx, other); err != nil {
		t.Fatal(err)
	}
	foreign := &database.ClientCompany{TenantID: other.ID, Name: "Alheia", Slug: "alheia"}
	for _, cc := range []*database.ClientCompany{mine, notMine, foreign} {
		if err := store.CreateClientCompany(ctx, cc); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AssignPortfolio(ctx, &database.PortfolioAssignment{TenantID: tenant.ID, UserID: support.ID, ClientCompanyID: mine.ID}); err != nil {
		t.Fatal(err)
	}

	supportJWT, err := auth.GenerateToken(cfg.JWTSecret, tenant.ID, support.ID, "U", "u@alfa.com", support.Role, 0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, role string
		company    *uuid.UUID
		want       int
	}{
		{"gerente, cliente", database.RoleCompanyAdmin, &mine.ID, http.StatusCreated},
		{"gerente, corporativo", database.RoleCompanyAdmin, nil, http.StatusCreated},
		{"gerente, cliente de outro tenant", database.RoleCompanyAdmin, &foreign.ID, http.StatusNotFound},
		{"suporte, na carteira", database.RoleSupportAgent, &mine.ID, http.StatusCreated},
		{"suporte, fora da carteira", database.RoleSupportAgent, &notMine.ID, http.StatusForbidden},
		{"suporte, corporativo", database.RoleSupportAgent, nil, http.StatusForbidden},
		{"TI interna", database.RoleInternalITSupport, nil, http.StatusForbidden},
		{"auditor", database.RoleCorporateAuditor, nil, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jwt := supportJWT
			if tc.role != database.RoleSupportAgent {
				jwt = loginAs(t, store, cfg, tenant.ID, tc.role)
			}
			body, _ := json.Marshal(map[string]any{"client_company_id": tc.company})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/devices/enrollment-links", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+jwt)
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Fatalf("esperava %d, obteve %d: %s", tc.want, rr.Code, rr.Body)
			}
			if tc.want != http.StatusCreated {
				return
			}
			var got struct{ Token string }
			_ = json.Unmarshal(rr.Body.Bytes(), &got)
			claims, err := auth.ValidateEnrollmentToken(cfg.JWTSecret, got.Token)
			if err != nil || claims.TenantID != tenant.ID || (tc.company != nil && claims.ClientCompanyID != *tc.company) || (tc.company == nil && claims.ClientCompanyID != uuid.Nil) {
				t.Fatalf("token com escopo errado: %+v (%v)", claims, err)
			}
		})
	}
}

func TestAgentDownloadRequiresValidLink(t *testing.T) {
	mux, _, cfg, tenant, _ := setupTestServer(t)
	cfg.AgentBinary = filepath.Join(t.TempDir(), "agent.exe")
	token := func(ttl time.Duration) string {
		return auth.GenerateEnrollmentToken(cfg.JWTSecret, auth.EnrollmentClaims{TenantID: tenant.ID, ExpiresAt: time.Now().Add(ttl)})
	}
	get := func(file string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/download/"+file, nil))
		return rr
	}

	file := "velodesk-" + token(time.Hour) + ".exe"
	if rr := get(file); rr.Code != http.StatusNotFound {
		t.Fatalf("sem executável publicado esperava 404, obteve %d", rr.Code)
	}
	if err := os.WriteFile(cfg.AgentBinary, []byte("MZ-teste"), 0o600); err != nil {
		t.Fatal(err)
	}
	rr := get(file)
	if rr.Code != http.StatusOK || rr.Body.String() != "MZ-teste" || !strings.Contains(rr.Header().Get("Content-Disposition"), file) {
		t.Fatalf("download inesperado: %d %q %v", rr.Code, rr.Body, rr.Header())
	}
	for _, bad := range []string{"velodesk-" + token(-time.Second) + ".exe", "velodesk-agent.exe", "outro.exe"} {
		if rr := get(bad); rr.Code != http.StatusNotFound {
			t.Errorf("%s: esperava 404, obteve %d", bad, rr.Code)
		}
	}
}

func TestEmptyListsAreJSONArrays(t *testing.T) {
	mux, store, cfg, tenant, _ := setupTestServer(t)
	jwt := loginAs(t, store, cfg, tenant.ID, database.RoleCompanyAdmin)
	// O painel usa .length e .filter logo ao abrir; null derruba a tela de uma empresa nova.
	for _, path := range []string{"devices", "groups", "tags", "tickets", "client-companies", "sessions"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+jwt)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
			t.Errorf("%s: esperava [], obteve %s", path, got)
		}
	}
}
