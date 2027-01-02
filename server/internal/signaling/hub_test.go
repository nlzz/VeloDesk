package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
)

// newTestHub monta um hub com um terminal corporativo e um gerente do mesmo tenant.
func newTestHub(t *testing.T, cfg *config.Config) (*Hub, *database.Device, *auth.JWTClaims) {
	t.Helper()
	store := database.NewMemoryStore()
	tenant := &database.Tenant{Name: "Alfa", Slug: "alfa"}
	if err := store.CreateTenant(context.Background(), tenant); err != nil {
		t.Fatal(err)
	}
	device := &database.Device{TenantID: tenant.ID, AgentID: "123-456-789", Hostname: "host-pc"}
	if err := store.CreateDevice(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	user := &database.User{TenantID: tenant.ID, Name: "Ana", Email: "ana@alfa.com", Role: database.RoleCompanyAdmin}
	if err := store.CreateUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	admin := &auth.JWTClaims{TenantID: tenant.ID, UserID: user.ID, Name: user.Name, Role: user.Role}
	return NewHub(cfg, store, audit.NewManager([]byte("k"))), device, admin
}

// sessionTest é um terminal registrado e um técnico, ligados ao hub sem rede.
type sessionTest struct {
	*testing.T
	hub    *Hub
	device *database.Device
	admin  *auth.JWTClaims
	agent  *Client
}

func newSessionTest(t *testing.T) *sessionTest {
	t.Helper()
	hub, device, admin := newTestHub(t, &config.Config{
		TurnSecret: "test_secret",
		StunURL:    "stun:stun.test:3478",
		TurnURL:    "turn:turn.test:3478",
		TurnTTL:    time.Hour,
	})
	st := &sessionTest{T: t, hub: hub, device: device, admin: admin}
	st.agent = st.client(Identity{Device: device})
	st.send(st.agent, RegisterMessage{Type: TypeRegister, Hostname: "host-pc"})
	if ack := next[RegisterAckMessage](st, st.agent); ack.Status != "ok" || ack.AgentID != "123-456-789" || len(ack.TURNCredentials.ICEServers) != 2 {
		t.Fatalf("registro incompleto: %+v", ack)
	}
	return st
}

func (st *sessionTest) client(identity Identity) *Client {
	return &Client{Identity: identity, Hub: st.hub, Send: make(chan []byte, 10)}
}

func (st *sessionTest) send(from *Client, msg any) {
	st.Helper()
	raw, err := json.Marshal(msg)
	if err != nil {
		st.Fatal(err)
	}
	st.hub.HandleMessage(from, raw)
}

// next devolve a próxima mensagem do cliente; sem mensagem, o teste falha.
func next[T any](st *sessionTest, c *Client) T {
	st.Helper()
	var msg T
	select {
	case raw := <-c.Send:
		if err := json.Unmarshal(raw, &msg); err != nil {
			st.Fatal(err)
		}
	default:
		st.Fatalf("esperava %T, mas nada foi enviado", msg)
	}
	return msg
}

func (st *sessionTest) nothingFor(c *Client, why string) {
	st.Helper()
	select {
	case raw := <-c.Send:
		st.Fatalf("%s: %s", why, raw)
	default:
	}
}

// request faz um técnico novo pedir acesso e devolve o pedido visto pelo terminal.
func (st *sessionTest) request() (*Client, IncomingConnectionMessage) {
	st.Helper()
	viewer := st.client(Identity{User: st.admin})
	st.send(viewer, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: "123-456-789", Code: "042042"})
	return viewer, next[IncomingConnectionMessage](st, st.agent)
}

func (st *sessionTest) sessions() []database.SessionLog {
	st.Helper()
	list, err := st.hub.store.ListSessions(context.Background(), st.device.TenantID)
	if err != nil {
		st.Fatal(err)
	}
	return list
}

