import { expect, it } from 'vitest';
import { UserInfo } from '../services/api';
import { accessState, readyManagers } from '../utils/settings';

const user = (id: string, role: string, extra: Partial<UserInfo> = {}): UserInfo => ({ id, role, name: id, email: `${id}@a.b`, status: 'ACTIVE', tenant_id: 't', ...extra });

it('gerente pronto é o ativo que já entrou', () => {
  const team = [
    user('ana', 'COMPANY_ADMIN'),
    user('bia', 'ADMIN', { status: 'BLOCKED' }),
    user('caio', 'COMPANY_ADMIN', { provisional_until: '2027-01-03T00:00:00Z' }),
    user('teo', 'SUPPORT_AGENT'),
  ];
  expect(readyManagers(team).map((u) => u.id)).toEqual(['ana']);
  expect(team.map(accessState)).toEqual(['Ativo', 'Bloqueado', 'Ainda não entrou', 'Ativo']);
});
