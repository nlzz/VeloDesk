package config

import (
	"os"
	"strconv"
	"time"
)

// publishedSecrets já foram valores padrão deste repositório, que é público: nunca podem valer.
var publishedSecrets = map[string]bool{
	"velodesk_super_secret_turn_key_change_in_production": true,
	"velodesk_enterprise_jwt_super_secret_key_32_bytes":   true,
	"velodesk_forensic_audit_hmac_master_secret_2026":     true,
	"VeloDeskAdmin2026!": true,
}

// IsUsableSecret rejeita segredos ausentes ou já publicados.
func IsUsableSecret(v string) bool {
	return v != "" && !publishedSecrets[v]
}

// Config armazena as configurações de ambiente do VeloDesk Server
type Config struct {
	Port                 string
	TurnSecret           string
	TurnRealm            string
	StunURL              string
	TurnURL              string
	TurnTTL              time.Duration
	AgentBinary          string // executável do agente servido em /download
	StaticDir            string
	AllowedOrigins       []string
	DatabaseURL          string
	JWTSecret            string
	AuditMasterKey       string
	AdminInitialPassword string
}

// LoadConfig carrega as configurações das variáveis de ambiente. Segredos não têm valor padrão.
func LoadConfig() *Config {
	port := getEnv("PORT", "8080")
	turnSecret := getEnv("TURN_SECRET", "")
	turnRealm := getEnv("TURN_REALM", "turn.velodesk.local")
	stunURL := getEnv("STUN_URL", "stun:turn.velodesk.local:3478")
	turnURL := getEnv("TURN_URL", "turn:turn.velodesk.local:3478")
	staticDir := getEnv("STATIC_DIR", "./web")
	databaseURL := getEnv("DATABASE_URL", "")
	agentBinary := getEnv("AGENT_BINARY", "./agent/velodesk-agent.exe")
	jwtSecret := getEnv("JWT_SECRET", "")
	auditMasterKey := getEnv("AUDIT_MASTER_KEY", "")

	ttlSecsStr := getEnv("TURN_TTL_SECONDS", "86400")
	ttlSecs, err := strconv.Atoi(ttlSecsStr)
	if err != nil || ttlSecs <= 0 {
		ttlSecs = 86400
	}

	return &Config{
		Port:                 port,
		TurnSecret:           turnSecret,
		TurnRealm:            turnRealm,
		StunURL:              stunURL,
		TurnURL:              turnURL,
		TurnTTL:              time.Duration(ttlSecs) * time.Second,
		AgentBinary:          agentBinary,
		StaticDir:            staticDir,
		AllowedOrigins:       []string{"*"},
		DatabaseURL:          databaseURL,
		JWTSecret:            jwtSecret,
		AuditMasterKey:       auditMasterKey,
		AdminInitialPassword: getEnv("ADMIN_INITIAL_PASSWORD", ""),
	}
}

// UnusableSecrets lista as variáveis de segredo ausentes ou com valor já publicado.
func (c *Config) UnusableSecrets() []string {
	var names []string
	for _, s := range [][2]string{
		{"JWT_SECRET", c.JWTSecret},
		{"AUDIT_MASTER_KEY", c.AuditMasterKey},
		{"TURN_SECRET", c.TurnSecret},
	} {
		if !IsUsableSecret(s[1]) {
			names = append(names, s[0])
		}
	}
	return names
}

func getEnv(key, defaultValue string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultValue
}
