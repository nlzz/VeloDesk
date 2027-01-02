import { RemoteDevice } from '../services/api';

export function ago(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  if (minutes < 1) return 'agora há pouco';
  if (minutes < 60) return `há ${minutes} min`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `há ${hours} h`;
  const days = Math.floor(hours / 24);
  return days === 1 ? 'há 1 dia' : `há ${days} dias`;
}

/** O que o programa disse ao sair. O Windows não conta se vai desligar ou reiniciar. */
const GOODBYES = new Map([
  ['shutdown', 'Desligado ou reiniciando'],
  ['suspend', 'Suspenso'],
  ['logoff', 'Saiu do Windows'],
  ['closed', 'Programa fechado'],
]);

/** Sem contato não é "desligado": energia, internet e travamento parecem iguais daqui. */
export function deviceState(device: RemoteDevice): { look: 'on' | 'busy' | 'off' | 'lost'; text: string } {
  const goodbye = GOODBYES.get(device.goodbye ?? '');
  switch (device.status) {
    case 'ONLINE':
      return { look: 'on', text: 'Ligado' };
    case 'BUSY':
      return { look: 'busy', text: `Em atendimento com ${device.attended_by}` };
    default:
      return { look: goodbye ? 'off' : 'lost', text: `${goodbye ?? 'Sem contato'} · ${ago(device.seconds_since_seen)}` };
  }
}

export interface CompanyDevices {
  id: string;
  name: string;
  devices: RemoteDevice[];
  on: number;
}

const plain = (text: string) => text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().trim();
const byName = new Intl.Collator('pt-BR', { numeric: true, sensitivity: 'base' }).compare;

/** Ordem por empresa e nome: a lista não pula quando um computador liga ou cai. */
export function groupByCompany(devices: RemoteDevice[], query: string, ownName: string): CompanyDevices[] {
  const wanted = plain(query);
  const groups = new Map<string, CompanyDevices>();
  for (const device of devices) {
    const id = device.client_company_id ?? '';
    const name = device.company_name ?? ownName;
    if (!plain(`${device.hostname} ${device.agent_id} ${name}`).includes(wanted)) continue;
    const group = groups.get(id) ?? { id, name, devices: [], on: 0 };
    group.devices.push(device);
    if (device.status !== 'OFFLINE') group.on++;
    groups.set(id, group);
  }
  for (const group of groups.values()) {
    group.devices.sort((a, b) => byName(a.hostname, b.hostname) || byName(a.agent_id, b.agent_id));
  }
  return [...groups.values()].sort((a, b) => byName(a.name, b.name) || byName(a.id, b.id));
}
