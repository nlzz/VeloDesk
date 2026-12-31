import { slugify } from '../utils/enrollment';

// API Client para o VeloDesk Enterprise Hub

export interface TenantInfo {
  id: string;
  name: string;
  slug: string;
  logo_url: string;
  primary_color: string;
  max_devices: number;
  status?: string;
  device_count?: number;
  created_at?: string;
  updated_at?: string;
}

/** Acesso temporário do usuário master, dado pelo administrador da empresa */
export interface SupportGrant {
  id: string;
  scope: string;
  reason: string;
  expires_at: string;
  revoked_at?: string | null;
}

export interface UserInfo {
  id: string;
  tenant_id?: string;
  name: string;
  email: string;
  role: string;
  status?: string;
  created_at?: string;
  /** Só existe enquanto a pessoa não trocou a senha provisória. */
  provisional_until?: string;
  must_change_password?: boolean;
}

export interface DeviceTag {
  id: string;
  tenant_id: string;
  name: string;
  color_hex: string;
}

export interface DeviceGroup {
  id: string;
  tenant_id: string;
  name: string;
  parent_id?: string;
}

export interface ClientCompany {
  id: string;
  name: string;
  status: 'ACTIVE' | 'SUSPENDED';
}

/** Vínculo de um técnico com uma empresa que ele atende. */
export interface CompanyLink {
  id: string;
  user_id: string;
  client_company_id: string;
}

/** Botão "Chamar o suporte" de uma empresa; sem nome, são os computadores internos. */
export interface SupportButton {
  client_company_id: string;
  name?: string;
  enabled: boolean;
}

export interface RemoteDevice {
  id: string;
  tenant_id: string;
  group_id?: string;
  agent_id: string;
  hostname: string;
  os_info: string;
  status: 'ONLINE' | 'OFFLINE' | 'BUSY';
  last_seen: string;
  tags?: DeviceTag[];
}

export interface HelpdeskTicket {
  id: string;
  tenant_id: string;
  device_id?: string;
  agent_id?: string;
  requester_name: string;
  subject: string;
  status: 'PENDING' | 'IN_PROGRESS' | 'RESOLVED';
  screenshot_data?: string;
  created_at: string;
  updated_at: string;
}

export interface TicketMessage {
  id: string;
  tenant_id: string;
  ticket_id: string;
  sender_type: 'USER' | 'TECH';
  sender_name: string;
  message: string;
  created_at: string;
}

export interface AuditEvent {
  id: string;
  tenant_id: string;
  sequence_number: number;
  previous_event_hash: string;
  payload_hash: string;
  hmac_sha256: string;
  event_type: string;
  details: Record<string, any>;
  created_at: string;
}

export interface AuditVerificationResult {
  verified: boolean;
  total_events: number;
  message: string;
  error?: string;
}

export interface SessionRecord {
  id: string;
  tenant_id: string;
  session_id: string;
  agent_id: string;
  tech_user_id?: string;
  tech_name?: string;
  status: string;
  started_at: string;
  ended_at?: string;
  duration_seconds: number;
}

export interface FileTransferRecord {
  id: string;
  tenant_id: string;
  session_id: string;
  filename: string;
  file_size: number;
  sha256_hash: string;
  direction: 'AGENT_TO_VIEWER' | 'VIEWER_TO_AGENT';
  status: string;
  created_at: string;
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number
  ) {
    super(message);
  }
}

const TOKEN_KEY = 'velodesk_token';
const LOGIN_PATH = '/api/v1/auth/login';

class ApiService {
  /** Chamado quando o servidor recusa o login guardado: bloqueio, troca de senha ou prazo vencido. */
  public onSessionEnd: (() => void) | null = null;

  private baseUrl: string = '';
  private token: string | null = null;
  private currentTenant: TenantInfo | null = null;

  constructor() {
    this.token = localStorage.getItem(TOKEN_KEY);
    const savedTenant = localStorage.getItem('velodesk_tenant');
    if (savedTenant) {
      try {
        this.currentTenant = JSON.parse(savedTenant);
      } catch {
        // ignore
      }
    }
  }

