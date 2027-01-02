package signaling

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/gorilla/websocket"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

// connect abre uma conexão do terminal como o servidor a vê: com uma leitura nova do cadastro.
func connect(t *testing.T, hub *Hub, device *database.Device, version string) *websocket.Conn {
	t.Helper()
	own, err := hub.store.GetDeviceByIDGlobal(context.Background(), device.ID)
	if err != nil {
		t.Fatal(err)
	}
	conn := pipeTerminal(t, hub, own, false)
	if err := conn.WriteJSON(RegisterMessage{Type: TypeRegister, Version: version}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	return conn
}

func sayGoodbye(t *testing.T, conn *websocket.Conn, reason string) {
	t.Helper()
	if err := conn.WriteJSON(GoodbyeMessage{Type: TypeGoodbye, Reason: reason}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

// stored exige o que o painel vai ler do cadastro.
func stored(t *testing.T, hub *Hub, device *database.Device, when, version, goodbye string) {
	t.Helper()
	list, err := hub.store.ListDevices(context.Background(), device.TenantID)
	if err != nil || len(list) != 1 {
		t.Fatalf("%s: %+v (%v)", when, list, err)
	}
	if list[0].AgentVersion != version || list[0].Goodbye != goodbye {
		t.Errorf("%s: versão %q e despedida %q; esperava %q e %q", when, list[0].AgentVersion, list[0].Goodbye, version, goodbye)
	}
}

func TestGoodbyeIsRememberedUntilTheTerminalReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub, device, _ := newTestHub(t, &config.Config{})
		conn := connect(t, hub, device, "1.1.0")
		stored(t, hub, device, "ligado", "1.1.0", "")

		sayGoodbye(t, conn, "suspend")
		if online(hub, device) {
			t.Error("despediu-se e continua ligado")
		}
		stored(t, hub, device, "suspenso", "1.1.0", "suspend")

		conn = connect(t, hub, device, "1.1.0")
		stored(t, hub, device, "voltou", "1.1.0", "")
		conn.Close()
		synctest.Wait()
		stored(t, hub, device, "sumiu sem avisar", "1.1.0", "")

		conn = connect(t, hub, device, "1.1.0")
		sayGoodbye(t, conn, "<b>explodiu</b>")
		stored(t, hub, device, "motivo inventado", "1.1.0", "")

		connect(t, hub, device, "1.1.0<b>").Close()
		synctest.Wait()
		stored(t, hub, device, "versão inventada", "", "")
	})
}

func TestOnlyTheCurrentConnectionSaysGoodbye(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub, device, _ := newTestHub(t, &config.Config{})
		old := connect(t, hub, device, "1.1.0")
		current := connect(t, hub, device, "1.1.1")
		defer current.Close()

		sayGoodbye(t, old, "closed")
		if !online(hub, device) {
			t.Error("a despedida da conexão antiga derrubou a nova")
		}
		old.Close()
		synctest.Wait()
		stored(t, hub, device, "a versão antiga saiu", "1.1.1", "")
	})
}

func TestTheVersionShownIsOnlyNumbers(t *testing.T) {
	for sent, want := range map[string]string{
		"1.1.0": "1.1.0", "": "", "1.1.0<b>": "", "v1": "", "1.1.0\n": "",
		"1.00000000000000000000000000000000": "",
	} {
		if got := cleanVersion(sent); got != want {
			t.Errorf("%q virou %q; esperava %q", sent, got, want)
		}
	}
}

// Sem cadastro de terminal por trás, a despedida derrubaria o servidor inteiro.
func TestOnlyATerminalSaysGoodbye(t *testing.T) {
	st := newSessionTest(t)
	for _, c := range []*Client{st.client(Identity{User: st.admin}), st.client(Identity{})} {
		st.send(c, GoodbyeMessage{Type: TypeGoodbye, Reason: "suspend"})
	}
	if !online(st.hub, st.device) {
		t.Error("a despedida de outro derrubou o computador")
	}
}
