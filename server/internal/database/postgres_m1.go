package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Client Companies (Empresas-clientes atendidas pelo Tenant)
func (p *PostgresStore) CreateClientCompany(ctx context.Context, cc *ClientCompany) error {
	if cc.TenantID == uuid.Nil {
		return ErrInvalidScope
	}
	if cc.ID == uuid.Nil {
		cc.ID = uuid.New()
	}
	cc.Name = strings.TrimSpace(cc.Name)
	cc.Slug = strings.ToLower(strings.TrimSpace(cc.Slug))
	if cc.DefaultConsentPolicy == "" {
		cc.DefaultConsentPolicy = ConsentPolicySwitchAndCode
	}
	if !IsValidConsentPolicy(cc.DefaultConsentPolicy) {
		return ErrInvalidScope
	}
	if cc.Status == "" {
		cc.Status = ClientCompanyStatusActive
	}
	now := time.Now().UTC()
	cc.CreatedAt = now
	cc.UpdatedAt = now

	return p.WithTenantTx(ctx, cc.TenantID, func(tx *sql.Tx) error {
		query := `
			INSERT INTO client_companies (id, tenant_id, name, slug, document_number, default_consent_policy, status, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		`
		_, err := tx.ExecContext(ctx, query,
			cc.ID, cc.TenantID, cc.Name, cc.Slug, cc.DocumentNumber, cc.DefaultConsentPolicy, cc.Status, cc.CreatedAt, cc.UpdatedAt,
		)
		return orExists(err)
	})
}

func (p *PostgresStore) GetClientCompanyByID(ctx context.Context, tenantID, clientCompanyID uuid.UUID) (*ClientCompany, error) {
	var cc ClientCompany
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		query := `
			SELECT id, tenant_id, name, slug, COALESCE(document_number, ''), default_consent_policy, status, support_disabled, created_at, updated_at
			FROM client_companies WHERE id = $1
		`
		return tx.QueryRowContext(ctx, query, clientCompanyID).Scan(
			&cc.ID, &cc.TenantID, &cc.Name, &cc.Slug, &cc.DocumentNumber, &cc.DefaultConsentPolicy, &cc.Status, &cc.SupportDisabled, &cc.CreatedAt, &cc.UpdatedAt,
		)
	})
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &cc, nil
}

