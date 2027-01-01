package signaling

import (
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 45 * time.Second // silêncio que derruba a conexão
	pingPeriod     = 15 * time.Second
	touchEvery     = 5 * time.Minute // de quanto em quanto tempo o último contato vai para o banco
	maxMessageSize = 512 * 1024      // 512 KB (amplo para grandes SDPs)
)

type ClientRole string

const (
	RoleUnknown ClientRole = "unknown"
	RoleAgent   ClientRole = "agent"
	RoleViewer  ClientRole = "viewer"
)

// Client representa uma conexão WebSocket ativa (Host ou Viewer)
type Client struct {
	Identity
	Hub     *Hub
	Conn    *websocket.Conn
	Send    chan []byte
	ID      string
	Role    ClientRole
	Version string
	mu      sync.RWMutex
	closed  bool
}

func NewClient(hub *Hub, conn *websocket.Conn, identity Identity) *Client {
	return &Client{
		Identity: identity,
		Hub:      hub,
		Conn:     conn,
		Send:     make(chan []byte, 256),
		Role:     RoleUnknown,
		closed:   false,
	}
}

// ReadPump bombeia mensagens do WebSocket para o Hub
func (c *Client) ReadPump() {
	defer func() {
		c.Hub.UnregisterClient(c)
		c.Close()
	}()

	touched := time.Now()
	alive := func() {
		c.Conn.SetReadDeadline(time.Now().Add(pongWait))
		if c.Role == RoleAgent && time.Since(touched) >= touchEvery {
			touched = time.Now()
			c.Hub.touch(c)
		}
	}
	alive()
	c.Conn.SetReadLimit(maxMessageSize)
	c.Conn.SetPongHandler(func(string) error {
		alive()
		return nil
	})

	for {
		_, message, err := c.Conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("[Signaling] Erro de leitura WebSocket (%s): %v", c.ID, err)
			}
			break
		}

		alive()
		c.Hub.HandleMessage(c, message)
	}
}

// WritePump bombeia mensagens do canal Send para o WebSocket
func (c *Client) WritePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.Close()
	}()

	for {
		select {
		case message, ok := <-c.Send:
			c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				// Canal fechado pelo Hub
				c.Conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			// Um JSON por frame: viewer e agent fazem parse do frame inteiro.
			if err := c.Conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}

		case <-ticker.C:
			c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// SendJSON serializa e enfileira uma mensagem JSON
func (c *Client) SendJSON(v interface{}) error {
	data, err := jsonMarshal(v)
	if err != nil {
		return err
	}
	c.enqueue(data)
	return nil
}

// enqueue nunca bloqueia: um cliente que não drena o buffer é desconectado.
func (c *Client) enqueue(data []byte) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.closed {
		return
	}
	select {
	case c.Send <- data:
	default:
		log.Printf("[Signaling] Buffer de envio cheio para cliente %s. Desconectando.", c.ID)
		go c.Close()
	}
}

// Close fecha o canal de envio com segurança concorrente
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.closed {
		c.closed = true
		close(c.Send)
		c.Conn.Close()
	}
}
