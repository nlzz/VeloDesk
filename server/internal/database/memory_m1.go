package database

import (
	"cmp"
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Client Companies (Empresas-clientes atendidas pelo Tenant)
func (s *MemoryStore) CreateClientCompany(ctx context.Context, cc *ClientCompany) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if cc.TenantID == uuid.Nil {
		return ErrInvalidScope
	}
	slug := strings.ToLower(strings.TrimSpace(cc.Slug))
	name := strings.TrimSpace(cc.Name)
	for _, existing := range s.clientCompanies {
		if existing.TenantID == cc.TenantID &&
			(strings.EqualFold(existing.Slug, slug) || strings.EqualFold(existing.Name, name)) {
			return ErrAlreadyExists
		}
	}

	if cc.ID == uuid.Nil {
		cc.ID = uuid.New()
	}
	cc.Name = name
	cc.Slug = slug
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
	s.clientCompanies[cc.ID] = *cc
	return nil
}

func (s *MemoryStore) GetClientCompanyByID(ctx context.Context, tenantID, clientCompanyID uuid.UUID) (*ClientCompany, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cc, ok := s.clientCompanies[clientCompanyID]
	if !ok || cc.TenantID != tenantID {
		return nil, ErrNotFound
	}
	res := cc
	return &res, nil
}

func (s *MemoryStore) UpdateClientCompany(ctx context.Context, cc *ClientCompany) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.clientCompanies[cc.ID]
	if !ok || existing.TenantID != cc.TenantID {
		return ErrNotFound
	}
	for _, other := range s.clientCompanies {
		if other.ID != cc.ID && other.TenantID == cc.TenantID &&
			(strings.EqualFold(other.Name, strings.TrimSpace(cc.Name)) || strings.EqualFold(other.Slug, strings.TrimSpace(cc.Slug))) {
			return ErrAlreadyExists
		}
	}
	if cc.Name != "" {
		existing.Name = strings.TrimSpace(cc.Name)
	}
	if cc.Slug != "" {
		existing.Slug = strings.ToLower(strings.TrimSpace(cc.Slug))
	}
	if cc.DocumentNumber != "" {
		existing.DocumentNumber = cc.DocumentNumber
	}
	if cc.DefaultConsentPolicy != "" {
		if !IsValidConsentPolicy(cc.DefaultConsentPolicy) {
			return ErrInvalidScope
		}
		existing.DefaultConsentPolicy = cc.DefaultConsentPolicy
	}
	if cc.Status != "" {
		existing.Status = strings.ToUpper(cc.Status)
	}
	existing.SupportDisabled = cc.SupportDisabled
	existing.UpdatedAt = time.Now().UTC()
	s.clientCompanies[cc.ID] = existing
	*cc = existing
	return nil
}

func (s *MemoryStore) ListClientCompanies(ctx context.Context, tenantID uuid.UUID) ([]ClientCompany, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	res := []ClientCompany{}
	for _, cc := range s.clientCompanies {
		if cc.TenantID == tenantID {
			res = append(res, cc)
		}
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].Name < res[j].Name
	})
	return res, nil
}

// Portfolio Assignments (Carteira N:N SUPPORT_AGENT <-> ClientCompany)
func (s *MemoryStore) AssignPortfolio(ctx context.Context, assignment *PortfolioAssignment) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.users[assignment.UserID]
	if !ok || u.TenantID != assignment.TenantID {
		return ErrNotFound
	}
	if !IsSupportAgentRole(u.Role) {
		return ErrInvalidScope
	}
	cc, ok := s.clientCompanies[assignment.ClientCompanyID]
	if !ok || cc.TenantID != assignment.TenantID {
		return ErrNotFound
	}

	now := time.Now().UTC()
	for id, existing := range s.portfolios {
		if existing.TenantID == assignment.TenantID &&
			existing.UserID == assignment.UserID &&
			existing.ClientCompanyID == assignment.ClientCompanyID {
			existing.Status = PortfolioStatusActive
			existing.RevokedAt = nil
			existing.AssignedBy = assignment.AssignedBy
			s.portfolios[id] = existing
			*assignment = existing
			return nil
		}
	}

	if assignment.ID == uuid.Nil {
		assignment.ID = uuid.New()
	}
	assignment.Status = PortfolioStatusActive
	assignment.CreatedAt = now
	assignment.RevokedAt = nil
	s.portfolios[assignment.ID] = *assignment
	return nil
}

func (s *MemoryStore) RevokePortfolio(ctx context.Context, tenantID, assignmentID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.portfolios[assignmentID]
	if !ok || existing.TenantID != tenantID {
		return ErrNotFound
	}
	now := time.Now().UTC()
	existing.Status = PortfolioStatusRevoked
	existing.RevokedAt = &now
	s.portfolios[assignmentID] = existing
	return nil
}

func (s *MemoryStore) ListPortfolioAssignments(ctx context.Context, tenantID uuid.UUID, userID *uuid.UUID) ([]PortfolioAssignment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	res := []PortfolioAssignment{}
	for _, pa := range s.portfolios {
		if pa.TenantID != tenantID {
			continue
		}
		if userID != nil && *userID != uuid.Nil && pa.UserID != *userID {
			continue
		}
		res = append(res, pa)
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].CreatedAt.After(res[j].CreatedAt)
	})
	return res, nil
}

