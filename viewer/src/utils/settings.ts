import { UserInfo } from '../services/api';
import { normalizeRole } from './roles';

/** Situação de uma conta, em palavras. */
export function accessState(user: UserInfo): string {
  if (user.status === 'BLOCKED') return 'Bloqueado';
  return user.provisional_until ? 'Ainda não entrou' : 'Ativo';
}

/** Gerentes que podem ajudar os outros: ativos e que já trocaram a senha provisória. */
export function readyManagers(team: UserInfo[]): UserInfo[] {
  return team.filter((u) => normalizeRole(u.role) === 'COMPANY_ADMIN' && accessState(u) === 'Ativo');
}
