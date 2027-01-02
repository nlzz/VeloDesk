package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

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
			if err != nil {
				err = fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
			}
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
		err = fmt.Errorf("%w: a senha provisória ainda não foi trocada", auth.ErrInvalidToken)
	}
	return signaling.Identity{User: claims, IP: auth.ClientIP(r)}, err
}

// refuse responde 401 só a quem não tem identidade válida: com ele, o terminal se dá por descadastrado,
// e uma pane do servidor não pode dizer isso.
func refuse(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("[Signaling] Conexão recusada de %s: %v", r.RemoteAddr, err)
	if errors.Is(err, auth.ErrInvalidToken) {
		http.Error(w, `{"error":true,"message":"Identidade inválida ou expirada"}`, http.StatusUnauthorized)
		return
	}
	http.Error(w, `{"error":true,"message":"Servidor indisponível. Tente de novo."}`, http.StatusServiceUnavailable)
}

// HandleWebSocket processa o upgrade para a sinalização. Sem identidade válida não há upgrade.
func (h *Handler) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	identity, err := h.identify(r)
	if err != nil {
		refuse(w, r, err)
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

// updateSlots limita quantas entregas de atualização rodam ao mesmo tempo. Ao publicar uma versão,
// centenas de terminais pedem o executável (~20 MB) quase juntos; sem teto isso esgota banda e
// conexões da VPS. Quem não pega vaga recebe 503 e tenta de novo (o agente reobre em minutos).
var updateSlots = make(chan struct{}, 6)

// HandleAgentUpdate entrega a um terminal cadastrado o executável publicado para ele, em blocos.
func (h *Handler) HandleAgentUpdate(w http.ResponseWriter, r *http.Request) {
	identity, err := h.identify(r)
	if err == nil && identity.Device == nil {
		err = fmt.Errorf("%w: só um terminal cadastrado baixa a atualização", auth.ErrInvalidToken)
	}
	if err != nil {
		refuse(w, r, err)
		return
	}
	release, path := h.hub.ReleaseFor(identity.Device.AgentID)
	if release == nil {
		http.Error(w, `{"error":true,"message":"Nenhuma versão publicada"}`, http.StatusNotFound)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		refuse(w, r, err)
		return
	}
	defer file.Close()
	select {
	case updateSlots <- struct{}{}:
		defer func() { <-updateSlots }()
	default:
		http.Error(w, `{"error":true,"message":"Muitas atualizações ao mesmo tempo. Tente de novo em instantes."}`, http.StatusServiceUnavailable)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[Update] Falha no upgrade WebSocket: %v", err)
		return
	}
	defer conn.Close()

	block := make([]byte, 64*1024)
	for {
		n, err := file.Read(block)
		if err != nil && err != io.EOF {
			log.Printf("[Update] Falha ao ler a versão %s: %v", release.Version, err)
			return // sem o fechamento normal, o agente descarta o que recebeu
		}
		_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if n == 0 {
			_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			log.Printf("[Update] Versão %s entregue ao terminal %s", release.Version, identity.Device.AgentID)
			return
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, block[:n]); err != nil {
			log.Printf("[Update] Entrega ao terminal %s interrompida: %v", identity.Device.AgentID, err)
			return
		}
	}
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
