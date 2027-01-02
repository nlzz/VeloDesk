package database

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Papéis canônicos do VeloDesk (Módulo 01 — Single-Role Policy).
const (
	RolePlatformProvider  = "PLATFORM_PROVIDER"
	RoleCompanyAdmin      = "COMPANY_ADMIN"
	RoleInternalITSupport = "INTERNAL_IT_SUPPORT"
	RoleSupportAgent      = "SUPPORT_AGENT"
	RoleCorporateAuditor  = "CORPORATE_AUDITOR"

	// Constantes legadas mantidas apenas para compatibilidade de leitura/migração.
	RoleSuperAdmin           = "SUPERADMIN"
	RoleLegacySuperAdmin     = "SUPER_ADMIN"
	RoleAdmin                = "ADMIN"
	RoleTechnician           = "TECHNICIAN"
	RoleTechUnattended       = "TECH_UNATTENDED"
	RoleTechAttended         = "TECH_ATTENDED"
	RoleAuditor              = "AUDITOR"
	RoleLegacyTechUnattended = "TECH_UNATTENDED"
	RoleLegacyTechAttended   = "TECH_ATTENDED"
	RoleLegacyAuditor        = "AUDITOR"
)

// Perfis obrigatórios de terminal.
const (
	TerminalProfileClientOnDemand   = "CLIENT_ON_DEMAND"
	TerminalProfileCorporateManaged = "CORPORATE_MANAGED"
)

// Políticas padrão de consentimento local para empresas-clientes (CLIENT_ON_DEMAND).
const (
	ConsentPolicyCodeOnly      = "CODE_ONLY"
	ConsentPolicySwitchOnly    = "SWITCH_ONLY"
	ConsentPolicySwitchAndCode = "SWITCH_AND_CODE"
)

// Constantes de status para Tenant, Usuário, Empresa-Cliente e Carteira.
const (
	TenantStatusActive  = "ACTIVE"
	TenantStatusBlocked = "BLOCKED"

	UserStatusActive  = "ACTIVE"
	UserStatusBlocked = "BLOCKED"

	ClientCompanyStatusActive    = "ACTIVE"
	ClientCompanyStatusSuspended = "SUSPENDED"

	PortfolioStatusActive  = "ACTIVE"
	PortfolioStatusRevoked = "REVOKED"
)

// Escopos de Break-Glass Auditado para PLATFORM_PROVIDER.
const (
	BreakGlassScopeSupportDiagnostics   = "SUPPORT_DIAGNOSTICS"
	BreakGlassScopeAuditInspection      = "AUDIT_INSPECTION"
	BreakGlassScopeMonitoringInspection = "MONITORING_INSPECTION"
)

// Ticket status constants
const (
	TicketPending    = "PENDING"
	TicketInProgress = "IN_PROGRESS"
	TicketResolved   = "RESOLVED"
)

// File transfer direction constants
const (
	TransferAgentToViewer = "AGENT_TO_VIEWER"
	TransferViewerToAgent = "VIEWER_TO_AGENT"
)

// NormalizeRole converte aliases legados nos 5 papéis canônicos.
// Retorna (papelCanônico, true) ou ("", false) para valores desconhecidos (fail-closed).
func NormalizeRole(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case RolePlatformProvider, RoleSuperAdmin, RoleLegacySuperAdmin:
		return RolePlatformProvider, true
	case RoleCompanyAdmin, RoleAdmin:
		return RoleCompanyAdmin, true
	case RoleInternalITSupport:
		return RoleInternalITSupport, true
	case RoleSupportAgent, RoleTechnician, RoleTechAttended, RoleTechUnattended:
		return RoleSupportAgent, true
	case RoleCorporateAuditor, RoleAuditor:
		return RoleCorporateAuditor, true
	default:
		return "", false
	}
}

// IsPlatformProviderRole indica se o papel representa o provedor global da plataforma.
func IsPlatformProviderRole(role string) bool {
	norm, ok := NormalizeRole(role)
	return ok && norm == RolePlatformProvider
}

// IsCompanyAdminRole indica se o papel representa a gerência da empresa contratante.
func IsCompanyAdminRole(role string) bool {
	norm, ok := NormalizeRole(role)
	return ok && norm == RoleCompanyAdmin
}

// IsSupportAgentRole indica se o papel representa funcionário de atendimento a clientes externos.
func IsSupportAgentRole(role string) bool {
	norm, ok := NormalizeRole(role)
	return ok && norm == RoleSupportAgent
}

// IsInternalITSupportRole indica se o papel representa suporte técnico interno corporativo.
func IsInternalITSupportRole(role string) bool {
	norm, ok := NormalizeRole(role)
	return ok && norm == RoleInternalITSupport
}

// IsCorporateAuditorRole indica se o papel representa auditor corporativo (somente leitura).
func IsCorporateAuditorRole(role string) bool {
	norm, ok := NormalizeRole(role)
	return ok && norm == RoleCorporateAuditor
}

