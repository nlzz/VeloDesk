package handler

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
	"velodesk-server/internal/signaling"
)

type wsEnv struct {
	t       *testing.T
	cfg     *config.Config
	store   database.Store
	hub     *signaling.Hub
	httpURL string
	tenant  *database.Tenant
	company *database.ClientCompany
}

func newWSEnv(t *testing.T) *wsEnv {
	t.Helper()
	cfg := &config.Config{
		TurnSecret: "integration_secret",
		JWTSecret:  "integration_jwt_secret_32_bytes_ok",
		StunURL:    "stun:127.0.0.1:3478",
		TurnURL:    "turn:127.0.0.1:3478",
		TurnTTL:    time.Hour,
	}
	store := database.NewMemoryStore()
	tenant := &database.Tenant{Name: "Alfa", Slug: "alfa", MaxDevices: 2}
	if err := store.CreateTenant(context.Background(), tenant); err != nil {
		t.Fatal(err)
	}
	company := &database.ClientCompany{TenantID: tenant.ID, Name: "Cliente", Slug: "cliente"}
	if err := store.CreateClientCompany(context.Background(), company); err != nil {
		t.Fatal(err)
	}

	hub := signaling.NewHub(cfg, store, audit.NewManager([]byte("k")))
	h := NewHandler(hub, cfg)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.HandleWebSocket)
	mux.HandleFunc("/ws/agent-update", h.HandleAgentUpdate)
	mux.HandleFunc("/api/v1/health", h.HandleHealth)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &wsEnv{t: t, cfg: cfg, store: store, hub: hub, httpURL: server.URL, tenant: tenant, company: company}
}

// dial devolve a conexão ou, se o handshake foi recusado, o status HTTP.
func (e *wsEnv) dial(authorization string) (*websocket.Conn, int) {
	e.t.Helper()
	return e.dialPath("/ws", authorization)
}

func (e *wsEnv) dialPath(path, authorization string) (*websocket.Conn, int) {
	e.t.Helper()
	header := http.Header{}
	if authorization != "" {
		header.Set("Authorization", authorization)
	}
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.httpURL, "http")+path, header)
	if err != nil {
		if resp == nil {
			e.t.Fatal(err)
		}
		return nil, resp.StatusCode
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	e.t.Cleanup(func() { _ = conn.Close() })
	return conn, http.StatusSwitchingProtocols
}

func (e *wsEnv) enrollmentToken(company uuid.UUID, ttl time.Duration) string {
	return auth.GenerateEnrollmentToken(e.cfg.JWTSecret, auth.EnrollmentClaims{TenantID: e.tenant.ID, ClientCompanyID: company, ExpiresAt: time.Now().Add(ttl)})
}

func (e *wsEnv) register(authorization string) (*websocket.Conn, signaling.RegisterAckMessage) {
	e.t.Helper()
	conn, status := e.dial(authorization)
	if conn == nil {
		e.t.Fatalf("handshake recusado com %d", status)
	}
	if err := conn.WriteJSON(signaling.RegisterMessage{Type: signaling.TypeRegister, Hostname: "PC-01"}); err != nil {
		e.t.Fatal(err)
	}
	var ack signaling.RegisterAckMessage
	if err := conn.ReadJSON(&ack); err != nil {
		e.t.Fatal(err)
	}
	return conn, ack
}

// createUser grava o usuário, porque o registro do atendimento aponta para ele.
func (e *wsEnv) createUser(role, email string) uuid.UUID {
	e.t.Helper()
	user := &database.User{TenantID: e.tenant.ID, Name: "U", Email: email, Role: role}
	if err := e.store.CreateUser(context.Background(), user); err != nil {
		e.t.Fatal(err)
	}
	return user.ID
}

