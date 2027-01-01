import { afterEach, beforeEach, expect, it, vi } from 'vitest';

const stored = new Map<string, string>();
vi.stubGlobal('localStorage', {
  getItem: (key: string) => stored.get(key) ?? null,
  setItem: (key: string, value: string) => stored.set(key, value),
  removeItem: (key: string) => stored.delete(key),
});
const { api } = await import('../services/api');
const { inOrder, keepFresh } = await import('../services/live');

class FakeSocket {
  static readonly OPEN = 1;
  static all: FakeSocket[] = [];
  readyState = 0;
  sent: any[] = [];
  closed = false;
  onopen?: () => void;
  onmessage?: (e: { data: string }) => void;
  onclose?: () => void;
  constructor(readonly url: string, readonly protocol: string) {
    FakeSocket.all.push(this);
  }
  send(raw: string) {
    this.sent.push(JSON.parse(raw));
  }
  close() {
    this.closed = true;
  }
  accept() {
    this.readyState = 1;
    this.onopen?.();
  }
  hear(type: string) {
    this.onmessage?.({ data: JSON.stringify({ type }) });
  }
  drop() {
    this.readyState = 3;
    this.onclose?.();
  }
}

const page = { hidden: false, listeners: new Set<() => void>() };
const refresh = vi.fn();
const last = () => FakeSocket.all[FakeSocket.all.length - 1];
let stop: () => void;

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('window', { location: { protocol: 'https:', host: 'painel.test' } });
  vi.stubGlobal('document', {
    get hidden() { return page.hidden; },
    addEventListener: (_: string, fn: () => void) => page.listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => page.listeners.delete(fn),
  });
  FakeSocket.all = [];
  page.hidden = false;
  page.listeners.clear();
  refresh.mockReset();
  api.setToken('a.b.c');
  api.setTenant({ id: 't1', name: 'Alfa', slug: 'alfa', logo_url: '', primary_color: '', max_devices: 1 });
  stop = keepFresh(refresh);
});

afterEach(() => {
  stop();
  vi.useRealTimers();
});

it('acompanha a empresa sem pôr o login no endereço', () => {
  expect(last().url).toBe('wss://painel.test/ws');
  expect(last().protocol).toBe('bearer.a.b.c');
  last().accept();
  expect(last().sent).toEqual([{ type: 'watch', tenant_id: 't1' }]);
});

it('busca a lista a cada aviso, e só com aviso', () => {
  last().accept();
  last().hear('pong');
  expect(refresh).not.toHaveBeenCalled();
  last().hear('changed');
  last().hear('changed');
  expect(refresh).toHaveBeenCalledTimes(2);
});

it('sem nenhum aviso, consulta a cada 15 segundos', () => {
  vi.advanceTimersByTime(14_999);
  expect(refresh).not.toHaveBeenCalled();
  vi.advanceTimersByTime(1);
  expect(refresh).toHaveBeenCalledTimes(1);
});

it('com a aba escondida não busca; ao voltar, busca na hora', () => {
  last().accept();
  page.hidden = true;
  page.listeners.forEach((fn) => fn());
  last().hear('changed');
  vi.advanceTimersByTime(60_000);
  expect(refresh).not.toHaveBeenCalled();
  page.hidden = false;
  page.listeners.forEach((fn) => fn());
  expect(refresh).toHaveBeenCalledTimes(1);
});

it('a conexão que caiu é reaberta', () => {
  last().accept();
  last().drop();
  vi.advanceTimersByTime(15_000);
  expect(FakeSocket.all).toHaveLength(2);
  last().accept();
  expect(last().sent[0].type).toBe('watch');
});

it('a conexão muda, sem aviso de queda, é trocada em até 30 segundos', () => {
  const first = last();
  first.accept();
  vi.advanceTimersByTime(15_000);
  expect(first.sent[1]).toEqual({ type: 'ping' });
  first.hear('pong');
  vi.advanceTimersByTime(15_000);
  expect(FakeSocket.all).toHaveLength(1);
  vi.advanceTimersByTime(15_000);
  expect(FakeSocket.all).toHaveLength(2);
  expect(first.closed).toBe(true);
  refresh.mockReset();
  first.hear('changed');
  first.drop();
  expect(refresh).not.toHaveBeenCalled();
});

it('ao sair do painel, tudo para', () => {
  const socket = last();
  socket.accept();
  stop();
  socket.hear('changed');
  vi.advanceTimersByTime(60_000);
  expect(refresh).not.toHaveBeenCalled();
  expect(socket.closed).toBe(true);
  expect(FakeSocket.all).toHaveLength(1);
  expect(page.listeners.size).toBe(0);
});

it('a resposta atrasada não traz a lista de volta ao passado', async () => {
  const shown: string[] = [];
  const show = inOrder<string>((value) => shown.push(value));
  let late!: (value: string) => void;
  const slow = show(new Promise<string>((done) => (late = done)));
  await show(Promise.resolve('nova'));
  late('velha');
  await slow;
  expect(shown).toEqual(['nova']);
});

it('a falha de uma busca velha não desmente a nova', async () => {
  const show = inOrder<string>(() => {});
  let fail!: (err: Error) => void;
  const slow = show(new Promise<string>((_, no) => (fail = no)));
  await show(Promise.resolve('nova'));
  fail(new Error('prazo'));
  await expect(slow).resolves.toBeUndefined();
});

it('uma busca que falha avisa quem pediu e não trava as seguintes', async () => {
  const shown: string[] = [];
  const show = inOrder<string>((value) => shown.push(value));
  await expect(show(Promise.reject(new Error('fora do ar')))).rejects.toThrow('fora do ar');
  await show(Promise.resolve('voltou'));
  expect(shown).toEqual(['voltou']);
});

it('um pedido pendurado tem prazo para virar falha', async () => {
  const fetchMock = vi.fn(async () => new Response('[]', { headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
  const timeout = vi.spyOn(AbortSignal, 'timeout');
  await api.listDevices();
  expect(timeout).toHaveBeenCalledWith(20_000);
  expect((fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1].signal).toBe(timeout.mock.results[0].value);
});
