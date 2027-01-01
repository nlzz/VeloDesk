package signaling

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

// pipeHijacker entrega ao Upgrader um cano em memória: só ele anda no relógio do synctest.
type pipeHijacker struct {
	http.ResponseWriter
	conn net.Conn
}

func (p pipeHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return p.conn, bufio.NewReadWriter(bufio.NewReader(p.conn), bufio.NewWriter(p.conn)), nil
}

// pipeTerminal registra um terminal; mudo, ele não responde aos pings do servidor.
func pipeTerminal(t *testing.T, hub *Hub, device *database.Device, mute bool) *websocket.Conn {
	t.Helper()
	near, far := net.Pipe()
	go func() {
		req, err := http.ReadRequest(bufio.NewReader(far))
		if err != nil {
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(pipeHijacker{httptest.NewRecorder(), far}, req, nil)
		if err != nil {
			return
		}
		c := NewClient(hub, conn, Identity{Device: device})
		go c.WritePump()
		c.ReadPump()
	}()
	conn, _, err := websocket.NewClient(near, &url.URL{Scheme: "ws", Host: "hub", Path: "/ws"}, nil, 1024, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if mute {
		conn.SetPingHandler(func(string) error { return nil })
	}
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	if err := conn.WriteJSON(RegisterMessage{Type: TypeRegister}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	if !online(hub, device) {
		t.Fatal("o terminal registrado não aparece ligado")
	}
	return conn
}

func online(hub *Hub, device *database.Device) bool {
	on, _ := hub.Presence(device.ID)
	return on
}

func TestSilenceForFortyFiveSecondsDropsTheTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub, device, _ := newTestHub(t, &config.Config{})
		conn := pipeTerminal(t, hub, device, true)
		defer conn.Close()

		time.Sleep(44 * time.Second)
		synctest.Wait()
		if !online(hub, device) {
			t.Error("caiu antes dos 45 segundos")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if online(hub, device) {
			t.Error("45 segundos de silêncio e continua ligado")
		}
	})
}

func TestAnyMessageKeepsTheTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub, device, _ := newTestHub(t, &config.Config{})
		conn := pipeTerminal(t, hub, device, true)
		defer conn.Close()

		time.Sleep(40 * time.Second)
		if err := conn.WriteJSON(HeartbeatMessage{Type: TypePing}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(40 * time.Second)
		synctest.Wait()
		if !online(hub, device) {
			t.Error("falou aos 40 segundos e foi derrubado antes dos 85")
		}
	})
}

func TestLastContactIsSavedWhileConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub, device, _ := newTestHub(t, &config.Config{})
		conn := pipeTerminal(t, hub, device, false)
		defer conn.Close()

		time.Sleep(11 * time.Minute)
		synctest.Wait()
		stored, err := hub.store.GetDeviceByIDGlobal(context.Background(), device.ID)
		if err != nil {
			t.Fatal(err)
		}
		if old := time.Since(stored.LastSeen); old > 5*time.Minute+15*time.Second {
			t.Errorf("conectado há 11 minutos, e o último contato gravado tem %v", old)
		}
	})
}
