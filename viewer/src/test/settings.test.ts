import { expect, it, vi } from 'vitest';
import type { UserInfo } from '../services/api';
import { accessState, activeTechnicians, readyManagers } from '../utils/settings';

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

it('técnico da empresa é quem está vinculado, ativo e ainda é técnico', () => {
  const team = [
    user('teo', 'SUPPORT_AGENT'),
    user('lia', 'TECHNICIAN', { provisional_until: '2027-01-03T00:00:00Z' }),
    user('bloqueado', 'SUPPORT_AGENT', { status: 'BLOCKED' }),
    user('virou-auditor', 'CORPORATE_AUDITOR'),
    user('de-outra', 'SUPPORT_AGENT'),
  ];
  const links = [
    ...['teo', 'lia', 'bloqueado', 'virou-auditor'].map((id) => ({ id: `v-${id}`, user_id: id, client_company_id: 'padaria' })),
    { id: 'v', user_id: 'de-outra', client_company_id: 'oficina' },
  ];
  expect(activeTechnicians('padaria', team, links).map((u) => u.id)).toEqual(['teo', 'lia']);
  expect(activeTechnicians('vazia', team, links)).toEqual([]);
});

it('renomear solta o endereço antigo, para outra empresa poder usar o nome', async () => {
  vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} });
  const { api } = await import('../services/api');
  const sent: unknown[] = [];
  vi.stubGlobal('fetch', async (_: string, init: RequestInit) => {
    sent.push(JSON.parse(init.body as string));
    return new Response('{}', { headers: { 'Content-Type': 'application/json' } });
  });
  await api.updateClientCompany('c1', { name: 'Auto Center São João' });
  await api.updateClientCompany('c1', { status: 'SUSPENDED' });
  expect(sent).toEqual([{ name: 'Auto Center São João', slug: 'auto-center-sao-joao' }, { status: 'SUSPENDED' }]);
});