  public setToken(token: string | null) {
    this.token = token;
    if (token) {
      localStorage.setItem(TOKEN_KEY, token);
    } else {
      localStorage.removeItem(TOKEN_KEY);
    }
  }

  public getToken(): string | null {
    return this.token;
  }

  public setTenant(tenant: TenantInfo | null) {
    this.currentTenant = tenant;
    if (tenant) {
      localStorage.setItem('velodesk_tenant', JSON.stringify(tenant));
      this.applyTheme(tenant);
    } else {
      localStorage.removeItem('velodesk_tenant');
    }
  }

  public getTenant(): TenantInfo | null {
    return this.currentTenant;
  }

  public applyTheme(tenant: TenantInfo) {
    if (tenant.primary_color) {
      document.documentElement.style.setProperty('--tenant-primary', tenant.primary_color);
    }
  }

  private async request<T>(path: string, options: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...(options.headers as Record<string, string>),
    };

    const sent = this.token;
    if (sent) {
      headers['Authorization'] = `Bearer ${sent}`;
    }

    if (this.currentTenant?.slug) {
      headers['X-Tenant-Slug'] = this.currentTenant.slug;
    }
    if (this.currentTenant?.id && this.currentTenant.id !== 'global') {
      headers['X-Tenant-ID'] = this.currentTenant.id;
    }

    const response = await fetch(`${this.baseUrl}${path}`, {
      ...options,
      headers,
    }).catch(() => {
      throw new Error('Sem conexão com o servidor. Confira a internet e tente de novo.');
    });

    if (response.status === 401 && sent && this.token === sent && path !== LOGIN_PATH) {
      this.endSession(sent);
    }
    if (!response.ok) {
      let errMsg = `Erro HTTP ${response.status}`;
      try {
        const data = await response.json();
        if (data.message) errMsg = data.message;
      } catch {
        // ignore
      }
      throw new ApiError(errMsg, response.status);
    }

    const contentType = response.headers.get('content-type') || '';
    if (!contentType.includes('application/json')) {
      throw new Error(`Resposta inesperada do servidor: esperado JSON, recebido ${contentType || 'texto'}`);
    }