func TestSessionOpensOnlyAfterTheTerminalApproves(t *testing.T) {
	st := newSessionTest(t)
	viewer, inc := st.request()
	if inc.Type != TypeIncomingConnection || inc.OperatorName != "Ana" || inc.Code != "042042" {
		t.Fatalf("o terminal precisa do nome vindo do login e do código: %+v", inc)
	}
	offer := WebRTCOfferMessage{Type: TypeWebRTCOffer, SessionID: inc.SessionID, SDP: "v=0"}
	st.send(st.agent, offer)
	st.nothingFor(viewer, "o técnico recebeu algo antes da aprovação")
	st.send(viewer, ICECandidateMessage{Type: TypeICECandidate, SessionID: inc.SessionID, Candidate: json.RawMessage(`{}`)})
	st.nothingFor(st.agent, "o terminal recebeu algo do técnico antes de aprovar")
	if len(st.sessions()) != 0 {
		t.Fatal("um pedido sem aprovação foi registrado como atendimento")
	}

	st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
	if ack := next[ConnectAckMessage](st, viewer); ack.Type != TypeConnectAck || ack.SessionID != inc.SessionID || ack.TargetID != "123-456-789" || ack.TURNCredentials == nil {
		t.Fatalf("aprovação incompleta: %+v", ack)
	}
	list := st.sessions()
	if len(list) != 1 || list[0].Status != "ACTIVE" || list[0].TechName != "Ana" || *list[0].TechUserID != st.admin.UserID || list[0].TerminalProfile != st.device.TerminalProfile {
		t.Fatalf("o atendimento não foi registrado: %+v", list)
	}
	st.send(st.agent, offer)
	if got := next[WebRTCOfferMessage](st, viewer); got.SDP != offer.SDP {
		t.Fatalf("a oferta não chegou ao técnico: %+v", got)
	}

	st.send(st.agent, DisconnectMessage{Type: TypeDisconnect, SessionID: inc.SessionID, Reason: "client_ended"})
	if got := next[DisconnectMessage](st, viewer); got.Reason != "client_ended" {
		t.Fatalf("o técnico não foi avisado do fim: %+v", got)
	}
	if list = st.sessions(); list[0].Status != "CLOSED" || list[0].EndedAt == nil {
		t.Fatalf("o fim não foi registrado: %+v", list)
	}
	events, _ := st.hub.store.ListAuditEvents(context.Background(), st.device.TenantID)
	if len(events) != 2 {
		t.Fatalf("esperava início e fim na auditoria: %+v", events)
	}
	for _, e := range events {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "042042") {
			t.Fatalf("o código do cliente foi parar na auditoria: %s", raw)
		}
	}
}

func TestTerminalRefusalReachesTheTechnician(t *testing.T) {
	st := newSessionTest(t)
	for _, reason := range []string{"closed", "invalid_code", "busy", "<b>motivo do terminal</b>"} {
		viewer, inc := st.request()
		st.send(st.agent, ConsentMessage{Type: TypeConsentDenied, SessionID: inc.SessionID, Reason: reason})
		got := next[ConnectErrorMessage](st, viewer)
		if got.Type != TypeConnectError || got.Message == "" || strings.Contains(got.Message, "terminal</b>") {
			t.Fatalf("recusa %q mal explicada: %+v", reason, got)
		}
		st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
		st.nothingFor(viewer, "um pedido recusado foi aprovado depois")
	}
	if st.hub.GetStats().ActiveSessions != 0 || len(st.sessions()) != 0 {
		t.Fatal("um pedido recusado deixou sessão aberta")
	}
}

func TestOnlyTheRequestedTerminalCanApprove(t *testing.T) {
	st := newSessionTest(t)
	viewer, inc := st.request()
	approve := ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID}
	st.send(viewer, approve)
	st.send(st.client(Identity{Device: &database.Device{TenantID: st.device.TenantID}}), approve)
	st.nothingFor(viewer, "outra conexão aprovou no lugar do terminal")
	if len(st.sessions()) != 0 {
		t.Fatal("uma aprovação falsa foi registrada")
	}
}

// offlineStore simula o banco fora do ar na hora de registrar o atendimento.
type offlineStore struct{ database.Store }

func (offlineStore) CreateSession(context.Context, *database.SessionLog) error {
	return errors.New("banco fora do ar")
}