// IsValidTerminalProfile valida os perfis aceitos de terminal.
func IsValidTerminalProfile(profile string) bool {
	return profile == TerminalProfileClientOnDemand || profile == TerminalProfileCorporateManaged
}

// IsValidConsentPolicy valida a política padrão de consentimento da empresa-cliente.
func IsValidConsentPolicy(policy string) bool {
	return policy == ConsentPolicyCodeOnly ||
		policy == ConsentPolicySwitchOnly ||
		policy == ConsentPolicySwitchAndCode
}

// IsValidBreakGlassScope valida o escopo de concessão break-glass.
func IsValidBreakGlassScope(scope string) bool {
	return scope == BreakGlassScopeSupportDiagnostics ||
		scope == BreakGlassScopeAuditInspection ||
		scope == BreakGlassScopeMonitoringInspection
}

// Tenant representa a entidade isolada da empresa contratante SaaS.
type Tenant struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Slug         string    `json:"slug"`
	LogoURL      string    `json:"logo_url"`
	PrimaryColor string    `json:"primary_color"`
	MaxDevices   int       `json:"max_devices"`
	Status       string    `json:"status"` // ACTIVE, BLOCKED
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	DeviceCount  int       `json:"device_count,omitempty"`
	// SupportDisabled esconde o botão "Chamar o suporte" dos computadores internos
	SupportDisabled bool `json:"-"`
}

