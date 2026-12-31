package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrInvalidEnrollmentToken cobre token adulterado, malformado ou expirado.
var ErrInvalidEnrollmentToken = errors.New("link de cadastro inválido ou expirado")

// EnrollmentClaims diz a quem pertencerá o terminal que apresentar o token.
type EnrollmentClaims struct {
	TenantID        uuid.UUID
	ClientCompanyID uuid.UUID // uuid.Nil = terminal corporativo do próprio tenant
	ExpiresAt       time.Time
}

const (
	enrollmentPayloadSize = 16 + 16 + 4
	enrollmentMACSize     = 16
)

var enrollmentEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateEnrollmentToken assina o token de cadastro. É curto e sem distinção de maiúsculas
// porque viaja no nome do executável, onde um JWT não caberia.
//
// shortcut: sem tabela não há como revogar um link antes de expirar (suspender a empresa-cliente
// o bloqueia); criar enrollment_tokens se for preciso revogar links um a um.
func GenerateEnrollmentToken(secret string, claims EnrollmentClaims) string {
	payload := make([]byte, 0, enrollmentPayloadSize+enrollmentMACSize)
	payload = append(payload, claims.TenantID[:]...)
	payload = append(payload, claims.ClientCompanyID[:]...)
	payload = binary.BigEndian.AppendUint32(payload, uint32(claims.ExpiresAt.Unix()))
	return strings.ToLower(enrollmentEncoding.EncodeToString(append(payload, enrollmentMAC(secret, payload)...)))
}

// ValidateEnrollmentToken confere assinatura e validade do token de cadastro.
func ValidateEnrollmentToken(secret, token string) (*EnrollmentClaims, error) {
	raw, err := enrollmentEncoding.DecodeString(strings.ToUpper(token))
	if err != nil || len(raw) != enrollmentPayloadSize+enrollmentMACSize {
		return nil, ErrInvalidEnrollmentToken
	}
	payload, mac := raw[:enrollmentPayloadSize], raw[enrollmentPayloadSize:]
	if !hmac.Equal(mac, enrollmentMAC(secret, payload)) {
		return nil, ErrInvalidEnrollmentToken
	}
	claims := &EnrollmentClaims{ExpiresAt: time.Unix(int64(binary.BigEndian.Uint32(payload[32:])), 0)}
	copy(claims.TenantID[:], payload[:16])
	copy(claims.ClientCompanyID[:], payload[16:32])
	if time.Now().After(claims.ExpiresAt) {
		return nil, ErrInvalidEnrollmentToken
	}
	return claims, nil
}

func enrollmentMAC(secret string, payload []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	// O prefixo impede que um token de cadastro valha como JWT, assinado com o mesmo segredo.
	mac.Write([]byte("velodesk-enroll:"))
	mac.Write(payload)
	return mac.Sum(nil)[:enrollmentMACSize]
}