func TestNoSessionWithoutARecord(t *testing.T) {
	st := newSessionTest(t)
	st.hub.store = offlineStore{st.hub.store}
	viewer, inc := st.request()
	st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
	if got := next[ConnectErrorMessage](st, viewer); got.Type != TypeConnectError {
		t.Fatalf("o técnico entrou sem registro: %+v", got)
	}
	if got := next[DisconnectMessage](st, st.agent); got.Type != TypeDisconnect || got.SessionID != inc.SessionID {
		t.Fatalf("o terminal precisa parar a captura: %+v", got)
	}
	if st.hub.GetStats().ActiveSessions != 0 {
		t.Fatal("a sessão sem registro continuou aberta")
	}
}

func TestCancelledRequestKeepsTheOngoingSession(t *testing.T) {
	st := newSessionTest(t)
	first, active := st.request()
	st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: active.SessionID})
	next[ConnectAckMessage](st, first)

	second, pending := st.request()
	st.hub.UnregisterClient(second)
	if got := next[DisconnectMessage](st, st.agent); got.SessionID != pending.SessionID {
		t.Fatalf("o terminal foi avisado da sessão errada: %+v", got)
	}
	st.nothingFor(first, "o atendimento em andamento foi afetado")

	st.send(first, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: "123-456-789"})
	if got := next[ConnectErrorMessage](st, first); got.Type != TypeConnectError {
		t.Fatalf("a mesma conexão abriu um segundo pedido: %+v", got)
	}

	st.hub.UnregisterClient(st.agent)
	if got := next[DisconnectMessage](st, first); got.SessionID != active.SessionID {
		t.Fatalf("o técnico não soube da queda do terminal: %+v", got)
	}
	if list := st.sessions(); len(list) != 1 || list[0].Status != "CLOSED" {
		t.Fatalf("a queda do terminal deveria fechar o registro: %+v", list)
	}
}

func TestReconnectKeepsNewAgentRegistered(t *testing.T) {
	hub, device, _ := newTestHub(t, &config.Config{})
	reg, _ := json.Marshal(RegisterMessage{Type: TypeRegister})
	oldConn := &Client{Identity: Identity{Device: device}, Hub: hub, Send: make(chan []byte, 1)}
	newConn := &Client{Identity: Identity{Device: device}, Hub: hub, Send: make(chan []byte, 1)}

	hub.HandleMessage(oldConn, reg)
	hub.HandleMessage(newConn, reg)
	hub.UnregisterClient(oldConn)

	if hub.agents[device.ID] != newConn {
		t.Fatal("a queda da conexão antiga removeu o agente reconectado")
	}
}

func TestWritePumpSendsOneJSONPerFrame(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		c := NewClient(nil, conn, Identity{})
		for i := 0; i < 3; i++ {
			_ = c.SendJSON(HeartbeatMessage{Type: TypePong})
		}
		c.WritePump()
	}))
	defer server.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 3; i++ {
		var msg HeartbeatMessage
		if err := conn.ReadJSON(&msg); err != nil {
			t.Fatalf("frame %d não é um JSON único: %v", i, err)
		}
	}
}

func TestOutsiderCannotEndSession(t *testing.T) {
	hub, _, _ := newTestHub(t, &config.Config{})
	hub.sessions["s"] = &Session{ID: "s", Agent: &Client{Send: make(chan []byte, 1)}, Viewer: &Client{Send: make(chan []byte, 1)}}
	raw, _ := json.Marshal(DisconnectMessage{Type: TypeDisconnect, SessionID: "s"})
	hub.HandleMessage(&Client{Hub: hub, Send: make(chan []byte, 1)}, raw)
	if hub.sessions["s"] == nil {
		t.Fatal("uma conexão de fora encerrou a sessão")
	}
}

