package database

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

var (
	ErrNotFound       = errors.New("recurso não encontrado")
	ErrAlreadyExists  = errors.New("recurso já cadastrado")
	ErrTenantMismatch = errors.New("acesso negado: violação de isolamento por tenant")
	ErrInvalidScope   = errors.New("configuração inválida de perfil de terminal ou empresa-cliente")
	ErrStaleActor     = errors.New("quem pediu a mudança não pode mais fazê-la")
)

// Store define o contrato de persistência de dados do VeloDesk v2.1.
type Store interface {
	// Tenants
	CreateTenant(ctx context.Context, tenant *Tenant) error
	GetTenantByID(ctx context.Context, id uuid.UUID) (*Tenant, error)
	GetTenantBySlug(ctx context.Context, slug string) (*Tenant, error)
	UpdateTenant(ctx context.Context, tenant *Tenant) error
	ListTenants(ctx context.Context) ([]Tenant, error)
	CountDevicesByTenant(ctx context.Context, tenantID uuid.UUID) (int, error)

	// Client Companies (Empresas-clientes atendidas pelo Tenant)
	CreateClientCompany(ctx context.Context, cc *ClientCompany) error
	GetClientCompanyByID(ctx context.Context, tenantID, clientCompanyID uuid.UUID) (*ClientCompany, error)
	UpdateClientCompany(ctx context.Context, cc *ClientCompany) error
	ListClientCompanies(ctx context.Context, tenantID uuid.UUID) ([]ClientCompany, error)

	// Portfolio Assignments (Carteira N:N SUPPORT_AGENT <-> ClientCompany)
	AssignPortfolio(ctx context.Context, assignment *PortfolioAssignment) error
	RevokePortfolio(ctx context.Context, tenantID, assignmentID uuid.UUID) error
	ListPortfolioAssignments(ctx context.Context, tenantID uuid.UUID, userID *uuid.UUID) ([]PortfolioAssignment, error)
	ListAllowedClientCompanyIDs(ctx context.Context, tenantID, userID uuid.UUID) ([]uuid.UUID, error)
	HasActivePortfolioAssignment(ctx context.Context, tenantID, userID, clientCompanyID uuid.UUID) (bool, error)

	// Provider Break-Glass Grants (Governança LGPD)
	CreateBreakGlassGrant(ctx context.Context, grant *ProviderBreakGlassGrant) error
	GetActiveBreakGlassGrant(ctx context.Context, tenantID, providerUserID uuid.UUID, scope string) (*ProviderBreakGlassGrant, error)
	ListBreakGlassGrants(ctx context.Context, tenantID uuid.UUID) ([]ProviderBreakGlassGrant, error)
	RevokeBreakGlassGrant(ctx context.Context, tenantID, grantID uuid.UUID) error

	// Users (isolados por tenant e provedores globais)
	CreateUser(ctx context.Context, user *User) error
	GetUserByEmail(ctx context.Context, tenantID uuid.UUID, email string) (*User, error)
	GetUserByEmailGlobal(ctx context.Context, email string) (*User, error)
	GetUserByID(ctx context.Context, tenantID, userID uuid.UUID) (*User, error)
	GetUserByIDGlobal(ctx context.Context, userID uuid.UUID) (*User, error)
	ChangeUserAccess(ctx context.Context, change AccessChange) error
	ListUsers(ctx context.Context, tenantID uuid.UUID) ([]User, error)
	ListAllUsers(ctx context.Context) ([]User, error)
	CountUsers(ctx context.Context) (int, error)

	// Device Groups & Tags
	CreateDeviceGroup(ctx context.Context, group *DeviceGroup) error
	ListDeviceGroups(ctx context.Context, tenantID uuid.UUID) ([]DeviceGroup, error)
	CreateTag(ctx context.Context, tag *Tag) error
	ListTags(ctx context.Context, tenantID uuid.UUID) ([]Tag, error)

	// Devices
	CreateDevice(ctx context.Context, device *Device) error
	TouchDevice(ctx context.Context, tenantID, deviceID uuid.UUID, hostname string) error
	GetDeviceByIDGlobal(ctx context.Context, deviceID uuid.UUID) (*Device, error)
	GetDeviceByID(ctx context.Context, tenantID, deviceID uuid.UUID) (*Device, error)
	GetDeviceByAgentID(ctx context.Context, tenantID uuid.UUID, agentID string) (*Device, error)
	ListDevices(ctx context.Context, tenantID uuid.UUID) ([]Device, error)
	AssignDeviceTag(ctx context.Context, tenantID, deviceID, tagID uuid.UUID) error

	// Tickets & Chat Helpdesk
	CreateTicket(ctx context.Context, ticket *Ticket) error
	GetTicketByID(ctx context.Context, tenantID, ticketID uuid.UUID) (*Ticket, error)
	UpdateTicketStatus(ctx context.Context, tenantID, ticketID uuid.UUID, status string) error
	ListTickets(ctx context.Context, tenantID uuid.UUID) ([]Ticket, error)
	AddTicketMessage(ctx context.Context, msg *TicketMessage) error
	ListTicketMessages(ctx context.Context, tenantID, ticketID uuid.UUID) ([]TicketMessage, error)

	// Sessions & File Transfers
	CreateSession(ctx context.Context, session *SessionLog) error
	GetSessionBySessionID(ctx context.Context, tenantID uuid.UUID, sessionID string) (*SessionLog, error)
	CloseSession(ctx context.Context, tenantID uuid.UUID, sessionID string, status string, durationSeconds int) error
	ListSessions(ctx context.Context, tenantID uuid.UUID) ([]SessionLog, error)
	CreateFileTransfer(ctx context.Context, ft *FileTransfer) error
	ListFileTransfers(ctx context.Context, tenantID uuid.UUID, sessionID string) ([]FileTransfer, error)

	// Audit Trail Tamper-Evident (serializado atomicamente por tenant)
	AppendAuditEvent(ctx context.Context, event *AuditEvent) error
	AppendAuditEventAtomic(ctx context.Context, tenantID uuid.UUID, builder func(lastEvent *AuditEvent) (*AuditEvent, error)) (*AuditEvent, error)
	ListAuditEvents(ctx context.Context, tenantID uuid.UUID) ([]AuditEvent, error)
	GetLastAuditEvent(ctx context.Context, tenantID uuid.UUID) (*AuditEvent, error)
}
