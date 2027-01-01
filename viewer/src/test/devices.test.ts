import { expect, it } from 'vitest';
import { RemoteDevice } from '../services/api';
import { ago, deviceState, groupByCompany } from '../utils/devices';

const device = (hostname: string, company: string, more: Partial<RemoteDevice> = {}): RemoteDevice => ({
  id: hostname,
  tenant_id: 't',
  agent_id: '123-456-789',
  hostname,
  status: 'ONLINE',
  last_seen: '',
  seconds_since_seen: 0,
  ...(company && { client_company_id: `id-${company}`, company_name: company }),
  ...more,
});

it('conta o tempo sem contato em palavras curtas', () => {
  const minute = 60;
  const hour = 60 * minute;
  const day = 24 * hour;
  expect([0, 59, minute, 3 * minute + 20, hour - 1, hour, day - 1, day, 2 * day, 40 * day].map(ago)).toEqual([
    'agora há pouco', 'agora há pouco', 'há 1 min', 'há 3 min', 'há 59 min', 'há 1 h', 'há 23 h', 'há 1 dia', 'há 2 dias', 'há 40 dias',
  ]);
});

it('só diz o que o servidor sabe: sem contato não é desligado', () => {
  expect(deviceState(device('A', ''))).toEqual({ look: 'on', text: 'Ligado' });
  expect(deviceState(device('A', '', { status: 'BUSY', attended_by: 'Carlos' }))).toEqual({ look: 'busy', text: 'Em atendimento com Carlos' });
  expect(deviceState(device('A', '', { status: 'OFFLINE', seconds_since_seen: 180 }))).toEqual({ look: 'lost', text: 'Sem contato · há 3 min' });
});

it('diz por que o computador saiu, quando ele avisou', () => {
  const left = (goodbye?: string) => deviceState(device('A', '', { status: 'OFFLINE', seconds_since_seen: 180, goodbye }));
  expect(left('shutdown')).toEqual({ look: 'off', text: 'Desligado ou reiniciando · há 3 min' });
  expect(left('suspend')).toEqual({ look: 'off', text: 'Suspenso · há 3 min' });
  expect(left('logoff')).toEqual({ look: 'off', text: 'Saiu do Windows · há 3 min' });
  expect(left('closed')).toEqual({ look: 'off', text: 'Programa fechado · há 3 min' });
  for (const unknown of [undefined, '', 'constructor']) {
    expect(left(unknown)).toEqual({ look: 'lost', text: 'Sem contato · há 3 min' });
  }
  expect(deviceState(device('A', '', { goodbye: 'suspend' })).text).toBe('Ligado');
});

const office = [
  device('CAIXA-10', 'Padaria Sol'),
  device('recepcao', 'Clínica Vida', { status: 'BUSY' }),
  device('SERVIDOR', ''),
  device('CAIXA-2', 'Padaria Sol', { status: 'OFFLINE', agent_id: '987-654-321' }),
  device('CONSULTORIO', 'Clínica Vida'),
];
const shape = (devices: RemoteDevice[], query = '') =>
  groupByCompany(devices, query, 'Minha Empresa').map((g) => `${g.name} ${g.on}/${g.devices.length}: ${g.devices.map((d) => d.hostname).join(' ')}`);

it('agrupa por empresa, em ordem de nome, e conta os ligados', () => {
  expect(shape(office)).toEqual([
    'Clínica Vida 2/2: CONSULTORIO recepcao',
    'Minha Empresa 1/1: SERVIDOR',
    'Padaria Sol 1/2: CAIXA-2 CAIXA-10',
  ]);
});

it('a ordem não muda quando o estado muda ou o servidor manda em outra ordem', () => {
  const flipped = [...office].reverse().map((d) => ({ ...d, status: 'OFFLINE' as const }));
  const names = (list: RemoteDevice[]) => groupByCompany(list, '', 'Minha Empresa').flatMap((g) => g.devices.map((d) => d.hostname));
  expect(names(flipped)).toEqual(names(office));
});

it('duas empresas de mesmo nome não se misturam', () => {
  const twins = [device('A', 'Farmácia', { client_company_id: 'x' }), device('B', 'Farmácia', { client_company_id: 'y' })];
  expect(shape(twins)).toEqual(['Farmácia 1/1: A', 'Farmácia 1/1: B']);
});

it('busca por nome, ID ou empresa, sem ligar para acento e maiúscula', () => {
  expect(shape(office, 'clinica')).toEqual(['Clínica Vida 2/2: CONSULTORIO recepcao']);
  expect(shape(office, ' RECEPÇÃO ')).toEqual(['Clínica Vida 1/1: recepcao']);
  expect(shape(office, '987-654')).toEqual(['Padaria Sol 0/1: CAIXA-2']);
  expect(shape(office, 'minha empresa')).toEqual(['Minha Empresa 1/1: SERVIDOR']);
  expect(shape(office, 'nada disso')).toEqual([]);
});
