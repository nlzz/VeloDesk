package signaling

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/database"
)

// Identity é quem abriu a conexão, definido no handshake: terminal, cadastro ou usuário.
type Identity struct {
	Device     *database.Device       // terminal já cadastrado
	Enrollment *auth.EnrollmentClaims // terminal que ainda vai se cadastrar
	User       *auth.JWTClaims        // usuário do painel
	IP         string                 // de onde o usuário se conectou
}

const storeTimeout = 10 * time.Second

// Como no login, auth.ErrInvalidToken é recusa; qualquer outro erro é falha do servidor.
var errDeviceCredential = fmt.Errorf("credencial de terminal: %w", auth.ErrInvalidToken)

// enrollRefusal é o único erro de cadastro cujo texto pode chegar ao terminal.
type enrollRefusal string

func (e enrollRefusal) Error() string { return string(e) }

// AuthenticateDevice confere a credencial "<device_id>.<segredo>" entregue no cadastro.
func (h *Hub) AuthenticateDevice(ctx context.Context, credential string) (*database.Device, error) {
	id, secret, _ := strings.Cut(credential, ".")
	deviceID, err := uuid.Parse(id)
	if err != nil {
		return nil, errDeviceCredential
	}
	device, err := h.store.GetDeviceByIDGlobal(ctx, deviceID)
	if errors.Is(err, database.ErrNotFound) {
		return nil, errDeviceCredential
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(device.SecretHash)) != 1 {
		return nil, errDeviceCredential
	}
	return device, nil
}

// enroll cria o terminal e devolve a credencial, que só existe em claro nesta resposta.
func (h *Hub) enroll(claims *auth.EnrollmentClaims, hostname string) (*database.Device, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()

	tenant, err := h.store.GetTenantByID(ctx, claims.TenantID)
	if err != nil {
		return nil, "", err
	}
	if tenant.Status != database.TenantStatusActive {
		return nil, "", enrollRefusal("empresa suspensa")
	}
	if n, err := h.store.CountDevicesByTenant(ctx, tenant.ID); err != nil {
		return nil, "", err
	} else if n >= tenant.MaxDevices {
		return nil, "", enrollRefusal("limite de terminais da empresa atingido")
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, "", err
	}
	secretHex := hex.EncodeToString(secret)
	device := &database.Device{
		TenantID:        tenant.ID,
		Hostname:        hostname,
		TerminalProfile: database.TerminalProfileCorporateManaged,
		SecretHash:      hashSecret(secretHex),
	}
	if claims.ClientCompanyID != uuid.Nil {
		company, err := h.store.GetClientCompanyByID(ctx, tenant.ID, claims.ClientCompanyID)
		if err != nil {
			return nil, "", err
		}
		if company.Status != database.ClientCompanyStatusActive {
			return nil, "", enrollRefusal("empresa-cliente suspensa")
		}
		device.TerminalProfile = database.TerminalProfileClientOnDemand
		device.ClientCompanyID = &company.ID
	}

	for range 5 { // o código é sorteado; repetir só se já existir no tenant
		device.AgentID = generateRandomAgentID()
		if err = h.store.CreateDevice(ctx, device); !errors.Is(err, database.ErrAlreadyExists) {
			break
		}
	}
	if err != nil {
		return nil, "", err
	}
	if _, err := h.auditMgr.RecordEvent(ctx, h.store, tenant.ID, audit.EventDeviceEnrolled, map[string]interface{}{
		"device_id":        device.ID.String(),
		"agent_id":         device.AgentID,
		"hostname":         hostname,
		"terminal_profile": device.TerminalProfile,
	}); err != nil {
		log.Printf("[Signaling] Falha ao auditar cadastro do terminal %s: %v", device.ID, err)
	}
	return device, device.ID.String() + "." + secretHex, nil
}

// deviceForUser devolve o terminal se o usuário puder controlá-lo.
func (h *Hub) deviceForUser(user *auth.JWTClaims, agentID string) (*database.Device, error) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()

	if database.IsPlatformProviderRole(user.Role) {
		return h.deviceForProvider(ctx, user, agentID)
	}
	device, err := h.store.GetDeviceByAgentID(ctx, user.TenantID, agentID)
	if err != nil {
		return nil, err
	}
	allowed := false
	switch role, _ := database.NormalizeRole(user.Role); role {
	case database.RoleCompanyAdmin:
		allowed = true
	case database.RoleInternalITSupport:
		allowed = device.TerminalProfile == database.TerminalProfileCorporateManaged
	case database.RoleSupportAgent:
		if device.TerminalProfile == database.TerminalProfileClientOnDemand && device.ClientCompanyID != nil {
			allowed, err = h.store.HasActivePortfolioAssignment(ctx, user.TenantID, user.UserID, *device.ClientCompanyID)
		}
	}
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, database.ErrNotFound
	}
	return device, nil
}

// deviceForProvider procura entre os terminais conectados um cuja empresa liberou o provedor.
// O provedor não tem tenant no token, e o mesmo código pode existir em mais de uma empresa.
// Vencer a liberação não derruba uma sessão já aberta; revogá-la derruba (CutUser).
func (h *Hub) deviceForProvider(ctx context.Context, user *auth.JWTClaims, agentID string) (*database.Device, error) {
	var candidates []*database.Device
	h.mu.RLock()
	for _, agent := range h.agents {
		if agent.ID == agentID {
			candidates = append(candidates, agent.Device)
		}
	}
	h.mu.RUnlock()

	for _, device := range candidates {
		grant, err := h.store.GetActiveBreakGlassGrant(ctx, device.TenantID, user.UserID, database.BreakGlassScopeSupportDiagnostics)
		if errors.Is(err, database.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, err := h.auditMgr.RecordEvent(ctx, h.store, device.TenantID, audit.EventBreakGlassAccess, map[string]interface{}{
			"grant_id":         grant.ID.String(),
			"provider_user_id": user.UserID.String(),
			"role":             user.Role,
			"scope":            grant.Scope,
			"agent_id":         agentID,
		}); err != nil {
			return nil, err
		}
		return device, nil
	}
	return nil, database.ErrNotFound
}

// touch grava a última presença do terminal e o que ele disse de si; falhar aqui não derruba a conexão.
func (h *Hub) touch(c *Client) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if err := h.store.TouchDevice(ctx, c.Device); err != nil {
		log.Printf("[Signaling] Falha ao atualizar presença do terminal %s: %v", c.Device.ID, err)
	}
}

// cleanVersion só deixa passar números e pontos: o texto vem do terminal e aparece no painel.
func cleanVersion(version string) string {
	if len(version) > 32 || strings.Trim(version, "0123456789.") != "" {
		return ""
	}
	return version
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// generateRandomAgentID gera um ID numérico de 9 dígitos no formato 123-456-789
func generateRandomAgentID() string {
	n1, _ := rand.Int(rand.Reader, big.NewInt(900))
	n2, _ := rand.Int(rand.Reader, big.NewInt(900))
	n3, _ := rand.Int(rand.Reader, big.NewInt(900))
	return fmt.Sprintf("%03d-%03d-%03d", n1.Int64()+100, n2.Int64()+100, n3.Int64()+100)
}