// masterTest troca o técnico pelo provedor da plataforma e devolve como liberar o acesso dele.
func masterTest(t *testing.T) (*sessionTest, func(tenant uuid.UUID, scope string, ttl time.Duration) uuid.UUID) {
	st := newSessionTest(t)
	master := &database.User{Name: "Master", Email: "master@velodesk.test", Role: database.RolePlatformProvider}
	if err := st.hub.store.CreateUser(context.Background(), master); err != nil {
		t.Fatal(err)
	}
	st.admin = &auth.JWTClaims{UserID: master.ID, Name: master.Name, Role: master.Role}
	return st, func(tenant uuid.UUID, scope string, ttl time.Duration) uuid.UUID {
		grant := &database.ProviderBreakGlassGrant{TenantID: tenant, ProviderUserID: st.admin.UserID, Scope: scope, ExpiresAt: time.Now().Add(ttl)}
		if err := st.hub.store.CreateBreakGlassGrant(context.Background(), grant); err != nil {
			t.Fatal(err)
		}
		return grant.ID
	}
}

func (st *sessionTest) audited(eventType string) (count int) {
	events, _ := st.hub.store.ListAuditEvents(context.Background(), st.device.TenantID)
	for _, e := range events {
		if e.EventType == eventType {
			count++
		}
	}
	return count
}

func TestTheMasterEntersOnlyWithAnActiveGrant(t *testing.T) {
	st, grant := masterTest(t)
	support := database.BreakGlassScopeSupportDiagnostics
	grant(uuid.New(), support, time.Hour)
	grant(st.device.TenantID, support, -time.Minute)
	grant(st.device.TenantID, database.BreakGlassScopeAuditInspection, time.Hour)
	revoked := grant(st.device.TenantID, support, time.Hour)
	if err := st.hub.store.RevokeBreakGlassGrant(context.Background(), st.device.TenantID, revoked); err != nil {
		t.Fatal(err)
	}

	viewer := st.client(Identity{User: st.admin})
	st.send(viewer, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: "123-456-789", Code: "042042"})
	st.nothingFor(st.agent, "o master chegou ao terminal sem liberação válida")
	if got := next[ConnectErrorMessage](st, viewer); got.Type != TypeConnectError {
		t.Fatalf("esperava recusa: %+v", got)
	}

	grant(st.device.TenantID, support, time.Hour)
	if _, inc := st.request(); inc.OperatorName != "Master" {
		t.Fatalf("pedido errado: %+v", inc)
	}
	if got := st.audited(audit.EventBreakGlassAccess); got != 1 {
		t.Fatalf("esperava 1 acesso do master na auditoria, obteve %d", got)
	}
}

// openSession leva um pedido até a sessão aprovada.
func (st *sessionTest) openSession() (*Client, string) {
	st.Helper()
	viewer, inc := st.request()
	st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
	next[ConnectAckMessage](st, viewer)
	return viewer, inc.SessionID
}

func TestTheMasterTakesTheSessionToTheAssistant(t *testing.T) {
	st, grant := masterTest(t)
	id := grant(st.device.TenantID, database.BreakGlassScopeSupportDiagnostics, time.Hour)

	viewer, inc := st.request()
	request := AssistRequestMessage{Type: TypeAssistRequest, SessionID: inc.SessionID}
	st.send(viewer, request)
	st.nothingFor(st.agent, "o diagnóstico foi pedido antes de o cliente permitir")
	st.send(st.agent, ConsentMessage{Type: TypeConsentApproved, SessionID: inc.SessionID})
	next[ConnectAckMessage](st, viewer)

	st.send(st.client(Identity{User: st.admin}), request)
	st.nothingFor(st.agent, "outra conexão pediu o diagnóstico")

	st.send(viewer, request)
	if got := next[AssistRequestMessage](st, st.agent); got != request {
		t.Fatalf("o pedido não chegou ao terminal: %+v", got)
	}
	if got := st.audited(audit.EventAssistantShared); got != 1 {
		t.Fatalf("esperava 1 envio na auditoria, obteve %d", got)
	}
	st.send(st.agent, AssistReportMessage{Type: TypeAssistReport, SessionID: inc.SessionID, Report: "## Rede"})
	if got := next[AssistReportMessage](st, viewer); got.Report != "## Rede" {
		t.Fatalf("o diagnóstico não chegou ao master: %+v", got)
	}

	if err := st.hub.store.RevokeBreakGlassGrant(context.Background(), st.device.TenantID, id); err != nil {
		t.Fatal(err)
	}
	st.send(viewer, request)
	st.nothingFor(st.agent, "o diagnóstico foi pedido com a liberação revogada")
	if got := next[AssistReportMessage](st, viewer); got.Error == "" {
		t.Fatalf("o master precisa saber o motivo: %+v", got)
	}
}

