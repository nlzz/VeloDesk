import { afterEach, expect, it, vi } from 'vitest';
import { WebRTCClient } from '../services/webrtc';

afterEach(() => vi.unstubAllGlobals());

function connect() {
  const created: string[] = [];
  const pc: any = { createDataChannel: (label: string) => (created.push(label), { label }), close() {} };
  vi.stubGlobal('RTCPeerConnection', function () { return pc; });
  vi.stubGlobal('requestAnimationFrame', () => 1); // o próximo quadro ainda não chegou
  vi.stubGlobal('cancelAnimationFrame', () => {});

  const client = new WebRTCClient({} as any, { onDataChannelStateChange() {} } as any);
  client.initializePeerConnection('s1');
  const sent: any[] = [];
  const channel = { label: 'velodesk-input', readyState: 'open', send: (m: string) => sent.push(JSON.parse(m)) };
  pc.ondatachannel({ channel });
  return { client, created, sent };
}

it('usa só o canal aberto pelo agente', () => {
  expect(connect().created).toEqual([]);
});

it('leva o ponteiro ao lugar antes do clique', () => {
  const { client, sent } = connect();
  client.sendInput({ t: 'mm', x: 0.1, y: 0.1 });
  client.sendInput({ t: 'mm', x: 0.5, y: 0.5 });
  client.sendInput({ t: 'md', b: 0 });
  client.sendInput({ t: 'mu', b: 0 });
  expect(sent).toEqual([{ t: 'mm', x: 0.5, y: 0.5 }, { t: 'md', b: 0 }, { t: 'mu', b: 0 }]);
});
