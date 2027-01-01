import { api } from './api';

const TICK_MS = 15_000;

/**
 * Chama `refresh` quando o servidor avisa que algo mudou, a cada 15 segundos e ao voltar para a aba.
 * Devolve a função que encerra tudo.
 */
export function keepFresh(refresh: () => void): () => void {
  let ws: WebSocket | undefined;
  let silent = false; // o servidor ainda não respondeu desde o último ping, ou a conexão caiu

  const update = () => {
    if (!document.hidden) refresh();
  };

  const drop = () => {
    if (!ws) return;
    ws.onopen = ws.onmessage = ws.onclose = null;
    ws.close();
  };

  const open = () => {
    drop();
    silent = false;
    const { protocol, host } = window.location;
    // O login vai no subprotocolo: no endereço, ficaria nos registros do proxy.
    const socket = new WebSocket(`${protocol === 'https:' ? 'wss:' : 'ws:'}//${host}/ws`, `bearer.${api.getToken()}`);
    socket.onopen = () => socket.send(JSON.stringify({ type: 'watch', tenant_id: api.getTenant()?.id }));
    socket.onmessage = (event) => {
      silent = false;
      if (JSON.parse(event.data).type === 'changed') update();
    };
    socket.onclose = () => {
      silent = true;
    };
    ws = socket;
  };

  const tick = () => {
    update();
    // Wi-Fi que caiu ou notebook que dormiu não fecham a conexão: ela só para de responder.
    if (silent) return open();
    silent = true;
    if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'ping' }));
  };

  open();
  const timer = setInterval(tick, TICK_MS);
  document.addEventListener('visibilitychange', update);
  return () => {
    clearInterval(timer);
    document.removeEventListener('visibilitychange', update);
    drop();
  };
}

/** Aplica as respostas na ordem dos pedidos: a que chega depois de uma mais nova é descartada. */
export function inOrder<T>(apply: (value: T) => void): (load: Promise<T>) => Promise<void> {
  let asked = 0;
  let shown = 0;
  return async (load) => {
    const turn = ++asked;
    let value: T;
    try {
      value = await load;
    } catch (err) {
      if (turn < shown) return;
      throw err;
    }
    if (turn < shown) return;
    shown = turn;
    apply(value);
  };
}