func (p *PostgresStore) UpdateClientCompany(ctx context.Context, cc *ClientCompany) error {
	if cc.DefaultConsentPolicy != "" && !IsValidConsentPolicy(cc.DefaultConsentPolicy) {
		return ErrInvalidScope
	}
	cc.UpdatedAt = time.Now().UTC()
	return p.WithTenantTx(ctx, cc.TenantID, func(tx *sql.Tx) error {
		query := `
			UPDATE client_companies
			SET name = $2, slug = $3, document_number = $4, default_consent_policy = $5, status = $6, updated_at = $7, support_disabled = $8
			WHERE id = $1
		`
		res, err := tx.ExecContext(ctx, query,
			cc.ID, strings.TrimSpace(cc.Name), strings.ToLower(strings.TrimSpace(cc.Slug)),
			cc.DocumentNumber, cc.DefaultConsentPolicy, strings.ToUpper(cc.Status), cc.UpdatedAt, cc.SupportDisabled,
		)
		if err != nil {
			return orExists(err)
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (p *PostgresStore) ListClientCompanies(ctx context.Context, tenantID uuid.UUID) ([]ClientCompany, error) {
	var list []ClientCompany
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		query := `
			SELECT id, tenant_id, name, slug, COALESCE(document_number, ''), default_consent_policy, status, support_disabled, created_at, updated_at
			FROM client_companies ORDER BY name ASC
		`
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var cc ClientCompany
			if err := rows.Scan(&cc.ID, &cc.TenantID, &cc.Name, &cc.Slug, &cc.DocumentNumber, &cc.DefaultConsentPolicy, &cc.Status, &cc.SupportDisabled, &cc.CreatedAt, &cc.UpdatedAt); err != nil {
				return err
			}
			list = append(list, cc)
		}
		return rows.Err()
	})
	return list, err
}

// Portfolio Assignments
func (p *PostgresStore) AssignPortfolio(ctx context.Context, assignment *PortfolioAssignment) error {
	if assignment.ID == uuid.Nil {
		assignment.ID = uuid.New()
	}
	assignment.Status = PortfolioStatusActive
	assignment.CreatedAt = time.Now().UTC()
	assignment.RevokedAt = nil

	return p.WithTenantTx(ctx, assignment.TenantID, func(tx *sql.Tx) error {
		var role string
		if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1`, assignment.UserID).Scan(&role); err != nil {
			if err == sql.ErrNoRows {
				return ErrNotFound
			}
			return err
		}
		if !IsSupportAgentRole(role) {
			return ErrInvalidScope
		}

		query := `
			INSERT INTO portfolio_assignments (id, tenant_id, user_id, client_company_id, assigned_by, status, created_at, revoked_at)
			VALUES ($1, $2, $3, $4, $5, 'ACTIVE', $6, NULL)
			ON CONFLICT (tenant_id, user_id, client_company_id) DO UPDATE SET
				status = 'ACTIVE',
				assigned_by = EXCLUDED.assigned_by,
				revoked_at = NULL
			RETURNING id, status, created_at, revoked_at
		`
		return tx.QueryRowContext(ctx, query,
			assignment.ID, assignment.TenantID, assignment.UserID, assignment.ClientCompanyID, assignment.AssignedBy, assignment.CreatedAt,
		).Scan(&assignment.ID, &assignment.Status, &assignment.CreatedAt, &assignment.RevokedAt)
	})
}

func (p *PostgresStore) RevokePortfolio(ctx context.Context, tenantID, assignmentID uuid.UUID) error {
	return p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		query := `UPDATE portfolio_assignments SET status = 'REVOKED', revoked_at = NOW() WHERE id = $1`
		res, err := tx.ExecContext(ctx, query, assignmentID)
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (p *PostgresStore) ListPortfolioAssignments(ctx context.Context, tenantID uuid.UUID, userID *uuid.UUID) ([]PortfolioAssignment, error) {
	var list []PortfolioAssignment
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		var rows *sql.Rows
		var err error
		if userID != nil && *userID != uuid.Nil {
			rows, err = tx.QueryContext(ctx, `
				SELECT id, tenant_id, user_id, client_company_id, assigned_by, status, created_at, revoked_at
				FROM portfolio_assignments WHERE user_id = $1 ORDER BY created_at DESC
			`, *userID)
		} else {
			rows, err = tx.QueryContext(ctx, `
				SELECT id, tenant_id, user_id, client_company_id, assigned_by, status, created_at, revoked_at
				FROM portfolio_assignments ORDER BY created_at DESC
			`)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var pa PortfolioAssignment
			if err := rows.Scan(&pa.ID, &pa.TenantID, &pa.UserID, &pa.ClientCompanyID, &pa.AssignedBy, &pa.Status, &pa.CreatedAt, &pa.RevokedAt); err != nil {
				return err
			}
			list = append(list, pa)
		}
		return rows.Err()
	})
	return list, err
}

func (p *PostgresStore) ListAllowedClientCompanyIDs(ctx context.Context, tenantID, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT client_company_id FROM portfolio_assignments
			WHERE user_id = $1 AND status = 'ACTIVE'
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}

func (p *PostgresStore) HasActivePortfolioAssignment(ctx context.Context, tenantID, userID, clientCompanyID uuid.UUID) (bool, error) {
	var exists bool
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM portfolio_assignments
				WHERE user_id = $1 AND client_company_id = $2 AND status = 'ACTIVE'
			)
		`, userID, clientCompanyID).Scan(&exists)
	})
	return exists, err
}

// Provider Break-Glass Grants
func (p *PostgresStore) CreateBreakGlassGrant(ctx context.Context, grant *ProviderBreakGlassGrant) error {
	if grant.TenantID == uuid.Nil || !IsValidBreakGlassScope(grant.Scope) {
		return ErrInvalidScope
	}
	if grant.ID == uuid.Nil {
		grant.ID = uuid.New()
	}
	grant.CreatedAt = time.Now().UTC()

	return p.WithTenantTx(ctx, grant.TenantID, func(tx *sql.Tx) error {
		query := `
			INSERT INTO provider_break_glass_grants (id, tenant_id, provider_user_id, approved_by_user_id, scope, reason, expires_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`
		_, err := tx.ExecContext(ctx, query,
			grant.ID, grant.TenantID, grant.ProviderUserID, grant.ApprovedByUserID, grant.Scope, grant.Reason, grant.ExpiresAt, grant.CreatedAt,
		)
		return err
	})
}

func (p *PostgresStore) GetActiveBreakGlassGrant(ctx context.Context, tenantID, providerUserID uuid.UUID, scope string) (*ProviderBreakGlassGrant, error) {
	var g ProviderBreakGlassGrant
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		query := `
			SELECT id, tenant_id, provider_user_id, approved_by_user_id, scope, reason, expires_at, revoked_at, created_at
			FROM provider_break_glass_grants
			WHERE provider_user_id = $1 AND scope = $2 AND revoked_at IS NULL AND expires_at > NOW()
			ORDER BY expires_at DESC LIMIT 1
		`
		return tx.QueryRowContext(ctx, query, providerUserID, scope).Scan(
			&g.ID, &g.TenantID, &g.ProviderUserID, &g.ApprovedByUserID, &g.Scope, &g.Reason, &g.ExpiresAt, &g.RevokedAt, &g.CreatedAt,
		)
	})
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &g, nil
}