// userJWT devolve o login de um usuário; cria o que ainda não existe, porque o servidor o procura no banco.
func (e *wsEnv) userJWT(tenantID, userID uuid.UUID, role string) string {
	e.t.Helper()
	if _, err := e.store.GetUserByIDGlobal(context.Background(), userID); err != nil {
		user := &database.User{ID: userID, TenantID: tenantID, Name: "U", Email: userID.String() + "@velodesk.test", Role: role}
		if err := e.store.CreateUser(context.Background(), user); err != nil {
			e.t.Fatal(err)
		}
	}
	token, err := auth.GenerateToken(e.cfg.JWTSecret, tenantID, userID, "U", "u@velodesk.test", role, 0, time.Hour)
	if err != nil {
		e.t.Fatal(err)
	}
	return "Bearer " + token
}

func TestTerminalEnrollsOnceThenUsesItsCredential(t *testing.T) {
	e := newWSEnv(t)
	conn, first := e.register("Enroll " + e.enrollmentToken(e.company.ID, time.Hour))
	if first.Status != "ok" || first.Credential == "" || first.TURNCredentials == nil {
		t.Fatalf("cadastro incompleto: %+v", first)
	}

	devices, _ := e.store.ListDevices(context.Background(), e.tenant.ID)
	if len(devices) != 1 {
		t.Fatalf("esperava 1 terminal, há %d", len(devices))
	}
	d := devices[0]
	if d.AgentID != first.AgentID || d.Hostname != "PC-01" || d.TerminalProfile != database.TerminalProfileClientOnDemand || *d.ClientCompanyID != e.company.ID {
		t.Fatalf("terminal cadastrado com escopo errado: %+v", d)
	}
	stored, err := e.store.GetDeviceByIDGlobal(context.Background(), d.ID)
	if err != nil || stored.SecretHash == "" || strings.Contains(first.Credential, stored.SecretHash) {
		t.Fatalf("o servidor deve guardar só o hash do segredo: %+v (%v)", stored, err)
	}
	if online, _ := e.hub.Presence(d.ID); !online {
		t.Fatal("terminal conectado deveria aparecer online")
	}
	_ = conn.Close()

	_, second := e.register("Bearer " + first.Credential)
	if second.Status != "ok" || second.AgentID != first.AgentID || second.Credential != "" {
		t.Fatalf("a credencial deveria reabrir o mesmo terminal: %+v", second)
	}
	if devices, _ = e.store.ListDevices(context.Background(), e.tenant.ID); len(devices) != 1 {
		t.Fatalf("a reconexão criou outro terminal: %d", len(devices))
	}
	events, _ := e.store.ListAuditEvents(context.Background(), e.tenant.ID)
	if len(events) != 1 || events[0].EventType != audit.EventDeviceEnrolled {
		t.Fatalf("o cadastro deveria gerar um evento de auditoria: %+v", events)
	}
}

func TestCorporateEnrollmentHasNoClientCompany(t *testing.T) {
	e := newWSEnv(t)
	e.register("Enroll " + e.enrollmentToken(uuid.Nil, time.Hour))
	devices, _ := e.store.ListDevices(context.Background(), e.tenant.ID)
	if len(devices) != 1 || devices[0].TerminalProfile != database.TerminalProfileCorporateManaged || devices[0].ClientCompanyID != nil {
		t.Fatalf("esperava um terminal corporativo: %+v", devices)
	}
}

func TestEnrollmentRefused(t *testing.T) {
	e := newWSEnv(t)
	inactive := &database.ClientCompany{TenantID: e.tenant.ID, Name: "Ex", Slug: "ex", Status: database.ClientCompanyStatusSuspended}
	if err := e.store.CreateClientCompany(context.Background(), inactive); err != nil {
		t.Fatal(err)
	}
	if _, ack := e.register("Enroll " + e.enrollmentToken(inactive.ID, time.Hour)); ack.Status != "error" {
		t.Fatalf("empresa inativa não pode receber terminais: %+v", ack)
	}
	for i := 0; i < e.tenant.MaxDevices; i++ {
		e.register("Enroll " + e.enrollmentToken(e.company.ID, time.Hour))
	}
	if _, ack := e.register("Enroll " + e.enrollmentToken(e.company.ID, time.Hour)); ack.Status != "error" {
		t.Fatalf("o limite de terminais do tenant foi ignorado: %+v", ack)
	}
}

