package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"velodesk-server/internal/signaling"
)

// O próprio teste faz o papel do agente: aberto com esta variável, só escreve a versão.
func TestMain(m *testing.M) {
	if version := os.Getenv("VERSAO_DE_TESTE"); version != "" {
		fmt.Println(version)
		return
	}
	os.Exit(m.Run())
}

func fakeAgent(t *testing.T, version string) string {
	t.Helper()
	program, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "velodesk-agent.exe")
	if err := os.WriteFile(path, program, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VERSAO_DE_TESTE", version)
	return path
}

func TestTheSignatureCoversWhatTheAgentWillRun(t *testing.T) {
	key := filepath.Join(t.TempDir(), "nova", "agente.key")
	public, err := createKey(key)
	if err != nil {
		t.Fatal(err)
	}
	exe := fakeAgent(t, "1.1.1")
	if err := sign(exe, key, []string{"111-222-333"}); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "velodesk-agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	var release signaling.Release
	if err := json.Unmarshal(raw, &release); err != nil {
		t.Fatal(err)
	}
	program, _ := os.ReadFile(exe)
	sum := sha256.Sum256(program)
	if release.Version != "1.1.1" || release.SHA256 != hex.EncodeToString(sum[:]) || len(release.Only) != 1 {
		t.Fatalf("publicação errada: %+v", release)
	}
	publicKey, _ := hex.DecodeString(public)
	signature, _ := hex.DecodeString(release.Signature)
	signed := "velodesk-agent\n1.1.1\n" + release.SHA256 // o texto que o agente refaz
	if !ed25519.Verify(publicKey, []byte(signed), signature) {
		t.Error("o agente recusaria esta assinatura")
	}
	if secret, _ := os.ReadFile(key); strings.Contains(string(raw), strings.TrimSpace(string(secret))) {
		t.Error("a chave particular foi parar na publicação")
	}
}

func TestAnExistingKeyIsNeverReplaced(t *testing.T) {
	key := filepath.Join(t.TempDir(), "agente.key")
	if _, err := createKey(key); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(key)
	if _, err := createKey(key); err == nil {
		t.Error("criou outra chave por cima")
	}
	if after, _ := os.ReadFile(key); string(after) != string(before) {
		t.Error("a chave mudou: os computadores não aceitariam mais nada")
	}
}

func TestOnlyARealVersionIsSigned(t *testing.T) {
	key := filepath.Join(t.TempDir(), "agente.key")
	if _, err := createKey(key); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"1.1", "1.1.1-beta", "VeloDesk 1.1.1"} {
		exe := fakeAgent(t, version)
		if err := sign(exe, key, nil); err == nil {
			t.Errorf("assinou a versão %q", version)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "velodesk-agent.json")); err == nil {
			t.Errorf("deixou uma publicação para a versão %q", version)
		}
	}
}
