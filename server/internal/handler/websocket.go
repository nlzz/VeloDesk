package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/gorilla/websocket"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/signaling"
)

type Handler struct {
	hub      *signaling.Hub
	cfg      *config.Config
	upgrader websocket.Upgrader
}

func NewHandler(hub *signaling.Hub, cfg *config.Config) *Handler {
	return &Handler{
		hub: hub,
		cfg: cfg,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024 * 64,
			WriteBufferSize: 1024 * 64,
			CheckOrigin: func(r *http.Request) bool {
				// Permite origens cruzadas para o Web Client PWA e ferramentas de teste
				return true
			},
		},
	}
}

// identify resolve quem está abrindo a conexão: terminal cadastrado, terminal em cadastro ou usuário.
func (h *Handler) identify(r *http.Request) (signaling.Identity, error) {
	tokenStr := r.URL.Query().Get("token")
	if tokenStr == "" {
		scheme, credential, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if scheme == "Enroll" {
			claims, err := auth.ValidateEnrollmentToken(h.cfg.JWTSecret, credential)
			return signaling.Identity{Enrollment: claims}, err
		}
		if scheme == "Bearer" {
			// JWT tem dois pontos; "<device_id>.<segredo>" tem um.
			if strings.Count(credential, ".") == 1 {
				device, err := h.hub.AuthenticateDevice(r.Context(), credential)
				return signaling.Identity{Device: device}, err
			}
			tokenStr = credential
		}
	}
	if tokenStr == "" {
		for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
			p = strings.TrimSpace(p)
			if strings.HasPrefix(p, "bearer.") || strings.HasPrefix(p, "token.") {
				tokenStr = strings.TrimPrefix(strings.TrimPrefix(p, "bearer."), "token.")
				break
			}
		}
	}
	claims, err := h.hub.AuthenticateUser(r.Context(), tokenStr)
	if err == nil && claims.MustChangePassword {
		err = errors.New("a senha provisória ainda não foi trocada")
	}
	return signaling.Identity{User: claims}, err
}

// HandleWebSocket processa o upgrade para a sinalização. Sem identidade válida não há upgrade.
func (h *Handler) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	identity, err := h.identify(r)
	if err != nil {
		log.Printf("[Signaling] Conexão recusada de %s: %v", r.RemoteAddr, err)
		http.Error(w, `{"error":true,"message":"Identidade inválida ou expirada"}`, http.StatusUnauthorized)
		return
	}

	var responseHeader http.Header
	if proto := r.Header.Get("Sec-WebSocket-Protocol"); proto != "" {
		responseHeader = http.Header{
			"Sec-WebSocket-Protocol": []string{proto},
		}
	}

	conn, err := h.upgrader.Upgrade(w, r, responseHeader)
	if err != nil {
		log.Printf("[Signaling] Falha no upgrade WebSocket: %v", err)
		return
	}

	client := signaling.NewClient(h.hub, conn, identity)
	go client.WritePump()
	client.ReadPump()
}

// HandleHealth retorna o status de integridade do servidor e contadores de conexão
func (h *Handler) HandleHealth(w http.ResponseWriter, r *http.Request) {
	stats := h.hub.GetStats()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":  "healthy",
		"service": "velodesk-signaling",
		"version": "1.0.0",
		"stats":   stats,
	})
}