func TestHandshakeRejectsInvalidIdentity(t *testing.T) {
	e := newWSEnv(t)
	_, ack := e.register("Enroll " + e.enrollmentToken(e.company.ID, time.Hour))
	deviceID, _, _ := strings.Cut(ack.Credential, ".")

	noSecret := &database.Device{TenantID: e.tenant.ID, AgentID: "111-222-333", Hostname: "antigo"}
	if err := e.store.CreateDevice(context.Background(), noSecret); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour)
	provisional := &database.User{TenantID: e.tenant.ID, Name: "U", Email: "p@alfa.test", Role: database.RoleSupportAgent, ProvisionalUntil: &until}
	if err := e.store.CreateUser(context.Background(), provisional); err != nil {
		t.Fatal(err)
	}
	for name, authorization := range map[string]string{
		"sem identidade":           "",
		"senha provisória":         e.userJWT(e.tenant.ID, provisional.ID, database.RoleSupportAgent),
		"segredo errado":           "Bearer " + deviceID + ".errado",
		"segredo vazio":            "Bearer " + deviceID + ".",
		"terminal inexistente":     "Bearer " + uuid.NewString() + ".x",
		"terminal sem credencial":  "Bearer " + noSecret.ID.String() + ".",
		"cadastro expirado":        "Enroll " + e.enrollmentToken(e.company.ID, -time.Second),
		"cadastro como credencial": "Bearer " + e.enrollmentToken(e.company.ID, time.Hour),
		"credencial como cadastro": "Enroll " + ack.Credential,
	} {
		if conn, status := e.dial(authorization); conn != nil || status != http.StatusUnauthorized {
			t.Errorf("%s: esperava 401, obteve %d", name, status)
		}
	}
}