// mutedAudit simula a auditoria fora do ar depois de a sessão abrir.
type mutedAudit struct{ database.Store }

func (mutedAudit) AppendAuditEventAtomic(context.Context, uuid.UUID, func(*database.AuditEvent) (*database.AuditEvent, error)) (*database.AuditEvent, error) {
	return nil, errors.New("auditoria fora do ar")
}

func TestNothingGoesToTheAssistantWithoutTheMasterOrARecord(t *testing.T) {
	refused := func(st *sessionTest, viewer *Client, session string) {
		t.Helper()
		st.send(viewer, AssistRequestMessage{Type: TypeAssistRequest, SessionID: session})
		st.nothingFor(st.agent, "o terminal recebeu um pedido que devia ser recusado")
		if got := next[AssistReportMessage](st, viewer); got.Error == "" {
			t.Fatalf("esperava o motivo da recusa: %+v", got)
		}
	}

	st := newSessionTest(t)
	viewer, session := st.openSession()
	refused(st, viewer, session) // gerente da empresa, não o master

	st, grant := masterTest(t)
	grant(st.device.TenantID, database.BreakGlassScopeSupportDiagnostics, time.Hour)
	viewer, session = st.openSession()
	st.hub.store = mutedAudit{st.hub.store}
	refused(st, viewer, session)

	viewer = st.client(Identity{User: st.admin})
	st.send(viewer, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: "123-456-789", Code: "042042"})
	st.nothingFor(st.agent, "o master chegou ao terminal sem registro na auditoria")
}

func TestTheTerminalAsksForSupport(t *testing.T) {
	st := newSessionTest(t)
	ask := func(text string) string {
		st.Helper()
		st.send(st.agent, SupportRequestMessage{Type: TypeSupportRequest, Description: text})
		return next[SupportAckMessage](st, st.agent).Error
	}
	for _, bad := range []string{" \n ", strings.Repeat("á", maxSupportText+1)} {
		if ask(bad) == "" {
			t.Fatalf("aceitou um pedido de %d letras", len([]rune(bad)))
		}
	}
	if reason := ask("  A impressora\nnão imprime "); reason != "" {
		t.Fatalf("pedido recusado: %s", reason)
	}
	if ask("de novo") == "" {
		t.Fatal("um terminal pode encher a fila")
	}

	// Quem não é terminal não abre chamado por aqui.
	viewer := st.client(Identity{User: st.admin})
	st.send(viewer, SupportRequestMessage{Type: TypeSupportRequest, Description: "falso"})
	st.nothingFor(viewer, "um técnico pediu suporte pelo canal do terminal")

	tickets, err := st.hub.store.ListTickets(context.Background(), st.device.TenantID)
	if err != nil || len(tickets) != 1 {
		t.Fatalf("esperava 1 chamado, obteve %d (%v)", len(tickets), err)
	}
	got := tickets[0]
	if got.Subject != "A impressora não imprime" || got.RequesterName != "host-pc" || got.AgentID != "123-456-789" ||
		got.DeviceID == nil || *got.DeviceID != st.device.ID || got.TerminalProfile != st.device.TerminalProfile || got.Status != database.TicketPending {
		t.Fatalf("chamado errado: %+v", got)
	}
	if len(st.sessions()) != 0 {
		t.Fatal("pedir suporte abriu um acesso")
	}
	events, _ := st.hub.store.ListAuditEvents(context.Background(), st.device.TenantID)
	if len(events) != 1 || events[0].EventType != audit.EventTicketCreated {
		t.Fatalf("auditoria: %+v", events)
	}

	// Resolvido o primeiro, o terminal pode pedir de novo.
	if err := st.hub.store.UpdateTicketStatus(context.Background(), st.device.TenantID, got.ID, database.TicketResolved); err != nil {
		t.Fatal(err)
	}
	if reason := ask("Outro problema"); reason != "" {
		t.Fatalf("segundo pedido recusado: %s", reason)
	}
}

