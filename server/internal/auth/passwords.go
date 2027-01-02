package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// Argon2Params define as configurações criptográficas do Argon2id.
type Argon2Params struct {
	Memory      uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultArgon2Params: mínimo recomendado pela OWASP (m=19 MiB, t=2, p=1). Memória baixa e p=1
// evitam que logins simultâneos esgotem a RAM da VPS (antes eram 64 MB e p=4: ~40 logins = >2,5 GB).
var DefaultArgon2Params = &Argon2Params{
	Memory:      19 * 1024, // 19 MiB
	Iterations:  2,
	Parallelism: 1,
	SaltLength:  16,
	KeyLength:   32,
}

// hashSlots limita quantos cálculos Argon2id rodam ao mesmo tempo, em todo o servidor. Sem isso,
// uma rajada de logins de IPs diferentes (o limite por IP não basta) derrubaria a VPS por OOM.
// No pior caso, 8 verificações de hashes antigos (64 MiB, ainda na base até haver rehash no login)
// ≈ 512 MiB — bem abaixo dos 4 GB; hashes novos usam 19 MiB. Quem passar disso espera a vez.
var hashSlots = make(chan struct{}, 8)

func idKey(password, salt []byte, p *Argon2Params) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey(password, salt, p.Iterations, p.Memory, p.Parallelism, p.KeyLength)
}

var (
	ErrInvalidHash         = errors.New("formato de hash argon2id inválido")
	ErrIncompatibleVersion = errors.New("versão incompatível do argon2")
)

// HashPassword gera um hash seguro utilizando o algoritmo Argon2id.
func HashPassword(password string, params *Argon2Params) (string, error) {
	if params == nil {
		params = DefaultArgon2Params
	}

	salt := make([]byte, params.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("falha ao gerar salt criptográfico: %w", err)
	}

	hash := idKey([]byte(password), salt, params)

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)

	encoded := fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		params.Memory,
		params.Iterations,
		params.Parallelism,
		b64Salt,
		b64Hash,
	)

	return encoded, nil
}

// VerifyPassword verifica se a senha fornecida corresponde ao hash Argon2id salvo.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 {
		return false, ErrInvalidHash
	}

	if parts[1] != "argon2id" {
		return false, ErrInvalidHash
	}

	var version int
	_, err := fmt.Sscanf(parts[2], "v=%d", &version)
	if err != nil || version != argon2.Version {
		return false, ErrIncompatibleVersion
	}

	params := &Argon2Params{}
	_, err = fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &params.Memory, &params.Iterations, &params.Parallelism)
	if err != nil {
		return false, ErrInvalidHash
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, ErrInvalidHash
	}
	params.SaltLength = uint32(len(salt))

	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, ErrInvalidHash
	}
	params.KeyLength = uint32(len(expectedHash))

	calculatedHash := idKey([]byte(password), salt, params)

	if subtle.ConstantTimeCompare(calculatedHash, expectedHash) == 1 {
		return true, nil
	}

	return false, nil
}

const provisionalLifetime = 72 * time.Hour

// NewProvisionalPassword gera uma senha de 80 bits no formato ABCD-EFGH-IJKL-MNOP; os hífens fazem parte dela.
func NewProvisionalPassword() (password, hash string, until time.Time, err error) {
	letters := rand.Text()
	password = letters[:4] + "-" + letters[4:8] + "-" + letters[8:12] + "-" + letters[12:16]
	hash, err = HashPassword(password, DefaultArgon2Params)
	return password, hash, time.Now().UTC().Add(provisionalLifetime), err
}