func (p *PostgresStore) ListBreakGlassGrants(ctx context.Context, tenantID uuid.UUID) ([]ProviderBreakGlassGrant, error) {
	var list []ProviderBreakGlassGrant
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, tenant_id, provider_user_id, approved_by_user_id, scope, reason, expires_at, revoked_at, created_at
			FROM provider_break_glass_grants ORDER BY created_at DESC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g ProviderBreakGlassGrant
			if err := rows.Scan(&g.ID, &g.TenantID, &g.ProviderUserID, &g.ApprovedByUserID, &g.Scope, &g.Reason, &g.ExpiresAt, &g.RevokedAt, &g.CreatedAt); err != nil {
				return err
			}
			list = append(list, g)
		}
		return rows.Err()
	})
	return list, err
}

func (p *PostgresStore) RevokeBreakGlassGrant(ctx context.Context, tenantID, grantID uuid.UUID) error {
	return p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE provider_break_glass_grants SET revoked_at = NOW() WHERE id = $1`, grantID)
		if err != nil {
			return err
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ChangeUserAccess aplica uma mudança de acesso; ver AccessChange.
func (p *PostgresStore) ChangeUserAccess(ctx context.Context, c AccessChange) error {
	if c.TenantID != uuid.Nil {
		return p.WithTenantTx(ctx, c.TenantID, func(tx *sql.Tx) error { return changeUserAccess(ctx, tx, c) })
	}
	// O master não tem empresa: nenhum tenant do RLS alcança a linha dele.
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := changeUserAccess(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

func changeUserAccess(ctx context.Context, tx *sql.Tx, c AccessChange) error {
	tenant := uuid.NullUUID{UUID: c.TenantID, Valid: c.TenantID != uuid.Nil}
	// Trava autor e alvo sempre na mesma ordem: de dois bloqueios cruzados, o segundo já lê o primeiro.
	rows, err := tx.QueryContext(ctx, `SELECT `+userColumns+` FROM users
		WHERE id IN ($1, $2) AND tenant_id IS NOT DISTINCT FROM $3 ORDER BY id FOR UPDATE`, c.TargetID, c.ActorID, tenant)
	if err != nil {
		return err
	}
	users, err := scanUsers(rows)
	if err != nil {
		return err
	}
	found, allowed := false, c.ActorID == uuid.Nil
	for _, u := range users {
		found = found || u.ID == c.TargetID
		allowed = allowed || (u.ID == c.ActorID && c.allows(u))
	}
	if !found {
		return ErrNotFound
	}
	if !allowed {
		return ErrStaleActor
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET
			status = COALESCE(NULLIF($2::text, ''), status),
			role = COALESCE(NULLIF($3::text, ''), role),
			password_hash = COALESCE(NULLIF($4::text, ''), password_hash),
			provisional_until = CASE WHEN $4::text = '' THEN provisional_until ELSE $5::timestamptz END,
			token_version = token_version + 1,
			updated_at = NOW()
		WHERE id = $1
	`, c.TargetID, c.Status, c.Role, c.PasswordHash, c.ProvisionalUntil); err != nil {
		return err
	}
	if c.Role != "" && !IsSupportAgentRole(c.Role) {
		_, err = tx.ExecContext(ctx, `UPDATE portfolio_assignments SET status = 'REVOKED', revoked_at = NOW() WHERE user_id = $1 AND status = 'ACTIVE'`, c.TargetID)
	}
	return err
}

// AppendAuditEventAtomic serializa leitura e inserção na cadeia por tenant via advisory lock transacional.
func (p *PostgresStore) AppendAuditEventAtomic(ctx context.Context, tenantID uuid.UUID, builder func(lastEvent *AuditEvent) (*AuditEvent, error)) (*AuditEvent, error) {
	var created *AuditEvent
	err := p.WithTenantTx(ctx, tenantID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, tenantID.String()); err != nil {
			return fmt.Errorf("falha ao adquirir lock da cadeia de auditoria: %w", err)
		}

		var last *AuditEvent
		var e AuditEvent
		var detailsJSON []byte
		err := tx.QueryRowContext(ctx, `
			SELECT id, tenant_id, sequence_number, previous_event_hash, payload_hash, hmac_sha256, event_type, details, created_at
			FROM audit_events ORDER BY sequence_number DESC LIMIT 1
		`).Scan(&e.ID, &e.TenantID, &e.SequenceNumber, &e.PreviousEventHash, &e.PayloadHash, &e.HMACSHA256, &e.EventType, &detailsJSON, &e.CreatedAt)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			if len(detailsJSON) > 0 {
				_ = json.Unmarshal(detailsJSON, &e.Details)
			}
			last = &e
		}

		next, err := builder(last)
		if err != nil {
			return err
		}
		if next.ID == uuid.Nil {
			next.ID = uuid.New()
		}
		nextDetails, err := json.Marshal(next.Details)
		if err != nil {
			return fmt.Errorf("falha ao serializar detalhes do evento: %w", err)
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO audit_events (id, tenant_id, sequence_number, previous_event_hash, payload_hash, hmac_sha256, event_type, details, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		`, next.ID, next.TenantID, next.SequenceNumber, next.PreviousEventHash, next.PayloadHash, next.HMACSHA256, next.EventType, nextDetails, next.CreatedAt)
		if err != nil {
			return err
		}
		created = next
		return nil
	})
	return created, err
}
