package auth

import (
	"strings"
	"testing"
	"time"
)

func TestArgon2PasswordHashing(t *testing.T) {
	password := "SenhaSuperSegura@2026!"

	// Usa parâmetros leves para acelerar execução de testes unitários
	testParams := &Argon2Params{
		Memory:      16 * 1024,
		Iterations:  1,
		Parallelism: 2,
		SaltLength:  16,
		KeyLength:   32,
	}

	hash, err := HashPassword(password, testParams)
	if err != nil {
		t.Fatalf("Erro ao gerar hash da senha: %v", err)
	}

	if len(hash) == 0 {
		t.Fatal("Hash gerado está vazio")
	}

	// Validação com a senha correta
	match, err := VerifyPassword(password, hash)
	if err != nil {
		t.Fatalf("Erro inesperado na verificação da senha: %v", err)
	}
	if !match {
		t.Fatal("Senha correta falhou na verificação")
	}

	// Validação com senha incorreta
	wrongMatch, err := VerifyPassword("SenhaIncorreta", hash)
	if err != nil {
		t.Fatalf("Erro inesperado na verificação: %v", err)
	}
	if wrongMatch {
		t.Fatal("Senha incorreta foi validada como verdadeira")
	}
}

func TestProvisionalPasswordFormat(t *testing.T) {
	password, hash, until, err := NewProvisionalPassword()
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(password, "-")
	if len(password) != 19 || len(blocks) != 4 || strings.ToUpper(password) != password {
		t.Errorf("formato inesperado da provisória")
	}
	if ok, err := VerifyPassword(password, hash); !ok || err != nil {
		t.Errorf("o hash não confere: %v", err)
	}
	if left := time.Until(until); left < 71*time.Hour || left > 72*time.Hour {
		t.Errorf("validade: %v", left)
	}
}

func TestHashPasswordUsesOwaspParams(t *testing.T) {
	hash, err := HashPassword("frase de teste", nil)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !strings.Contains(hash, "m=19456,t=2,p=1") {
		t.Fatalf("esperava os parâmetros OWASP (m=19 MiB, t=2, p=1) no hash, obtive %q", hash)
	}
	ok, err := VerifyPassword("frase de teste", hash)
	if err != nil || !ok {
		t.Fatalf("a senha certa devia verificar: ok=%v err=%v", ok, err)
	}
	if bad, _ := VerifyPassword("outra frase", hash); bad {
		t.Fatal("a senha errada não devia verificar")
	}
}

// Hashes gravados com os parâmetros antigos (64 MiB, p=4) continuam válidos, porque VerifyPassword
// lê os parâmetros de dentro do próprio hash. Sem isso, baixar a memória expulsaria todo mundo.
func TestVerifyPasswordAcceptsLegacyParams(t *testing.T) {
	legacy := &Argon2Params{Memory: 64 * 1024, Iterations: 1, Parallelism: 4, SaltLength: 16, KeyLength: 32}
	hash, err := HashPassword("antiga", legacy)
	if err != nil {
		t.Fatalf("hash legado: %v", err)
	}
	if !strings.Contains(hash, "m=65536,t=1,p=4") {
		t.Fatalf("hash legado inesperado: %q", hash)
	}
	ok, err := VerifyPassword("antiga", hash)
	if err != nil || !ok {
		t.Fatalf("hash legado devia verificar: ok=%v err=%v", ok, err)
	}
}
