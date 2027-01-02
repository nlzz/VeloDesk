package signaling

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

// watcher abre um painel que acompanha e descarta o primeiro aviso, que só manda buscar a lista.
func (st *sessionTest) watcher(user *auth.JWTClaims, company string) *Client {
	st.Helper()
	time.Sleep(time.Second) // o aviso do registro do terminal não é o deste painel
	synctest.Wait()
	panel := st.client(Identity{User: user})
	st.send(panel, WatchMessage{Type: TypeWatch, TenantID: company})
	st.notices(panel, "ao abrir o painel", 1)
	return panel
}

// notices confere quantos avisos chegaram depois de um segundo, e que nenhum diz o que mudou.
func (st *sessionTest) notices(panel *Client, when string, want int) {
	st.Helper()
	time.Sleep(time.Second)
	synctest.Wait()
	got := 0
	for len(panel.Send) > 0 {
		if raw := string(<-panel.Send); raw != `{"type":"changed"}` {
			st.Fatalf("%s: o aviso diz mais do que devia: %s", when, raw)
		}
		got++
	}
	if got != want {
		st.Errorf("%s: esperava %d aviso(s), chegaram %d", when, want, got)
	}
}

func TestPanelsLearnOnlyThatSomethingChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newSessionTest(t)
		panel := st.watcher(st.admin, "")
		st.notices(panel, "nada mudou", 0)

		viewer, inc := st.request()
		st.notices(panel, "pedido ainda sem resposta", 0)
		st.send(st.agent, ConsentMessage{Type: TypeConsentDenied, SessionID: inc.SessionID, Reason: "closed"})
		st.notices(panel, "pedido recusado", 0)

		viewer, inc = st.request()
		st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
		st.notices(panel, "começo do atendimento", 1)
		st.send(viewer, DisconnectMessage{Type: TypeDisconnect, SessionID: inc.SessionID})
		st.notices(panel, "fim do atendimento", 1)
		next[DisconnectMessage](st, st.agent)

		viewer, inc = st.request()
		st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
		st.notices(panel, "outro atendimento", 1)
		st.hub.UnregisterClient(viewer)
		st.notices(panel, "queda do técnico", 1)

		st.send(st.agent, SupportRequestMessage{Type: TypeSupportRequest, Description: "A impressora parou"})
		st.notices(panel, "chamado novo", 1)
		st.hub.UnregisterClient(st.agent)
		st.notices(panel, "queda do computador", 1)
		for range 10 {
			again := st.client(Identity{Device: st.device})
			st.send(again, RegisterMessage{Type: TypeRegister})
			st.hub.UnregisterClient(again)
		}
		st.notices(panel, "vinte mudanças no mesmo segundo", 1)

		st.hub.UnregisterClient(panel)
		st.send(st.client(Identity{Device: st.device}), RegisterMessage{Type: TypeRegister})
		st.notices(panel, "painel que já fechou", 0)
	})
}

func TestTheNoticeStaysInTheCompany(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newSessionTest(t)
		alfa := st.device.TenantID.String()
		beta := st.watcher(&auth.JWTClaims{TenantID: uuid.New(), UserID: uuid.New(), Role: database.RoleCompanyAdmin}, alfa)
		master := &auth.JWTClaims{UserID: uuid.New(), Role: database.RolePlatformProvider}
		inAlfa, inBeta, nowhere := st.watcher(master, alfa), st.watcher(master, uuid.NewString()), st.watcher(master, "global")
		terminal := st.client(Identity{Device: st.device})
		st.send(terminal, MessageEnvelope{Type: TypeWatch})

		st.hub.UnregisterClient(st.agent)
		st.notices(beta, "gerente de outra empresa", 0)
		st.notices(inAlfa, "master nesta empresa", 1)
		st.notices(inBeta, "master em outra empresa", 0)
		st.notices(nowhere, "master sem empresa escolhida", 0)
		st.nothingFor(terminal, "um terminal acompanhou a lista")
	})
}

func TestOnlyTheCurrentConnectionCounts(t *testing.T) {
	st := newSessionTest(t)
	check := func(when string, online bool, by string) {
		t.Helper()
		if gotOnline, gotBy := st.hub.Presence(st.device.ID); gotOnline != online || gotBy != by {
			t.Errorf("%s: ligado=%v com %q; esperava %v com %q", when, gotOnline, gotBy, online, by)
		}
	}
	check("parado", true, "")
	_, inc := st.request()
	check("pedido sem resposta", true, "")
	st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
	check("em atendimento", true, "Ana")

	again := st.client(Identity{Device: st.device})
	st.send(again, RegisterMessage{Type: TypeRegister})
	check("reconectou com a conexão velha aberta", true, "")
	st.hub.UnregisterClient(st.agent)
	check("a conexão velha caiu", true, "")
	st.hub.UnregisterClient(again)
	check("caiu de vez", false, "")
	if list, _ := st.hub.store.ListDevices(context.Background(), st.device.TenantID); len(list) != 1 {
		t.Fatalf("a queda mexeu no cadastro: %+v", list)
	}
}
