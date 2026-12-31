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
