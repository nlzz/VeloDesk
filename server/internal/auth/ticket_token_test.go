package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTicketTokenGenerateAndValidate(t *testing.T) {
	secret := "test-ticket-secret-32-bytes-long!"
	tenantID := uuid.New()
	ticketID := uuid.New()

	tok, err := GenerateTicketToken(secret, tenantID, ticketID, time.Hour)
	if err != nil {
		t.Fatalf("GenerateTicketToken: %v", err)
	}

	claims, err := ValidateTicketToken(secret, tok)
	if err != nil {
		t.Fatalf("ValidateTicketToken: %v", err)
	}
	if claims.TenantID != tenantID || claims.TicketID != ticketID {
		t.Fatalf("Claims incorretas: %+v", claims)
	}

	if _, err := ValidateTicketToken("wrong-secret", tok); err != ErrInvalidTicketToken {
		t.Fatalf("Esperava ErrInvalidTicketToken com segredo errado, obteve %v", err)
	}

	// Token de sessão normal (JWTClaims) não deve passar como ticket_token
	userTok, _ := GenerateToken(secret, tenantID, uuid.New(), "User", "u@test.com", "SUPPORT_AGENT", time.Hour)
	if _, err := ValidateTicketToken(secret, userTok); err != ErrInvalidTicketToken {
		t.Fatalf("Esperava ErrInvalidTicketToken para JWT de usuário, obteve %v", err)
	}
}