func TestTheComputerLearnsWhoSupportsIt(t *testing.T) {
	st := newSessionTest(t)
	st.send(st.agent, RegisterMessage{Type: TypeRegister, Hostname: "pc"})
	if got := next[RegisterAckMessage](st, st.agent).SupportCompany; got != "Alfa" {
		t.Fatalf("empresa de suporte: %q", got)
	}
}

func TestEachCompanyDecidesOnTheSupportButton(t *testing.T) {
	st := newSessionTest(t)
	ctx, tenant := context.Background(), st.device.TenantID
	company := &database.ClientCompany{TenantID: tenant, Name: "Padaria", Slug: "padaria"}
	if err := st.hub.store.CreateClientCompany(ctx, company); err != nil {
		t.Fatal(err)
	}
	device := &database.Device{TenantID: tenant, AgentID: "987-654-321", Hostname: "caixa", TerminalProfile: database.TerminalProfileClientOnDemand, ClientCompanyID: &company.ID}
	if err := st.hub.store.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	customer := st.client(Identity{Device: device})
	register := func(c *Client) bool {
		st.Helper()
		st.send(c, RegisterMessage{Type: TypeRegister, Hostname: "pc"})
		return next[RegisterAckMessage](st, c).SupportEnabled
	}
	set := func(id uuid.UUID, enabled bool) {
		st.Helper()
		if err := st.hub.SetSupportEnabled(ctx, tenant, id, enabled); err != nil {
			t.Fatal(err)
		}
	}
	if !register(customer) || !register(st.agent) {
		t.Fatal("o botão deveria nascer ligado")
	}

	// Desligar uma empresa avisa os computadores dela, e só eles.
	set(company.ID, false)
	if msg := next[SupportPolicyMessage](st, customer); msg.Type != TypeSupportPolicy || msg.Enabled {
		t.Fatalf("aviso errado: %+v", msg)
	}
	st.nothingFor(st.agent, "a opção de uma empresa chegou a outra")
	st.send(customer, SupportRequestMessage{Type: TypeSupportRequest, Description: "ajuda"})
	if next[SupportAckMessage](st, customer).Error == "" {
		t.Fatal("aceitou pedido de empresa com o botão desligado")
	}
	if register(customer) || !register(st.agent) {
		t.Fatal("a opção não valeu para quem conecta depois")
	}

	// uuid.Nil são os computadores internos.
	set(uuid.Nil, false)
	if next[SupportPolicyMessage](st, st.agent).Enabled {
		t.Fatal("os computadores internos não foram avisados")
	}
	st.nothingFor(customer, "a opção dos internos chegou a uma empresa-cliente")
	if tickets, _ := st.hub.store.ListTickets(ctx, tenant); len(tickets) != 0 {
		t.Fatalf("%d chamados abertos com o botão desligado", len(tickets))
	}

	set(company.ID, true)
	if !next[SupportPolicyMessage](st, customer).Enabled || !register(customer) || register(st.agent) {
		t.Fatal("religar uma empresa mudou o que não devia")
	}
	if err := st.hub.SetSupportEnabled(ctx, tenant, uuid.New(), false); err == nil {
		t.Fatal("aceitou uma empresa que não existe")
	}
}

