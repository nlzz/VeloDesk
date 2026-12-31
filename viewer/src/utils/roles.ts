/**
 * Helpers canônicos de papéis (RBAC Módulo 01) no frontend.
 * Mantém compatibilidade com aliases legados durante a transição.
 */
export function normalizeRole(role?: string | null): string {
  const r = (role || '').trim().toUpperCase();
  switch (r) {
    case 'PLATFORM_PROVIDER':
    case 'SUPERADMIN':
    case 'SUPER_ADMIN':
    case 'LEGACY_SUPER_ADMIN':
      return 'PLATFORM_PROVIDER';
    case 'COMPANY_ADMIN':
    case 'ADMIN':
      return 'COMPANY_ADMIN';
    case 'INTERNAL_IT_SUPPORT':
      return 'INTERNAL_IT_SUPPORT';
    case 'SUPPORT_AGENT':
    case 'TECHNICIAN':
    case 'TECH_ATTENDED':
    case 'TECH_UNATTENDED':
      return 'SUPPORT_AGENT';
    case 'CORPORATE_AUDITOR':
    case 'AUDITOR':
      return 'CORPORATE_AUDITOR';
    default:
      return '';
  }
}

export function isPlatformProviderRole(role?: string | null): boolean {
  return normalizeRole(role) === 'PLATFORM_PROVIDER';
}

export function canViewAudit(role?: string | null): boolean {
  const norm = normalizeRole(role);
  return norm === 'COMPANY_ADMIN' || norm === 'CORPORATE_AUDITOR';
}

export function canEnrollDevices(role?: string | null): boolean {
  const norm = normalizeRole(role);
  return norm === 'COMPANY_ADMIN' || norm === 'SUPPORT_AGENT';
}
