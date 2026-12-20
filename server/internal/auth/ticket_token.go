package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var (
	ErrInvalidTicketToken = errors.New("ticket_token inválido ou expirado")
)

// TicketTokenClaims define um token de escopo estrito para acompanhamento de um único chamado.
type TicketTokenClaims struct {
	TenantID uuid.UUID `json:"tenant_id"`
	TicketID uuid.UUID `json:"ticket_id"`
	Scope    string    `json:"scope"`
	jwt.RegisteredClaims
}

const ticketTokenScope = "ticket_access"

// GenerateTicketToken emite um token assinado restrito a um único (tenant_id, ticket_id).
func GenerateTicketToken(secret string, tenantID, ticketID uuid.UUID, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	now := time.Now().UTC()
	claims := TicketTokenClaims{
		TenantID: tenantID,
		TicketID: ticketID,
		Scope:    ticketTokenScope,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   ticketID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			Issuer:    "velodesk-ticket-token",
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString([]byte(secret))
	if err != nil {
		return "", fmt.Errorf("falha ao assinar ticket_token: %w", err)
	}
	return signed, nil
}

// ValidateTicketToken valida um ticket_token e assegura que ele pertence ao escopo esperado.
func ValidateTicketToken(secret, tokenStr string) (*TicketTokenClaims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &TicketTokenClaims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("algoritmo inválido: %v", t.Header["alg"])
		}
		return []byte(secret), nil
	})
	if err != nil || !token.Valid {
		return nil, ErrInvalidTicketToken
	}
	claims, ok := token.Claims.(*TicketTokenClaims)
	if !ok || claims.Scope != ticketTokenScope || claims.TenantID == uuid.Nil || claims.TicketID == uuid.Nil {
		return nil, ErrInvalidTicketToken
	}
	return claims, nil
}