func TestSuspendedCompanyGetsNoNewSession(t *testing.T) {
	st := newSessionTest(t)
	ctx, tenant := context.Background(), st.device.TenantID
	company := &database.ClientCompany{TenantID: tenant, Name: "Padaria", Slug: "padaria"}
	if err := st.hub.store.CreateClientCompany(ctx, company); err != nil {
		t.Fatal(err)
	}
	device := &database.Device{TenantID: tenant, AgentID: "987-654-321", Hostname: "caixa", TerminalProfile: database.TerminalProfileClientOnDemand, ClientCompanyID: &company.ID}
	if err := st.hub.store.CreateDevice(ctx, device); err != nil {
		t.Fatal(err)
	}
	technician := func(email string, linked bool) *auth.JWTClaims {
		user := &database.User{TenantID: tenant, Name: "T", Email: email, Role: database.RoleSupportAgent}
		if err := st.hub.store.CreateUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		if linked {
			if err := st.hub.store.AssignPortfolio(ctx, &database.PortfolioAssignment{TenantID: tenant, UserID: user.ID, ClientCompanyID: company.ID}); err != nil {
				t.Fatal(err)
			}
		}
		return &auth.JWTClaims{TenantID: tenant, UserID: user.ID, Name: user.Name, Role: user.Role}
	}
	linked, stranger := technician("in@alfa.com", true), technician("out@alfa.com", false)

	customer := st.client(Identity{Device: device})
	register := func() bool {
		st.Helper()
		st.send(customer, RegisterMessage{Type: TypeRegister, Hostname: "caixa"})
		return next[RegisterAckMessage](st, customer).SupportEnabled
	}
	ask := func(user *auth.JWTClaims) *Client {
		viewer := st.client(Identity{User: user})
		st.send(viewer, ConnectRequestMessage{Type: TypeConnectRequest, TargetID: device.AgentID, Code: "042042"})
		return viewer
	}
	status := func(value string) {
		st.Helper()
		company.Status = value
		if err := st.hub.store.UpdateClientCompany(ctx, company); err != nil {
			t.Fatal(err)
		}
		st.hub.PushSupportPolicy(ctx, tenant, company.ID)
	}
	register()
	ongoing := ask(linked)
	session := next[IncomingConnectionMessage](st, customer).SessionID
	st.send(customer, ConsentMessage{Type: TypeConsentApproved, SessionID: session})
	next[ConnectAckMessage](st, ongoing)

	status(database.ClientCompanyStatusSuspended)
	if next[SupportPolicyMessage](st, customer).Enabled {
		t.Error("o botão continuou no computador da empresa suspensa")
	}
	st.nothingFor(st.agent, "a suspensão de uma empresa chegou a outra")
	if st.hub.GetStats().ActiveSessions != 1 {
		t.Error("suspender derrubou o atendimento em andamento")
	}
	for _, user := range []*auth.JWTClaims{linked, st.admin} {
		if got := next[ConnectErrorMessage](st, ask(user)).Message; got != "O atendimento a esta empresa está suspenso. Fale com o gerente." {
			t.Errorf("%s: %q", user.Role, got)
		}
	}
	if got := next[ConnectErrorMessage](st, ask(stranger)).Message; !strings.Contains(got, "não encontrado ou está offline") {
		t.Errorf("técnico sem vínculo descobriu a suspensão: %q", got)
	}
	st.nothingFor(customer, "um pedido novo chegou ao computador da empresa suspensa")

	if register() {
		t.Error("o botão voltou quando o computador reconectou")
	}
	st.send(customer, SupportRequestMessage{Type: TypeSupportRequest, Description: "ajuda"})
	if next[SupportAckMessage](st, customer).Error == "" {
		t.Error("aceitou pedido da empresa suspensa")
	}
	if err := st.hub.SetSupportEnabled(ctx, tenant, company.ID, true); err != nil || next[SupportPolicyMessage](st, customer).Enabled {
		t.Errorf("religar o botão mostrou-o na empresa suspensa: %v", err)
	}
	status(database.ClientCompanyStatusActive)
	if !next[SupportPolicyMessage](st, customer).Enabled {
		t.Error("reativar não devolveu o botão")
	}
	// Reativar devolve a escolha anterior, não o botão.
	if err := st.hub.SetSupportEnabled(ctx, tenant, company.ID, false); err != nil {
		t.Fatal(err)
	}
	company.SupportDisabled = true
	next[SupportPolicyMessage](st, customer)
	status(database.ClientCompanyStatusSuspended)
	next[SupportPolicyMessage](st, customer)
	status(database.ClientCompanyStatusActive)
	if next[SupportPolicyMessage](st, customer).Enabled {
		t.Error("reativar ligou um botão que estava desligado")
	}
}