    return response.json();
  }

  private endSession(token: string) {
    this.token = null;
    this.setTenant(null);
    // Outra aba pode já ter guardado um login novo.
    if (localStorage.getItem(TOKEN_KEY) === token) localStorage.removeItem(TOKEN_KEY);
    this.onSessionEnd?.();
  }

  // Public Branding
  public async getTenantBySlug(slug: string): Promise<TenantInfo> {
    return this.request<TenantInfo>(`/api/v1/tenants/${slug}`);
  }

  // Auth
  public async login(email: string, password: string, slug?: string): Promise<{ token: string; user: UserInfo; tenant: TenantInfo | null }> {
    const body: Record<string, string> = { email, password };
    if (slug) body.slug = slug;
    const res = await this.request<{ token: string; user: UserInfo; tenant: TenantInfo | null }>(LOGIN_PATH, {
      method: 'POST',
      body: JSON.stringify(body),
    });
    this.setToken(res.token);
    if (res.tenant) {
      this.setTenant(res.tenant);
    }
    return res;
  }

  public async getMe(): Promise<{ user: UserInfo; tenant: TenantInfo | null }> {
    const res = await this.request<{ user: UserInfo; tenant: TenantInfo | null }>('/api/v1/auth/me');
    if (res.tenant) {
      this.setTenant(res.tenant);
    }
    return res;
  }

  /** Troca a própria senha; os outros logins caem e este continua com o token novo. */
  public async changePassword(current: string, next: string): Promise<void> {
    const res = await this.request<{ token: string }>('/api/v1/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password: current, new_password: next }),
    });
    this.setToken(res.token);
  }

  public logout() {
    this.setToken(null);
    this.setTenant(null);
  }

  // SuperAdmin APIs
  public async listAdminTenants(): Promise<TenantInfo[]> {
    return this.request<TenantInfo[]>('/api/v1/admin/tenants');
  }

  public async createAdminTenant(data: {
    name: string;
    slug: string;
    primary_color?: string;
    logo_url?: string;
    max_devices?: number;
    status?: string;
    admin_email?: string;
    admin_name?: string;
  }): Promise<TenantInfo & { admin_password?: string }> {
    return this.request('/api/v1/admin/tenants', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  public async updateAdminTenant(id: string, data: Partial<TenantInfo>): Promise<TenantInfo> {
    return this.request<TenantInfo>(`/api/v1/admin/tenants/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    });
  }

  public async listAdminUsers(tenantId?: string): Promise<UserInfo[]> {
    const query = tenantId ? `?tenant_id=${tenantId}` : '';
    return this.request<UserInfo[]>(`/api/v1/admin/users${query}`);
  }

  public async createAdminUser(data: {
    tenant_id?: string;
    name: string;
    email: string;
    role: string;
  }): Promise<UserInfo & { provisional_password: string }> {
    return this.request('/api/v1/admin/users', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  public async resetManagerPassword(userId: string): Promise<{ provisional_password: string }> {
    return this.request('/api/v1/admin/users', { method: 'PUT', body: JSON.stringify({ user_id: userId }) });
  }

  // Devices & Groups
  public async listDevices(): Promise<RemoteDevice[]> {
    return this.request<RemoteDevice[]>('/api/v1/devices');
  }

  public async listClientCompanies(): Promise<ClientCompany[]> {
    return this.request<ClientCompany[]>('/api/v1/client-companies');
  }

  public async createClientCompany(name: string, slug: string): Promise<ClientCompany> {
    return this.request<ClientCompany>('/api/v1/client-companies', {
      method: 'POST',
      body: JSON.stringify({ name, slug }),
    });
  }

  public async updateClientCompany(id: string, change: { name?: string; status?: ClientCompany['status'] }): Promise<ClientCompany> {
    // O endereço também é único: sem mudar junto, o nome antigo ficaria preso para sempre.
    const body = change.name ? { ...change, slug: slugify(change.name) } : change;
    return this.request<ClientCompany>(`/api/v1/client-companies/${id}`, { method: 'PUT', body: JSON.stringify(body) });
  }

  // Equipe
  public async listTeam(): Promise<UserInfo[]> {
    return this.request<UserInfo[]>('/api/v1/tenants/users');
  }

  public async createTeamMember(data: { name: string; email: string; role: string }): Promise<UserInfo & { provisional_password: string }> {
    return this.request('/api/v1/tenants/users', { method: 'POST', body: JSON.stringify(data) });
  }

  /** Uma mudança por vez; o servidor encerra na hora o acesso da pessoa. */
  public async changeTeamMember(
    userId: string,
    change: { status: 'ACTIVE' | 'BLOCKED' } | { role: string } | { reset_password: true }
  ): Promise<{ provisional_password?: string; warning?: string }> {
    return this.request('/api/v1/tenants/users', { method: 'PUT', body: JSON.stringify({ user_id: userId, ...change }) });
  }

  public async listCompanyLinks(): Promise<CompanyLink[]> {
    return this.request<CompanyLink[]>('/api/v1/portfolios');
  }

  public async linkCompany(userId: string, companyId: string): Promise<void> {
    await this.request('/api/v1/portfolios', { method: 'POST', body: JSON.stringify({ user_id: userId, client_company_id: companyId }) });
  }

  public async unlinkCompany(linkId: string): Promise<void> {
    await this.request(`/api/v1/portfolios/${linkId}`, { method: 'DELETE' });
  }

  public async listSupportButtons(): Promise<SupportButton[]> {
    return this.request<SupportButton[]>('/api/v1/support-button');
  }

  public async setSupportButton(button: SupportButton): Promise<void> {
    await this.request('/api/v1/support-button', { method: 'PUT', body: JSON.stringify(button) });
  }

  /** Sem empresa-cliente, o computador é cadastrado como interno do próprio tenant. */
  public async createEnrollmentLink(clientCompanyId?: string): Promise<{ token: string; expires_at: string }> {
    return this.request('/api/v1/devices/enrollment-links', {
      method: 'POST',
      body: JSON.stringify({ client_company_id: clientCompanyId }),
    });
  }

  /** Liberações de suporte ainda válidas */
  public async listSupportGrants(): Promise<SupportGrant[]> {
    const grants = await this.request<SupportGrant[] | null>('/api/v1/break-glass/grants');
    return (grants ?? []).filter(
      (g) => g.scope === 'SUPPORT_DIAGNOSTICS' && !g.revoked_at && Date.parse(g.expires_at) > Date.now()
    );
  }

  public async createSupportGrant(providerEmail: string, reason: string, ttlMinutes: number): Promise<SupportGrant> {
    return this.request('/api/v1/break-glass/grants', {
      method: 'POST',
      body: JSON.stringify({
        provider_email: providerEmail,
        scope: 'SUPPORT_DIAGNOSTICS',
        reason,
        ttl_minutes: ttlMinutes,
      }),
    });
  }

  public async revokeSupportGrant(id: string): Promise<void> {
    await this.request(`/api/v1/break-glass/grants/${id}/revoke`, { method: 'POST' });
  }

  public async listGroups(): Promise<DeviceGroup[]> {
    return this.request<DeviceGroup[]>('/api/v1/groups');
  }

  public async createGroup(name: string, parentId?: string): Promise<DeviceGroup> {
    return this.request<DeviceGroup>('/api/v1/groups', {
      method: 'POST',
      body: JSON.stringify({ name, parent_id: parentId }),
    });
  }

  public async listTags(): Promise<DeviceTag[]> {
    return this.request<DeviceTag[]>('/api/v1/tags');
  }

  public async createTag(name: string, colorHex?: string): Promise<DeviceTag> {
    return this.request<DeviceTag>('/api/v1/tags', {
      method: 'POST',
      body: JSON.stringify({ name, color_hex: colorHex }),
    });
  }

  // Helpdesk Tickets
  public async listTickets(): Promise<HelpdeskTicket[]> {
    return this.request<HelpdeskTicket[]>('/api/v1/tickets');
  }

  public async updateTicketStatus(ticketId: string, status: string): Promise<{ status: string }> {
    return this.request<{ status: string }>(`/api/v1/tickets/${ticketId}`, {
      method: 'PUT',
      body: JSON.stringify({ status }),
    });
  }

  public async listTicketMessages(ticketId: string): Promise<TicketMessage[]> {
    return this.request<TicketMessage[]>(`/api/v1/tickets/${ticketId}/messages`);
  }

  public async sendTicketMessage(ticketId: string, message: string, senderName: string, senderType: 'USER' | 'TECH' = 'TECH'): Promise<TicketMessage> {
    return this.request<TicketMessage>(`/api/v1/tickets/${ticketId}/messages`, {
      method: 'POST',
      body: JSON.stringify({
        message,
        sender_name: senderName,
        sender_type: senderType,
      }),
    });
  }

  // Audit Trail & Forensic Verification
  public async listAuditEvents(): Promise<AuditEvent[]> {
    return this.request<AuditEvent[]>('/api/v1/audit/events');
  }

  public async verifyAuditChain(): Promise<AuditVerificationResult> {
    return this.request<AuditVerificationResult>('/api/v1/audit/verify');
  }

  // Sessions & Transfers
  public async listSessions(): Promise<SessionRecord[]> {
    return this.request<SessionRecord[]>('/api/v1/sessions');
  }

  public async logFileTransfer(sessionId: string, transfer: {
    filename: string;
    file_size: number;
    sha256_hash: string;
    direction: 'AGENT_TO_VIEWER' | 'VIEWER_TO_AGENT';
    status: string;
  }): Promise<FileTransferRecord> {
    return this.request<FileTransferRecord>(`/api/v1/sessions/${sessionId}/transfers`, {
      method: 'POST',
      body: JSON.stringify(transfer),
    });
  }
}

export const api = new ApiService();
