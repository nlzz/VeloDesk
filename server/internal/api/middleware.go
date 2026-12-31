package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

type contextKey string

const (
	ContextKeyTenant      contextKey = "tenant"
	ContextKeyClaims      contextKey = "claims"
	ContextKeyBreakGlass  contextKey = "break_glass_grant"
	ContextKeyTicketToken contextKey = "ticket_token_claims"
)

// JSONResponse envia resposta em JSON com código de status HTTP.
func JSONResponse(w http.ResponseWriter, status int, data interface{}) {
	// Uma lista vazia do banco é um slice nil, que viraria null no JSON.
	if v := reflect.ValueOf(data); v.Kind() == reflect.Slice && v.IsNil() {
		data = []struct{}{}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

// ErrorResponse envia erro JSON padronizado.
func ErrorResponse(w http.ResponseWriter, status int, message string) {
	JSONResponse(w, status, map[string]interface{}{
		"error":   true,
		"message": message,
	})
}

// CORSMiddleware aplica cabeçalhos para permitir acesso cross-origin.
func CORSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Tenant-Slug, X-Tenant-ID, X-Ticket-Token")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func getClaims(r *http.Request) *auth.JWTClaims {
	if claimsVal := r.Context().Value(ContextKeyClaims); claimsVal != nil {
		if c, ok := claimsVal.(*auth.JWTClaims); ok {
			return c
		}
	}
	return nil
}

func canonicalRole(claims *auth.JWTClaims) string {
	if claims == nil {
		return ""
	}
	norm, ok := database.NormalizeRole(claims.Role)
	if !ok {
		return ""
	}
	return norm
}

// isPlatformProviderRole verifica se o papel representa o provedor global.
func isPlatformProviderRole(role string) bool {
	return database.IsPlatformProviderRole(role)
}

// GetEffectiveTenantID determina o TenantID aplicável à requisição.
// Usuários de tenant ficam rigidamente presos ao TenantID do próprio JWT.
// PLATFORM_PROVIDER resolve o Tenant pelo contexto (headers/query), ficando sujeito ao BreakGlassMiddleware.
func GetEffectiveTenantID(r *http.Request) uuid.UUID {
	claims := getClaims(r)

	var contextTenantID uuid.UUID
	if tenantVal := r.Context().Value(ContextKeyTenant); tenantVal != nil {
		if t, ok := tenantVal.(*database.Tenant); ok && t != nil {
			contextTenantID = t.ID
		}
	}

	if claims != nil && isPlatformProviderRole(claims.Role) {
		if contextTenantID != uuid.Nil {
			return contextTenantID
		}
		if tidStr := r.Header.Get("X-Tenant-ID"); tidStr != "" {
			if parsed, err := uuid.Parse(tidStr); err == nil && parsed != uuid.Nil {
				return parsed
			}
		}
		if tidStr := r.URL.Query().Get("tenant_id"); tidStr != "" {
			if parsed, err := uuid.Parse(tidStr); err == nil && parsed != uuid.Nil {
				return parsed
			}
		}
		return uuid.Nil
	}

	if claims != nil && claims.TenantID != uuid.Nil {
		return claims.TenantID
	}

	return contextTenantID
}

// TenantMiddleware extrai o tenant a partir do slug ou cabeçalho.
func TenantMiddleware(store database.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var tenant *database.Tenant
			var err error

			slug := r.Header.Get("X-Tenant-Slug")
			tenantIDStr := r.Header.Get("X-Tenant-ID")

			if slug == "" {
				slug = r.URL.Query().Get("tenant")
				if slug == "" {
					slug = r.URL.Query().Get("tenant_slug")
				}
			}
			if tenantIDStr == "" {
				tenantIDStr = r.URL.Query().Get("tenant_id")
			}

			if slug != "" {
				tenant, err = store.GetTenantBySlug(r.Context(), slug)
			} else if tenantIDStr != "" {
				if uid, parseErr := uuid.Parse(tenantIDStr); parseErr == nil {
					tenant, err = store.GetTenantByID(r.Context(), uid)
				}
			}

			if tenant != nil && err == nil {
				ctx := context.WithValue(r.Context(), ContextKeyTenant, tenant)
				r = r.WithContext(ctx)
			}

			next.ServeHTTP(w, r)
		})
	}
}