func TestOnlyAnEnrolledTerminalDownloadsTheUpdate(t *testing.T) {
	e := newWSEnv(t)
	token := "Enroll " + e.enrollmentToken(e.company.ID, time.Hour)
	_, ack := e.register(token)
	terminal := "Bearer " + ack.Credential
	e.cfg.AgentBinary = filepath.Join(t.TempDir(), "velodesk-agent.exe")
	if _, status := e.dialPath("/ws/agent-update", terminal); status != http.StatusNotFound {
		t.Errorf("sem publicação: esperava 404, obteve %d", status)
	}

	program := bytes.Repeat([]byte("VeloDesk"), 20_000) // dois blocos cheios e um pedaço
	manifest := strings.TrimSuffix(e.cfg.AgentBinary, ".exe") + ".json"
	if err := errors.Join(os.WriteFile(e.cfg.AgentBinary, program, 0o600), os.WriteFile(manifest, []byte(`{"version":"1.1.1"}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	for name, authorization := range map[string]string{
		"sem identidade":    "",
		"token de cadastro": token,
		"usuário do painel": e.userJWT(e.tenant.ID, uuid.New(), database.RoleCompanyAdmin),
		"segredo errado":    terminal + "x",
	} {
		if _, status := e.dialPath("/ws/agent-update", authorization); status != http.StatusUnauthorized {
			t.Errorf("%s: esperava 401, obteve %d", name, status)
		}
	}

	conn, status := e.dialPath("/ws/agent-update", terminal)
	if conn == nil {
		t.Fatalf("o terminal foi recusado com %d", status)
	}
	var got []byte
	for {
		kind, block, err := conn.ReadMessage()
		if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
			break
		}
		if err != nil || kind != websocket.BinaryMessage || len(block) > 64*1024 {
			t.Fatalf("bloco tipo %d com %d bytes (%v)", kind, len(block), err)
		}
		got = append(got, block...)
	}
	if !bytes.Equal(got, program) {
		t.Errorf("chegaram %d bytes, diferentes dos %d publicados", len(got), len(program))
	}
}

type brokenStore struct{ database.Store }

func (brokenStore) GetDeviceByIDGlobal(context.Context, uuid.UUID) (*database.Device, error) {
	return nil, errors.New("banco fora do ar")
}

func (brokenStore) GetUserByIDGlobal(context.Context, uuid.UUID) (*database.User, error) {
	return nil, errors.New("banco fora do ar")
}

// Um 401 faz o terminal dizer que foi descadastrado: uma pane do banco não pode causá-lo.
func TestDatabaseFailureIsNotARefusal(t *testing.T) {
	e := newWSEnv(t)
	_, ack := e.register("Enroll " + e.enrollmentToken(e.company.ID, time.Hour))
	user := e.userJWT(e.tenant.ID, uuid.New(), database.RoleCompanyAdmin)

	h := NewHandler(signaling.NewHub(e.cfg, brokenStore{e.store}, audit.NewManager([]byte("k"))), e.cfg)
	server := httptest.NewServer(http.HandlerFunc(h.HandleWebSocket))
	defer server.Close()
	e.httpURL = server.URL
	for name, authorization := range map[string]string{"terminal": "Bearer " + ack.Credential, "usuário": user} {
		if _, status := e.dial(authorization); status != http.StatusServiceUnavailable {
			t.Errorf("%s: esperava 503, obteve %d", name, status)
		}
	}
}

func TestUserCannotRegisterAsTerminal(t *testing.T) {
	e := newWSEnv(t)
	_, ack := e.register(e.userJWT(e.tenant.ID, uuid.New(), database.RoleCompanyAdmin))
	if ack.Status != "error" || ack.TURNCredentials != nil || e.hub.GetStats().ActiveAgents != 0 {
		t.Fatalf("um usuário se registrou como terminal: %+v", ack)
	}
}

func TestOnlyAuthorizedUsersReachATerminal(t *testing.T) {
	e := newWSEnv(t)
	ctx := context.Background()
	onDemandConn, onDemand := e.register("Enroll " + e.enrollmentToken(e.company.ID, time.Hour))
	corporateConn, corporate := e.register("Enroll " + e.enrollmentToken(uuid.Nil, time.Hour))
	// Os dois terminais aprovam tudo: aqui só interessa quais pedidos chegam até eles.
	for _, terminal := range []*websocket.Conn{onDemandConn, corporateConn} {
		_ = terminal.SetReadDeadline(time.Time{})
		go func() {
			for {
				var inc signaling.IncomingConnectionMessage
				if terminal.ReadJSON(&inc) != nil {
					return
				}
				if inc.Type == signaling.TypeIncomingConnection {
					_ = terminal.WriteJSON(signaling.ConsentMessage{Type: signaling.TypeConsentApproved, SessionID: inc.SessionID})
				}
			}
		}()
	}

	other := &database.Tenant{Name: "Beta", Slug: "beta"}
	if err := e.store.CreateTenant(ctx, other); err != nil {
		t.Fatal(err)
	}
	assigned := e.createUser(database.RoleSupportAgent, "s@alfa.test")
	if err := e.store.AssignPortfolio(ctx, &database.PortfolioAssignment{TenantID: e.tenant.ID, UserID: assigned, ClientCompanyID: e.company.ID}); err != nil {
		t.Fatal(err)
	}

	admin := e.userJWT(e.tenant.ID, e.createUser(database.RoleCompanyAdmin, "g@alfa.test"), database.RoleCompanyAdmin)
	inPortfolio := e.userJWT(e.tenant.ID, assigned, database.RoleSupportAgent)
	it := e.userJWT(e.tenant.ID, e.createUser(database.RoleInternalITSupport, "ti@alfa.test"), database.RoleInternalITSupport)
	for _, tc := range []struct {
		name, authorization, target string
		want                        string
	}{
		{"gerente no cliente", admin, onDemand.AgentID, signaling.TypeConnectAck},
		{"gerente no corporativo", admin, corporate.AgentID, signaling.TypeConnectAck},
		{"suporte na carteira", inPortfolio, onDemand.AgentID, signaling.TypeConnectAck},
		{"suporte no corporativo", inPortfolio, corporate.AgentID, signaling.TypeConnectError},
		{"suporte fora da carteira", e.userJWT(e.tenant.ID, uuid.New(), database.RoleSupportAgent), onDemand.AgentID, signaling.TypeConnectError},
		{"TI interna no corporativo", it, corporate.AgentID, signaling.TypeConnectAck},
		{"TI interna no cliente", it, onDemand.AgentID, signaling.TypeConnectError},
		{"auditor", e.userJWT(e.tenant.ID, uuid.New(), database.RoleCorporateAuditor), corporate.AgentID, signaling.TypeConnectError},
		{"gerente de outra empresa", e.userJWT(other.ID, uuid.New(), database.RoleCompanyAdmin), onDemand.AgentID, signaling.TypeConnectError},
		{"provedor da plataforma", e.userJWT(uuid.Nil, uuid.New(), database.RolePlatformProvider), onDemand.AgentID, signaling.TypeConnectError},
		{"outro terminal", "Bearer " + corporate.Credential, onDemand.AgentID, signaling.TypeConnectError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, status := e.dial(tc.authorization)
			if conn == nil {
				t.Fatalf("handshake recusado com %d", status)
			}
			defer conn.Close()
			if err := conn.WriteJSON(signaling.ConnectRequestMessage{Type: signaling.TypeConnectRequest, TargetID: tc.target}); err != nil {
				t.Fatal(err)
			}
			var got signaling.MessageEnvelope
			if err := conn.ReadJSON(&got); err != nil {
				t.Fatal(err)
			}
			if got.Type != tc.want {
				t.Fatalf("esperava %s, obteve %s", tc.want, got.Type)
			}
		})
	}
}

func TestTheSessionRecordSaysWhereTheTechnicianWas(t *testing.T) {
	e := newWSEnv(t)
	terminal, ack := e.register("Enroll " + e.enrollmentToken(uuid.Nil, time.Hour))
	header := http.Header{}
	header.Set("Authorization", e.userJWT(e.tenant.ID, uuid.New(), database.RoleCompanyAdmin))
	// O primeiro endereço é escrito por quem se conecta; só o último vem do nosso proxy.
	header.Set("X-Forwarded-For", "10.9.9.9, 203.0.113.7")
	viewer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.httpURL, "http")+"/ws", header)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	if err := viewer.WriteJSON(signaling.ConnectRequestMessage{Type: signaling.TypeConnectRequest, TargetID: ack.AgentID}); err != nil {
		t.Fatal(err)
	}
	var inc signaling.IncomingConnectionMessage
	if err := terminal.ReadJSON(&inc); err != nil {
		t.Fatal(err)
	}
	if err := terminal.WriteJSON(signaling.ConsentMessage{Type: signaling.TypeConsentApproved, SessionID: inc.SessionID}); err != nil {
		t.Fatal(err)
	}
	var got signaling.MessageEnvelope
	if err := viewer.ReadJSON(&got); err != nil || got.Type != signaling.TypeConnectAck {
		t.Fatalf("a sessão não abriu: %+v, %v", got, err)
	}

	events, err := e.store.ListAuditEvents(context.Background(), e.tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.EventType == audit.EventSessionStarted {
			if event.Details["ip"] != "203.0.113.7" {
				t.Fatalf("endereço errado no registro do atendimento: %v", event.Details)
			}
			return
		}
	}
	t.Fatal("o atendimento não foi registrado")
}

func TestHealth(t *testing.T) {
	res, err := http.Get(newWSEnv(t).httpURL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", res.StatusCode)
	}
}
