package auth

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEnrollmentTokenRoundTrip(t *testing.T) {
	want := EnrollmentClaims{TenantID: uuid.New(), ClientCompanyID: uuid.New(), ExpiresAt: time.Now().Add(time.Hour).Truncate(time.Second)}
	token := GenerateEnrollmentToken("segredo", want)

	// Vai no nome do executável: só caracteres válidos em arquivo, sem depender de maiúsculas.
	if !regexp.MustCompile(`^[a-z2-7]{84}$`).MatchString(token) {
		t.Fatalf("token não serve para nome de arquivo: %q", token)
	}
	got, err := ValidateEnrollmentToken("segredo", strings.ToUpper(token))
	if err != nil {
		t.Fatal(err)
	}
	if got.TenantID != want.TenantID || got.ClientCompanyID != want.ClientCompanyID || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Fatalf("esperava %+v, obteve %+v", want, got)
	}
}

func TestEnrollmentTokenRejected(t *testing.T) {
	valid := EnrollmentClaims{TenantID: uuid.New(), ExpiresAt: time.Now().Add(time.Hour)}
	expired := EnrollmentClaims{TenantID: uuid.New(), ExpiresAt: time.Now().Add(-time.Second)}
	good := GenerateEnrollmentToken("segredo", valid)
	tampered := "a" + good[1:]
	if tampered == good {
		tampered = "b" + good[1:]
	}
	for name, token := range map[string]string{
		"expirado":        GenerateEnrollmentToken("segredo", expired),
		"adulterado":      tampered,
		"outro segredo":   GenerateEnrollmentToken("outro", valid),
		"vazio":           "",
		"curto":           good[:20],
		"não é base32":    strings.Repeat("1", 84),
		"com sobra final": good + "aaaaaaaa",
	} {
		if _, err := ValidateEnrollmentToken("segredo", token); err == nil {
			t.Errorf("%s: token deveria ser recusado", name)
		}
	}
}