func (s *MemoryStore) ListAllowedClientCompanyIDs(ctx context.Context, tenantID, userID uuid.UUID) ([]uuid.UUID, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	res := []uuid.UUID{}
	for _, pa := range s.portfolios {
		if pa.TenantID == tenantID && pa.UserID == userID && pa.Status == PortfolioStatusActive {
			res = append(res, pa.ClientCompanyID)
		}
	}
	return res, nil
}

func (s *MemoryStore) HasActivePortfolioAssignment(ctx context.Context, tenantID, userID, clientCompanyID uuid.UUID) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, pa := range s.portfolios {
		if pa.TenantID == tenantID &&
			pa.UserID == userID &&
			pa.ClientCompanyID == clientCompanyID &&
			pa.Status == PortfolioStatusActive {
			return true, nil
		}
	}
	return false, nil
}

// Provider Break-Glass Grants
func (s *MemoryStore) CreateBreakGlassGrant(ctx context.Context, grant *ProviderBreakGlassGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if grant.TenantID == uuid.Nil || !IsValidBreakGlassScope(grant.Scope) {
		return ErrInvalidScope
	}
	if grant.ID == uuid.Nil {
		grant.ID = uuid.New()
	}
	grant.CreatedAt = time.Now().UTC()
	s.breakGlass[grant.ID] = *grant
	return nil
}

func (s *MemoryStore) GetActiveBreakGlassGrant(ctx context.Context, tenantID, providerUserID uuid.UUID, scope string) (*ProviderBreakGlassGrant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now().UTC()
	var best *ProviderBreakGlassGrant
	for _, g := range s.breakGlass {
		if g.TenantID != tenantID || g.ProviderUserID != providerUserID || g.Scope != scope {
			continue
		}
		if g.RevokedAt != nil || !g.ExpiresAt.After(now) {
			continue
		}
		copyG := g
		if best == nil || copyG.ExpiresAt.After(best.ExpiresAt) {
			best = &copyG
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

func (s *MemoryStore) ListBreakGlassGrants(ctx context.Context, tenantID uuid.UUID) ([]ProviderBreakGlassGrant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	res := []ProviderBreakGlassGrant{}
	for _, g := range s.breakGlass {
		if g.TenantID == tenantID {
			res = append(res, g)
		}
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].CreatedAt.After(res[j].CreatedAt)
	})
	return res, nil
}

func (s *MemoryStore) RevokeBreakGlassGrant(ctx context.Context, tenantID, grantID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.breakGlass[grantID]
	if !ok || g.TenantID != tenantID {
		return ErrNotFound
	}
	now := time.Now().UTC()
	g.RevokedAt = &now
	s.breakGlass[grantID] = g
	return nil
}

// ChangeUserAccess aplica uma mudança de acesso; ver AccessChange.
func (s *MemoryStore) ChangeUserAccess(ctx context.Context, c AccessChange) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.users[c.TargetID]
	if !ok || u.TenantID != c.TenantID {
		return ErrNotFound
	}
	if c.ActorID != uuid.Nil {
		if actor, ok := s.users[c.ActorID]; !ok || actor.TenantID != c.TenantID || !c.allows(actor) {
			return ErrStaleActor
		}
	}
	now := time.Now().UTC()
	u.Status = cmp.Or(c.Status, u.Status)
	u.Role = cmp.Or(c.Role, u.Role)
	if c.PasswordHash != "" {
		u.PasswordHash, u.ProvisionalUntil = c.PasswordHash, c.ProvisionalUntil
	}
	u.TokenVersion++
	u.UpdatedAt = now
	s.users[u.ID] = u
	if c.Role != "" && !IsSupportAgentRole(c.Role) {
		for id, pa := range s.portfolios {
			if pa.UserID == u.ID && pa.Status == PortfolioStatusActive {
				pa.Status, pa.RevokedAt = PortfolioStatusRevoked, &now
				s.portfolios[id] = pa
			}
		}
	}
	return nil
}

// GetSessionBySessionID busca uma sessão por session_id dentro do Tenant.
func (s *MemoryStore) GetSessionBySessionID(ctx context.Context, tenantID uuid.UUID, sessionID string) (*SessionLog, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sess, ok := s.sessions[sessionID]
	if !ok || sess.TenantID != tenantID {
		return nil, ErrNotFound
	}
	res := sess
	return &res, nil
}

// AppendAuditEventAtomic lê o último evento e insere o próximo sob o mesmo lock exclusivo.
func (s *MemoryStore) AppendAuditEventAtomic(ctx context.Context, tenantID uuid.UUID, builder func(lastEvent *AuditEvent) (*AuditEvent, error)) (*AuditEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	evts := s.auditEvents[tenantID]
	var last *AuditEvent
	if len(evts) > 0 {
		l := evts[len(evts)-1]
		last = &l
	}

	next, err := builder(last)
	if err != nil {
		return nil, err
	}
	if next.ID == uuid.Nil {
		next.ID = uuid.New()
	}
	s.auditEvents[tenantID] = append(s.auditEvents[tenantID], *next)
	res := *next
	return &res, nil
}
