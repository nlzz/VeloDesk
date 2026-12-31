import { beforeEach, describe, expect, it, vi } from 'vitest';
import { roleLabel } from '../utils/roles';

const stored = new Map<string, string>();
vi.stubGlobal('localStorage', {
  getItem: (key: string) => stored.get(key) ?? null,
  setItem: (key: string, value: string) => stored.set(key, value),
  removeItem: (key: string) => stored.delete(key),
});
const { api } = await import('../services/api');

const answer = (status: number, body: unknown = {}) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

describe('fim da sessão', () => {
  const ended = vi.fn();
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock);
    fetchMock.mockReset();
    ended.mockReset();
    api.onSessionEnd = ended;
    api.setToken('antigo');
  });

  it('um 401 encerra a sessão uma vez, mesmo com vários pedidos juntos', async () => {
    fetchMock.mockImplementation(async () => answer(401, { message: 'Sua sessão terminou.' }));
    const results = await Promise.allSettled([api.listDevices(), api.listTickets(), api.listGroups()]);
    expect(results.every((r) => r.status === 'rejected')).toBe(true);
    expect(api.getToken()).toBeNull();
    expect(stored.has('velodesk_token')).toBe(false);
    expect(ended).toHaveBeenCalledTimes(1);
  });

  it('o 401 de um token já trocado não derruba o login novo', async () => {
    fetchMock.mockImplementation(async () => {
      api.setToken('novo');
      return answer(401);
    });
    await expect(api.listDevices()).rejects.toMatchObject({ status: 401 });
    expect(api.getToken()).toBe('novo');
    expect(ended).not.toHaveBeenCalled();
  });

  it('não apaga o login novo que outra aba guardou', async () => {
    stored.set('velodesk_token', 'da outra aba');
    fetchMock.mockResolvedValue(answer(401));
    await expect(api.listDevices()).rejects.toThrow();
    expect(stored.get('velodesk_token')).toBe('da outra aba');
    expect(ended).toHaveBeenCalledTimes(1);
  });

  it('senha errada no login não é fim de sessão', async () => {
    fetchMock.mockResolvedValue(answer(401, { message: 'Credenciais inválidas' }));
    await expect(api.login('a@b.c', 'x')).rejects.toThrow('Credenciais inválidas');
    expect(api.getToken()).toBe('antigo');
    expect(ended).not.toHaveBeenCalled();
  });

  it('servidor fora do ar ou sem rede não derruba o login', async () => {
    fetchMock.mockResolvedValueOnce(answer(503)).mockRejectedValueOnce(new TypeError('Failed to fetch'));
    await expect(api.listDevices()).rejects.toMatchObject({ status: 503 });
    await expect(api.listDevices()).rejects.toThrow('Sem conexão com o servidor');
    expect(api.getToken()).toBe('antigo');
    expect(ended).not.toHaveBeenCalled();
  });

  it('trocar a senha passa a usar o login novo', async () => {
    fetchMock.mockResolvedValue(answer(200, { token: 'novo' }));
    await api.changePassword('atual', 'uma senha bem longa');
    expect(api.getToken()).toBe('novo');
    expect(JSON.parse(fetchMock.mock.calls[0][1]!.body as string)).toEqual({ current_password: 'atual', new_password: 'uma senha bem longa' });
  });
});

it('os papéis têm nome em português', () => {
  const roles = ['COMPANY_ADMIN', 'TECHNICIAN', 'INTERNAL_IT_SUPPORT', 'CORPORATE_AUDITOR', 'SUPERADMIN', 'x'];
  expect(roles.map(roleLabel)).toEqual(['Gerente', 'Técnico', 'TI interna', 'Auditor', 'Master', 'x']);
});
