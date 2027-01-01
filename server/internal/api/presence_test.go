package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

type deviceRow struct {
	AgentID          string `json:"agent_id"`
	Status           string `json:"status"`
	AttendedBy       string `json:"attended_by"`
	CompanyName      string `json:"company_name"`
	SecondsSinceSeen int64  `json:"seconds_since_seen"`
}

func (tt *teamTest) devices(token string) map[string]deviceRow {
	tt.Helper()
	var list []deviceRow
	if err := json.Unmarshal(call(tt.mux, http.MethodGet, "/api/v1/devices", token, nil).Body.Bytes(), &list); err != nil {
		tt.Fatal(err)
	}
	byID := map[string]deviceRow{}
	for _, d := range list {
		byID[d.AgentID] = d
	}
	return byID
}

// watch abre o /ws como painel que acompanha; a leitura espera até 5 s por aviso.
func (tt *teamTest) watch(token string) *websocket.Conn {
	tt.Helper()
	claims, err := tt.hub.AuthenticateUser(context.Background(), token)
	if err != nil {
		tt.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		c := signaling.NewClient(tt.hub, conn, signaling.Identity{User: claims})
		go c.WritePump()
		c.ReadPump()
	}))
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		tt.Fatal(err)
	}
	tt.Cleanup(func() { conn.Close(); server.Close() })
	if err := conn.WriteJSON(signaling.MessageEnvelope{Type: signaling.TypeWatch}); err != nil {
		tt.Fatal(err)
	}
	tt.notice(conn, "ao abrir o painel")
	return conn
}

func (tt *teamTest) notice(conn *websocket.Conn, when string) {
	tt.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, raw, err := conn.ReadMessage(); err != nil || strings.TrimSpace(string(raw)) != `{"type":"changed"}` {
		tt.Fatalf("%s: esperava só o aviso de mudança, veio %q (%v)", when, raw, err)
	}
}

func TestTheListSaysWhoIsAttending(t *testing.T) {
	tt := newTeamTest(t)
	ctx := context.Background()
	id, technician := tt.create("Carlos", database.RoleSupportAgent)
	otherID, other := tt.create("Rita", database.RoleSupportAgent)
	clinic, bakery := tt.company("Clínica Vida"), tt.company("Padaria Sol")
	for user, company := range map[uuid.UUID]uuid.UUID{id: clinic.ID, otherID: bakery.ID} {
		if err := tt.store.AssignPortfolio(ctx, &database.PortfolioAssignment{TenantID: tt.tenant.ID, UserID: user, ClientCompanyID: company}); err != nil {
			t.Fatal(err)
		}
	}
	attended := newDevice(t, tt.store, tt.tenant.ID, &clinic.ID)
	lost := &database.Device{TenantID: tt.tenant.ID, AgentID: "444-555-666", Hostname: "interno"}
	if err := tt.store.CreateDevice(ctx, lost); err != nil {
		t.Fatal(err)
	}
	openSession(t, tt.hub, tt.store, attended, technician)

	got := tt.devices(technician)
	if d := got[attended.AgentID]; len(got) != 1 || d.Status != "BUSY" || d.AttendedBy != "Carlos" || d.CompanyName != "Clínica Vida" {
		t.Errorf("o técnico da empresa não vê o atendimento: %+v", got)
	}
	if got := tt.devices(other); len(got) != 0 {
		t.Errorf("o atendimento apareceu para quem não atende a empresa: %+v", got)
	}
	got = tt.devices(tt.admin)
	if d := got[lost.AgentID]; len(got) != 2 || d.Status != "OFFLINE" || d.AttendedBy != "" || d.CompanyName != "" || d.SecondsSinceSeen < 0 || d.SecondsSinceSeen > 5 {
		t.Errorf("computador interno sem contato: %+v", got)
	}
}

func TestABlockedUserLearnsNothing(t *testing.T) {
	tt := newTeamTest(t)
	id, technician := tt.create("Carlos", database.RoleSupportAgent)
	panel := tt.watch(technician)

	tt.want("bloquear", tt.put(map[string]any{"user_id": id, "status": "BLOCKED"}), http.StatusOK)
	tt.hub.Changed(tt.tenant.ID)
	tt.notice(panel, "o aviso não diz nada")
	if rr := call(tt.mux, http.MethodGet, "/api/v1/devices", technician, nil); rr.Code != http.StatusUnauthorized {
		t.Errorf("o bloqueado viu a lista: %d", rr.Code)
	}
}

func TestTicketChangesReachThePanels(t *testing.T) {
	tt := newTeamTest(t)
	panel := tt.watch(tt.admin)
	got := tt.want("abrir", call(tt.mux, http.MethodPost, "/api/v1/tickets", tt.admin, map[string]string{"subject": "Impressora", "requester_name": "Recepção"}), http.StatusCreated)
	tt.notice(panel, "chamado aberto")
	tt.want("atender", call(tt.mux, http.MethodPut, "/api/v1/tickets/"+got["id"].(string), tt.admin, map[string]string{"status": "IN_PROGRESS"}), http.StatusOK)
	tt.notice(panel, "chamado atendido por um colega")
}
