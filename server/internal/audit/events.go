package audit

import (
	"context"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/database"
)

// Tipos canônicos de evento da cadeia forense (Módulo 01).
const (
	EventAuthLogin            = "AUTH_LOGIN"
	EventUserCreated          = "USER_CREATED"
	EventUserBlocked          = "USER_BLOCKED"
	EventUserUnblocked        = "USER_UNBLOCKED"
	EventUserRoleChanged      = "USER_ROLE_CHANGED"
	EventUserPasswordChanged  = "USER_PASSWORD_CHANGED"
	EventUserPasswordReset    = "USER_PASSWORD_RESET"
	EventClientCompanyCreated = "CLIENT_COMPANY_CREATED"
	EventClientCompanyUpdated = "CLIENT_COMPANY_UPDATED"
	EventPortfolioAssigned    = "PORTFOLIO_ASSIGNED"
	EventPortfolioRevoked     = "PORTFOLIO_REVOKED"
	EventBreakGlassGranted    = "PROVIDER_BREAK_GLASS_GRANTED"
	EventBreakGlassRevoked    = "PROVIDER_BREAK_GLASS_REVOKED"
	EventBreakGlassAccess     = "PROVIDER_BREAK_GLASS_ACCESS"
	EventEnrollmentIssued     = "ENROLLMENT_LINK_ISSUED"
	EventDeviceEnrolled       = "DEVICE_ENROLLED"
	EventTicketCreated        = "TICKET_CREATED"
	EventSessionStarted       = "SESSION_STARTED"
	EventSessionEnded         = "SESSION_ENDED"
	EventFileTransfer         = "FILE_TRANSFER"
	EventAssistantShared      = "ASSISTANT_SHARED"
	EventSupportButton        = "SUPPORT_BUTTON_CHANGED"
)

// RecordEvent cria e persiste atomicamente o próximo elo da cadeia de auditoria do tenant,
// eliminando condições de corrida em sequence_number.
func (m *Manager) RecordEvent(
	ctx context.Context,
	store database.Store,
	tenantID uuid.UUID,
	eventType string,
	details map[string]interface{},
) (*database.AuditEvent, error) {
	return store.AppendAuditEventAtomic(ctx, tenantID, func(lastEvent *database.AuditEvent) (*database.AuditEvent, error) {
		return m.CreateAuditEvent(tenantID, lastEvent, eventType, details, time.Now().UTC())
	})
}
