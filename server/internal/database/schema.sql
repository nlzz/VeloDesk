-- VeloDesk v2.1 Enterprise Multi-Tenant Schema with Forcible Row-Level Security (RLS)
-- Módulo 01: Identidade, Multi-Tenancy, RBAC Estrito, Carteira de Clientes e Break-Glass

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

-- 1. Tenants (Empresas Contratantes)
CREATE TABLE IF NOT EXISTS tenants (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    name VARCHAR(255) NOT NULL,
    slug VARCHAR(100) UNIQUE NOT NULL,
    logo_url TEXT DEFAULT '',
    primary_color VARCHAR(16) DEFAULT '#2563EB',
    max_devices INT DEFAULT 100,
    status VARCHAR(32) DEFAULT 'ACTIVE',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 2. Users (Papel único canônico por conta)
CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID REFERENCES tenants(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    email VARCHAR(255) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    role VARCHAR(50) NOT NULL,
    status VARCHAR(32) DEFAULT 'ACTIVE',
    mfa_secret VARCHAR(128) DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- Um e-mail, uma pessoa, em todas as empresas: o login não pergunta a empresa.
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_unique ON users(LOWER(email));
DROP INDEX IF EXISTS idx_users_email;
DROP INDEX IF EXISTS idx_users_tenant_email;
DROP INDEX IF EXISTS idx_users_provider_email;

-- 3. Client Companies (Empresas-clientes finais atendidas pelo Tenant)
CREATE TABLE IF NOT EXISTS client_companies (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    slug VARCHAR(100) NOT NULL,
    document_number VARCHAR(32) DEFAULT '',
    default_consent_policy VARCHAR(32) NOT NULL DEFAULT 'SWITCH_AND_CODE'
        CHECK (default_consent_policy IN ('CODE_ONLY', 'SWITCH_ONLY', 'SWITCH_AND_CODE')),
    status VARCHAR(32) NOT NULL DEFAULT 'ACTIVE'
        CHECK (status IN ('ACTIVE', 'SUSPENDED')),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    UNIQUE(tenant_id, name),
    UNIQUE(tenant_id, slug)
);
-- "Oficina" e "oficina" são a mesma empresa para quem lê a lista.
CREATE UNIQUE INDEX IF NOT EXISTS idx_client_companies_name ON client_companies(tenant_id, LOWER(name));

-- 4. Portfolio Assignments (Carteira N:N SUPPORT_AGENT <-> client_companies)
CREATE TABLE IF NOT EXISTS portfolio_assignments (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_company_id UUID NOT NULL REFERENCES client_companies(id) ON DELETE CASCADE,
    assigned_by UUID REFERENCES users(id) ON DELETE SET NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'ACTIVE'
        CHECK (status IN ('ACTIVE', 'REVOKED')),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    revoked_at TIMESTAMP WITH TIME ZONE,
    UNIQUE(tenant_id, user_id, client_company_id)
);

-- 5. Device Groups (Hierarquia de Pastas / Unidades com escopo de perfil)
CREATE TABLE IF NOT EXISTS device_groups (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    parent_id UUID REFERENCES device_groups(id) ON DELETE SET NULL,
    terminal_profile VARCHAR(32) DEFAULT '',
    client_company_id UUID REFERENCES client_companies(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 6. Tags (Etiquetas Coloridas com escopo de perfil)
CREATE TABLE IF NOT EXISTS tags (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name VARCHAR(100) NOT NULL,
    color_hex VARCHAR(16) DEFAULT '#3B82F6',
    terminal_profile VARCHAR(32) DEFAULT '',
    client_company_id UUID REFERENCES client_companies(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    UNIQUE(tenant_id, name)
);

-- 7. Devices (Máquinas / Agentes com perfil obrigatório)
CREATE TABLE IF NOT EXISTS devices (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    group_id UUID REFERENCES device_groups(id) ON DELETE SET NULL,
    agent_id VARCHAR(64) NOT NULL,
    hostname VARCHAR(255) NOT NULL,
    os_info VARCHAR(255) DEFAULT '',
    status VARCHAR(32) DEFAULT 'OFFLINE',
    terminal_profile VARCHAR(32) NOT NULL DEFAULT 'CORPORATE_MANAGED'
        CHECK (terminal_profile IN ('CLIENT_ON_DEMAND', 'CORPORATE_MANAGED')),
    client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT,
    assigned_employee_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    last_seen TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    UNIQUE(tenant_id, agent_id),
    CHECK (
        (terminal_profile = 'CLIENT_ON_DEMAND' AND client_company_id IS NOT NULL)
        OR
        (terminal_profile = 'CORPORATE_MANAGED' AND client_company_id IS NULL)
    )
);

-- 8. Device Tags (Mapeamento N:N com tenant_id e RLS próprio)
CREATE TABLE IF NOT EXISTS device_tags (
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    tag_id UUID NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (device_id, tag_id)
);

-- 9. Tickets (Chamados de Helpdesk com escopo desnormalizado e agent_id)
CREATE TABLE IF NOT EXISTS tickets (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id UUID REFERENCES devices(id) ON DELETE SET NULL,
    agent_id VARCHAR(64) DEFAULT '',
    terminal_profile VARCHAR(32) NOT NULL DEFAULT 'CLIENT_ON_DEMAND'
        CHECK (terminal_profile IN ('CLIENT_ON_DEMAND', 'CORPORATE_MANAGED')),
    client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT,
    requester_name VARCHAR(255) NOT NULL,
    subject VARCHAR(255) NOT NULL,
    status VARCHAR(32) DEFAULT 'PENDING',
    screenshot_data TEXT DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 10. Ticket Messages (Mensagens de Chat do Chamado)
CREATE TABLE IF NOT EXISTS ticket_messages (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ticket_id UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    sender_type VARCHAR(16) NOT NULL,
    sender_name VARCHAR(255) NOT NULL,
    message TEXT NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 11. Sessions (Sessões Remotas com escopo desnormalizado e tech_name)
CREATE TABLE IF NOT EXISTS sessions (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    session_id VARCHAR(64) NOT NULL,
    agent_id VARCHAR(64) NOT NULL,
    terminal_profile VARCHAR(32) NOT NULL DEFAULT 'CLIENT_ON_DEMAND'
        CHECK (terminal_profile IN ('CLIENT_ON_DEMAND', 'CORPORATE_MANAGED')),
    client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT,
    tech_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    tech_name VARCHAR(255) DEFAULT '',
    status VARCHAR(32) DEFAULT 'ACTIVE',
    started_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    ended_at TIMESTAMP WITH TIME ZONE,
    duration_seconds INT DEFAULT 0
);

-- 12. File Transfers (Auditoria de Arquivos com SHA-256)
CREATE TABLE IF NOT EXISTS file_transfers (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    session_id VARCHAR(64) NOT NULL,
    filename VARCHAR(255) NOT NULL,
    file_size BIGINT NOT NULL,
    sha256_hash VARCHAR(64) NOT NULL,
    direction VARCHAR(32) NOT NULL,
    status VARCHAR(32),
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- 13. Audit Events (Cadeia de Hash Tamper-Evident)
CREATE TABLE IF NOT EXISTS audit_events (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    sequence_number BIGINT NOT NULL,
    previous_event_hash VARCHAR(64) NOT NULL,
    payload_hash VARCHAR(64) NOT NULL,
    hmac_sha256 VARCHAR(64) NOT NULL,
    event_type VARCHAR(64) NOT NULL,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    UNIQUE(tenant_id, sequence_number)
);

-- 14. Provider Break-Glass Grants (Governança LGPD para acesso temporário do provedor)
CREATE TABLE IF NOT EXISTS provider_break_glass_grants (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    provider_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    approved_by_user_id UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    scope VARCHAR(64) NOT NULL
        CHECK (scope IN ('SUPPORT_DIAGNOSTICS', 'AUDIT_INSPECTION', 'MONITORING_INSPECTION')),
    reason TEXT NOT NULL,
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    revoked_at TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

-- =========================================================================
-- MIGRAÇÕES INCREMENTAIS IDEMPOTENTES (BANCOS V2.0 EXISTENTES)
-- =========================================================================
ALTER TABLE device_groups ADD COLUMN IF NOT EXISTS terminal_profile VARCHAR(32) DEFAULT '';
ALTER TABLE device_groups ADD COLUMN IF NOT EXISTS client_company_id UUID REFERENCES client_companies(id) ON DELETE CASCADE;

ALTER TABLE tags ADD COLUMN IF NOT EXISTS terminal_profile VARCHAR(32) DEFAULT '';
ALTER TABLE tags ADD COLUMN IF NOT EXISTS client_company_id UUID REFERENCES client_companies(id) ON DELETE CASCADE;

ALTER TABLE devices ADD COLUMN IF NOT EXISTS terminal_profile VARCHAR(32) NOT NULL DEFAULT 'CORPORATE_MANAGED';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS assigned_employee_user_id UUID REFERENCES users(id) ON DELETE SET NULL;

-- Um envio sem resultado não é um envio concluído
ALTER TABLE file_transfers ALTER COLUMN status DROP DEFAULT;

ALTER TABLE device_tags ADD COLUMN IF NOT EXISTS tenant_id UUID REFERENCES tenants(id) ON DELETE CASCADE;
-- Backfill de tenant_id em device_tags para bancos v2.0 antes de ativar FORCE RLS
UPDATE device_tags dt
SET tenant_id = d.tenant_id
FROM devices d
WHERE dt.device_id = d.id AND dt.tenant_id IS NULL;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM device_tags WHERE tenant_id IS NULL) THEN
        ALTER TABLE device_tags ALTER COLUMN tenant_id SET NOT NULL;
    END IF;
    -- Migra constraint global UNIQUE(agent_id) -> UNIQUE(tenant_id, agent_id)
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'devices_agent_id_key' AND conrelid = 'devices'::regclass
    ) THEN
        ALTER TABLE devices DROP CONSTRAINT devices_agent_id_key;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'devices_tenant_agent_unique' AND conrelid = 'devices'::regclass
    ) THEN
        ALTER TABLE devices ADD CONSTRAINT devices_tenant_agent_unique UNIQUE (tenant_id, agent_id);
    END IF;
    -- Garante CHECK estrutural terminal_profile <-> client_company_id também em bancos migrados
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'devices_profile_company_check' AND conrelid = 'devices'::regclass
    ) AND NOT EXISTS (
        SELECT 1 FROM devices
        WHERE (terminal_profile = 'CLIENT_ON_DEMAND' AND client_company_id IS NULL)
           OR (terminal_profile = 'CORPORATE_MANAGED' AND client_company_id IS NOT NULL)
    ) THEN
        ALTER TABLE devices ADD CONSTRAINT devices_profile_company_check CHECK (
            (terminal_profile = 'CLIENT_ON_DEMAND' AND client_company_id IS NOT NULL)
            OR
            (terminal_profile = 'CORPORATE_MANAGED' AND client_company_id IS NULL)
        );
    END IF;
END $$;

ALTER TABLE tickets ADD COLUMN IF NOT EXISTS agent_id VARCHAR(64) DEFAULT '';
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS terminal_profile VARCHAR(32) NOT NULL DEFAULT 'CLIENT_ON_DEMAND';
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT;

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS terminal_profile VARCHAR(32) NOT NULL DEFAULT 'CLIENT_ON_DEMAND';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS tech_name VARCHAR(255) DEFAULT '';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS secret_hash VARCHAR(64) NOT NULL DEFAULT '';
-- Ditos pelo próprio terminal: a versão do programa e por que saiu da última vez (vazio: sumiu sem avisar).
ALTER TABLE devices ADD COLUMN IF NOT EXISTS agent_version VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS goodbye VARCHAR(16) NOT NULL DEFAULT '';

-- Empresas com canal próprio de suporte escondem o botão do terminal; em tenants, vale para os internos.
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS support_disabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE client_companies ADD COLUMN IF NOT EXISTS support_disabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS provisional_until TIMESTAMP WITH TIME ZONE;

-- Papel assumido por WithTenantTx. A conexão em si (dona do schema) precisa ser superusuário ou
-- BYPASSRLS, porque as queries globais em postgres.go (login por e-mail, contagens) cruzam tenants.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'velodesk_app') THEN
        CREATE ROLE velodesk_app NOLOGIN NOSUPERUSER NOBYPASSRLS;
    END IF;
END $$;
GRANT velodesk_app TO CURRENT_USER;
GRANT USAGE ON SCHEMA public TO velodesk_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO velodesk_app;
REVOKE ALL ON tenants FROM velodesk_app;
REVOKE UPDATE, DELETE ON audit_events FROM velodesk_app;

-- =========================================================================
-- CONFIGURAÇÃO MANDATÓRIA DE ROW-LEVEL SECURITY (RLS) FORÇADO
-- =========================================================================

ALTER TABLE users ENABLE ROW LEVEL SECURITY;
ALTER TABLE users FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_users_tenant_isolation ON users;
CREATE POLICY rls_users_tenant_isolation ON users
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE client_companies ENABLE ROW LEVEL SECURITY;
ALTER TABLE client_companies FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_client_companies_tenant_isolation ON client_companies;
CREATE POLICY rls_client_companies_tenant_isolation ON client_companies
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE portfolio_assignments ENABLE ROW LEVEL SECURITY;
ALTER TABLE portfolio_assignments FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_portfolio_assignments_tenant_isolation ON portfolio_assignments;
CREATE POLICY rls_portfolio_assignments_tenant_isolation ON portfolio_assignments
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE device_groups ENABLE ROW LEVEL SECURITY;
ALTER TABLE device_groups FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_device_groups_tenant_isolation ON device_groups;
CREATE POLICY rls_device_groups_tenant_isolation ON device_groups
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE tags ENABLE ROW LEVEL SECURITY;
ALTER TABLE tags FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_tags_tenant_isolation ON tags;
CREATE POLICY rls_tags_tenant_isolation ON tags
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE devices ENABLE ROW LEVEL SECURITY;
ALTER TABLE devices FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_devices_tenant_isolation ON devices;
CREATE POLICY rls_devices_tenant_isolation ON devices
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE device_tags ENABLE ROW LEVEL SECURITY;
ALTER TABLE device_tags FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_device_tags_tenant_isolation ON device_tags;
CREATE POLICY rls_device_tags_tenant_isolation ON device_tags
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE tickets ENABLE ROW LEVEL SECURITY;
ALTER TABLE tickets FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_tickets_tenant_isolation ON tickets;
CREATE POLICY rls_tickets_tenant_isolation ON tickets
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE ticket_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE ticket_messages FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_ticket_messages_tenant_isolation ON ticket_messages;
CREATE POLICY rls_ticket_messages_tenant_isolation ON ticket_messages
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE sessions FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_sessions_tenant_isolation ON sessions;
CREATE POLICY rls_sessions_tenant_isolation ON sessions
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE file_transfers ENABLE ROW LEVEL SECURITY;
ALTER TABLE file_transfers FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_file_transfers_tenant_isolation ON file_transfers;
CREATE POLICY rls_file_transfers_tenant_isolation ON file_transfers
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_events FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_audit_events_tenant_isolation ON audit_events;
CREATE POLICY rls_audit_events_tenant_isolation ON audit_events
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);

ALTER TABLE provider_break_glass_grants ENABLE ROW LEVEL SECURITY;
ALTER TABLE provider_break_glass_grants FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS rls_provider_break_glass_tenant_isolation ON provider_break_glass_grants;
CREATE POLICY rls_provider_break_glass_tenant_isolation ON provider_break_glass_grants
    USING (tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid);