// AuthMiddleware valida o token JWT, normaliza seu papel e popula as claims no contexto.
func AuthMiddleware(jwtSecret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
				ErrorResponse(w, http.StatusUnauthorized, "Token de autorização não fornecido")
				return
			}

			tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
			claims, err := auth.ValidateToken(jwtSecret, tokenStr)
			if err != nil {
				ErrorResponse(w, http.StatusUnauthorized, "Token inválido ou expirado")
				return
			}

			norm, ok := database.NormalizeRole(claims.Role)
			if !ok {
				ErrorResponse(w, http.StatusForbidden, "Papel de usuário inválido")
				return
			}
			claims.Role = norm

			if tenantVal := r.Context().Value(ContextKeyTenant); tenantVal != nil {
				tenant := tenantVal.(*database.Tenant)
				if !isPlatformProviderRole(claims.Role) && claims.TenantID != tenant.ID {
					ErrorResponse(w, http.StatusForbidden, "Acesso negado para este Tenant")
					return
				}
			}

			ctx := context.WithValue(r.Context(), ContextKeyClaims, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// OptionalAuthMiddleware extrai o token JWT caso fornecido, sem bloquear se ausente.
func OptionalAuthMiddleware(jwtSecret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
				tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
				if claims, err := auth.ValidateToken(jwtSecret, tokenStr); err == nil {
					if norm, ok := database.NormalizeRole(claims.Role); ok {
						claims.Role = norm
						ctx := context.WithValue(r.Context(), ContextKeyClaims, claims)
						r = r.WithContext(ctx)
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireRoles restringe a rota exclusivamente aos papéis canônicos listados (fail-closed,
// sem bypass automático silencioso para PLATFORM_PROVIDER).
func RequireRoles(allowedRoles ...string) func(http.Handler) http.Handler {
	roleMap := make(map[string]bool, len(allowedRoles))
	for _, r := range allowedRoles {
		if norm, ok := database.NormalizeRole(r); ok {
			roleMap[norm] = true
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := getClaims(r)
			if claims == nil {
				ErrorResponse(w, http.StatusUnauthorized, "Não autenticado")
				return
			}

			norm, ok := database.NormalizeRole(claims.Role)
			if !ok || !roleMap[norm] {
				ErrorResponse(w, http.StatusForbidden, "Permissão insuficiente para esta ação")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// BreakGlassMiddleware bloqueia qualquer acesso operacional ou nominal de PLATFORM_PROVIDER
// a um tenant sem concessão ativa em provider_break_glass_grants, emitindo trilha forense obrigatória.
func BreakGlassMiddleware(store database.Store, auditMgr *audit.Manager, requiredScope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := getClaims(r)
			if claims == nil || !isPlatformProviderRole(claims.Role) {
				next.ServeHTTP(w, r)
				return
			}

			tenantID := GetEffectiveTenantID(r)
			if tenantID == uuid.Nil {
				ErrorResponse(w, http.StatusUnauthorized, "Tenant não identificado para acesso break-glass")
				return
			}

			grant, err := store.GetActiveBreakGlassGrant(r.Context(), tenantID, claims.UserID, requiredScope)
			if err != nil || grant == nil {
				ErrorResponse(w, http.StatusForbidden, "Acesso negado: requer concessão break-glass ativa aprovada pelo administrador do tenant")
				return
			}

			if auditMgr != nil {
				_, _ = auditMgr.RecordEvent(r.Context(), store, tenantID, audit.EventBreakGlassAccess, map[string]interface{}{
					"grant_id":         grant.ID.String(),
					"provider_user_id": claims.UserID.String(),
					"scope":            requiredScope,
					"method":           r.Method,
					"path":             r.URL.Path,
				})
			}

			ctx := context.WithValue(r.Context(), ContextKeyBreakGlass, grant)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// allowedCompanySet carrega o conjunto de empresas-clientes ativas na carteira do SUPPORT_AGENT.
func allowedCompanySet(ctx context.Context, store database.Store, tenantID uuid.UUID, claims *auth.JWTClaims) (map[uuid.UUID]bool, error) {
	ids, err := store.ListAllowedClientCompanyIDs(ctx, tenantID, claims.UserID)
	if err != nil {
		return nil, err
	}
	res := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		res[id] = true
	}
	return res, nil
}
