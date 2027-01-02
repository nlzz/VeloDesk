// assinar-agente prepara a publicação de uma versão do agente: cria a chave, uma vez, e assina cada executável.
// Roda no computador do dono. A chave particular nunca vai para o servidor nem para o repositório.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"velodesk-server/internal/signaling"
)

var versionFormat = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func main() {
	log.SetFlags(0)
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	create := flag.Bool("criar-chave", false, "cria a chave e mostra a parte pública, que vai no código do agente")
	key := flag.String("chave", filepath.Join(home, ".velodesk", "agente.key"), "arquivo da chave particular")
	only := flag.String("so", "", "IDs que recebem a versão de teste, separados por vírgula")
	flag.Parse()

	if *create {
		public, err := createKey(*key)
		if err != nil {
			log.Fatalf("Chave não criada: %v", err)
		}
		fmt.Printf("Chave criada em %s\nGuarde uma cópia fora deste computador: sem ela, não há mais atualização automática.\nChave pública: %s\n", *key, public)
		return
	}
	if flag.NArg() != 1 {
		log.Fatal("Uso: assinar-agente [-so ID,ID] velodesk-agent.exe  |  assinar-agente -criar-chave")
	}
	var ids []string
	if *only != "" {
		ids = strings.Split(*only, ",")
	}
	if err := sign(flag.Arg(0), *key, ids); err != nil {
		log.Fatalf("Não assinado: %v", err)
	}
}

// createKey grava uma chave nova e devolve a parte pública. Nunca substitui uma existente:
// os computadores só aceitam a chave que já conhecem.
func createKey(path string) (string, error) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = file.WriteString(hex.EncodeToString(private.Seed()) + "\n")
	return hex.EncodeToString(public), errors.Join(err, file.Close())
}

// sign grava o velodesk-agent.json ao lado do executável.
func sign(exe, keyPath string, only []string) error {
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return fmt.Errorf("%s não é uma chave", keyPath)
	}

	// A versão vem do próprio executável: um número digitado errado faria os computadores se atualizarem sem parar.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, exe, "--version").Output()
	if err != nil {
		return fmt.Errorf("o executável não disse a versão; é anterior à 1.1.0? (%w)", err)
	}
	version := strings.TrimSpace(string(out))
	if !versionFormat.MatchString(version) {
		return fmt.Errorf("versão inesperada: %q", version)
	}

	program, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	private := ed25519.NewKeyFromSeed(seed)
	public := fmt.Sprintf("%x", private.Public())
	if !bytes.Contains(program, []byte(public)) {
		return fmt.Errorf("o executável não conhece esta chave e nunca mais se atualizaria; compile com VELODESK_UPDATE_KEY=%s", public)
	}
	sum := sha256.Sum256(program)
	release := signaling.Release{Version: version, SHA256: hex.EncodeToString(sum[:]), Only: only}
	release.Signature = hex.EncodeToString(ed25519.Sign(private, release.SignedText()))
	manifest, err := json.MarshalIndent(release, "", "  ")
	if err != nil {
		return err
	}
	path := signaling.ManifestPath(exe)
	if err := os.WriteFile(path, manifest, 0o644); err != nil {
		return err
	}
	fmt.Printf("Versão %s assinada\nSHA-256: %s\nChave pública: %s\nPublicação: %s\n", version, release.SHA256, public, path)
	return nil
}