// ClientCompany representa uma empresa-cliente final atendida por um Tenant.
type ClientCompany struct {
	ID                   uuid.UUID `json:"id"`
	TenantID             uuid.UUID `json:"tenant_id"`
	Name                 string    `json:"name"`
	Slug                 string    `json:"slug"`
	DocumentNumber       string    `json:"document_number,omitempty"`
	DefaultConsentPolicy string    `json:"default_consent_policy"` // CODE_ONLY, SWITCH_ONLY, SWITCH_AND_CODE
	Status               string    `json:"status"`                 // ACTIVE, SUSPENDED
	SupportDisabled      bool      `json:"-"`                      // esconde o botão "Chamar o suporte"
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// PortfolioAssignment vincula um SUPPORT_AGENT a uma ClientCompany do mesmo Tenant.
type PortfolioAssignment struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	UserID          uuid.UUID  `json:"user_id"`
	ClientCompanyID uuid.UUID  `json:"client_company_id"`
	AssignedBy      *uuid.UUID `json:"assigned_by,omitempty"`
	Status          string     `json:"status"` // ACTIVE, REVOKED
	CreatedAt       time.Time  `json:"created_at"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
}

// ProviderBreakGlassGrant registra concessão temporária e auditada ao PLATFORM_PROVIDER.
type ProviderBreakGlassGrant struct {
	ID               uuid.UUID  `json:"id"`
	TenantID         uuid.UUID  `json:"tenant_id"`
	ProviderUserID   uuid.UUID  `json:"provider_user_id"`
	ApprovedByUserID uuid.UUID  `json:"approved_by_user_id"`
	Scope            string     `json:"scope"` // SUPPORT_DIAGNOSTICS, AUDIT_INSPECTION, MONITORING_INSPECTION
	Reason           string     `json:"reason"`
	ExpiresAt        time.Time  `json:"expires_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

// User representa um operador, auditor ou administrador.
// PLATFORM_PROVIDER possui TenantID == uuid.Nil (NULL no SQL).
type User struct {
	ID           uuid.UUID `json:"id"`
	TenantID     uuid.UUID `json:"tenant_id"`
	Name         string    `json:"name"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	Status       string    `json:"status,omitempty"` // ACTIVE, BLOCKED
	MFASecret    string    `json:"-"`
	// TokenVersion sobe a cada mudança de acesso e invalida os logins anteriores.
	TokenVersion int `json:"-"`
	// ProvisionalUntil só existe enquanto a senha provisória não foi trocada.
	ProvisionalUntil *time.Time `json:"provisional_until,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// AccessChange muda papel, status ou senha de um usuário e invalida os logins dele. Campo vazio não muda.
type AccessChange struct {
	TenantID uuid.UUID // uuid.Nil: só alcança o master
	TargetID uuid.UUID
	// ActorID é quem pede. Com ele, a mudança só vale se o login do autor ainda valer e,
	// quando o alvo é outra pessoa, se ele ainda for gerente.
	ActorID      uuid.UUID
	ActorVersion int
	Status       string
	Role         string
	PasswordHash string
	// ProvisionalUntil acompanha PasswordHash: nil torna a senha definitiva.
	ProvisionalUntil *time.Time
}

// allows confere, com as linhas travadas, se o autor ainda pode fazer a mudança.
func (c AccessChange) allows(actor User) bool {
	return actor.Status == UserStatusActive && actor.TokenVersion == c.ActorVersion &&
		(c.ActorID == c.TargetID || IsCompanyAdminRole(actor.Role))
}

// DeviceGroup organiza hierarquicamente as máquinas com escopo de perfil/carteira.
type DeviceGroup struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	Name            string     `json:"name"`
	ParentID        *uuid.UUID `json:"parent_id,omitempty"`
	TerminalProfile string     `json:"terminal_profile,omitempty"`
	ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

// Tag permite etiquetar dispositivos com escopo de perfil/carteira.
type Tag struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	Name            string     `json:"name"`
	ColorHex        string     `json:"color_hex"`
	TerminalProfile string     `json:"terminal_profile,omitempty"`
	ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

// Device representa uma máquina remota registrada no Tenant.
type Device struct {
	ID                     uuid.UUID  `json:"id"`
	TenantID               uuid.UUID  `json:"tenant_id"`
	GroupID                *uuid.UUID `json:"group_id,omitempty"`
	AgentID                string     `json:"agent_id"`
	Hostname               string     `json:"hostname"`
	OSInfo                 string     `json:"os_info"`
	Status                 string     `json:"status"` // ONLINE, OFFLINE, BUSY
	TerminalProfile        string     `json:"terminal_profile"`
	ClientCompanyID        *uuid.UUID `json:"client_company_id,omitempty"`
	AssignedEmployeeUserID *uuid.UUID `json:"assigned_employee_user_id,omitempty"`
	LastSeen               time.Time  `json:"last_seen"`
	AgentVersion           string     `json:"agent_version,omitempty"`
	Goodbye                string     `json:"goodbye,omitempty"` // por que saiu; vazio = sumiu sem avisar
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
	Tags                   []Tag      `json:"tags,omitempty"`
	SecretHash             string     `json:"-"` // SHA-256 da credencial; vazio = não pode conectar
}

// Ticket representa um chamado de suporte aberto pelo cliente ou colaborador.
type Ticket struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	DeviceID        *uuid.UUID `json:"device_id,omitempty"`
	AgentID         string     `json:"agent_id,omitempty"`
	TerminalProfile string     `json:"terminal_profile"`
	ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
	RequesterName   string     `json:"requester_name"`
	Subject         string     `json:"subject"`
	Status          string     `json:"status"` // PENDING, IN_PROGRESS, RESOLVED
	ScreenshotData  string     `json:"screenshot_data,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// TicketMessage é uma mensagem trocada no chat do chamado.
type TicketMessage struct {
	ID         uuid.UUID `json:"id"`
	TenantID   uuid.UUID `json:"tenant_id"`
	TicketID   uuid.UUID `json:"ticket_id"`
	SenderType string    `json:"sender_type"` // USER, TECH
	SenderName string    `json:"sender_name"`
	Message    string    `json:"message"`
	CreatedAt  time.Time `json:"created_at"`
}

// SessionLog registra auditoria forense de sessões de acesso remoto.
type SessionLog struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	SessionID       string     `json:"session_id"`
	AgentID         string     `json:"agent_id"`
	TerminalProfile string     `json:"terminal_profile"`
	ClientCompanyID *uuid.UUID `json:"client_company_id,omitempty"`
	TechUserID      *uuid.UUID `json:"tech_user_id,omitempty"`
	TechName        string     `json:"tech_name,omitempty"`
	Status          string     `json:"status"` // ACTIVE, CLOSED, TERMINATED_BY_USER
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	DurationSeconds int        `json:"duration_seconds"`
}

// FileTransfer registra transferências de arquivos com hash forense.
type FileTransfer struct {
	ID         uuid.UUID `json:"id"`
	TenantID   uuid.UUID `json:"tenant_id"`
	SessionID  string    `json:"session_id"`
	Filename   string    `json:"filename"`
	FileSize   int64     `json:"file_size"`
	SHA256Hash string    `json:"sha256_hash"`
	Direction  string    `json:"direction"` // AGENT_TO_VIEWER, VIEWER_TO_AGENT
	Status     string    `json:"status"`    // PENDING, QUARANTINED, COMPLETED, BLOCKED_AMSI
	CreatedAt  time.Time `json:"created_at"`
}

// AuditEvent compõe a cadeia criptográfica Tamper-Evident.
type AuditEvent struct {
	ID                uuid.UUID              `json:"id"`
	TenantID          uuid.UUID              `json:"tenant_id"`
	SequenceNumber    int64                  `json:"sequence_number"`
	PreviousEventHash string                 `json:"previous_event_hash"`
	PayloadHash       string                 `json:"payload_hash"`
	HMACSHA256        string                 `json:"hmac_sha256"`
	EventType         string                 `json:"event_type"`
	Details           map[string]interface{} `json:"details"`
	CreatedAt         time.Time              `json:"created_at"`
}
