# Lista ao vivo, sem botões falsos — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** O painel mostra em cerca de 1 segundo quem está ligado, sem contato ou em atendimento, por empresa, e deixa de oferecer o que não funciona.

**Architecture:** O hub do `/ws` ganha painéis que acompanham (`watch`) e manda a eles só `changed`, no máximo uma vez por segundo por empresa. O painel responde buscando `GET /api/v1/devices` e `/tickets`, que conferem login, papel e carteira. O estado de cada computador sai da memória do hub; o banco guarda só o último contato.

**Tech Stack:** Go 1.26 (gorilla/websocket, `testing/synctest`), Postgres, React 18 + Tailwind + Vitest.

**Spec:** `docs/superpowers/specs/2026-12-31-presenca-e-funcoes-remotas-design.md`, entrega 1 (decisões 1 a 4, 6, 7, 9 e 10).

## Global Constraints

- Prazo de queda de 45 s, ping a cada 15 s, qualquer mensagem renova o prazo. Último contato dos conectados gravado a cada 5 min.
- No máximo um aviso por segundo. O aviso não leva nome, ID nem empresa. A consulta de 15 s continua como reserva.
- Estados desta entrega: `Ligado`, `Em atendimento com <nome>`, `Sem contato · há N min`. Nunca `Desligado`: isso exige a despedida do agente 1.1.0.
- Sem histórico de liga e desliga. Sem programa novo nos computadores.
- Textos em português do Brasil. Nenhuma dependência nova. Nada de `.env`, IP da VPS ou domínio no repositório.
- Ramificação `lista-ao-vivo`. Commit, push e publicação só com o ok do dono.

## Review Focus

1. A internet do técnico cai ou o notebook dorme, e a conexão morre sem aviso: a lista volta a ser ao vivo sozinha (Task 4).
2. Duas buscas ao mesmo tempo, e a mais antiga responde por último: a lista não volta ao passado (Task 4).
3. Pedido que fica pendurado sem erro: vira falha, e a faixa "Sem atualização" aparece (Task 4).
4. Reconexão do mesmo computador com a conexão velha ainda aberta: nem caído, nem em atendimento por causa da velha (Task 2).
5. Mudança numa empresa não cutuca o painel de outra (Task 2).

---

### Task 1: Prazo de 45 segundos renovado por qualquer mensagem

**Files:** Modify `server/internal/signaling/client.go`. Test: `server/internal/signaling/client_test.go` (novo).

- [x] **Step 1:** Testes em `synctest` sobre `net.Pipe`, com o relógio falso e os prazos reais:
  - `TestSilenceForFortyFiveSecondsDropsTheTerminal`: terminal que não responde ao ping; aos 44 s `Presence` ainda diz ligado, aos 46 s não.
  - `TestAnyMessageKeepsTheTerminal`: mesmo terminal calado manda um `ping` JSON aos 40 s; aos 80 s continua ligado.
  - `TestLastContactIsSavedWhileConnected`: terminal que responde aos pings; depois de 6 min, `LastSeen` no banco tem menos de 5 min.
- [x] **Step 2:** Run: `go test ./internal/signaling/ -run 'Silence|AnyMessage|LastContact'`. Expected: FAIL.
- [x] **Step 3:** `pongWait = 45s`, `pingPeriod = 15s`, `touchEvery = 5min`. Em `ReadPump`, uma função local `alive()` renova o prazo e, se o cliente é terminal e passaram 5 min, chama `Hub.touch`; é chamada no pong e a cada mensagem lida.
- [x] **Step 4:** Mesmo comando. Expected: PASS.

### Task 2: Aviso "algo mudou" e estado do computador

**Files:** Modify `server/internal/signaling/{hub,session,support,message}.go`, `server/internal/api/{devices,tickets,router}.go`. Test: `signaling/watch_test.go` (novo), `handler/websocket_test.go`, `api/presence_test.go` (novo).

**Interfaces — Produces:**
- Mensagens `TypeWatch = "watch"` (painel → servidor, com `tenant_id` opcional) e `TypeChanged = "changed"` (servidor → painel, só com `type`).
- `func (h *Hub) Changed(tenantID uuid.UUID)`: agenda um aviso para daqui a 1 s; pedidos enquanto isso se juntam. Recebem os painéis da empresa. O master, que não tem empresa no login, diz no `watch` qual está vendo (`tenant_id`): cada consulta dele grava na auditoria, e avisos de outras empresas encheriam a cadeia.
- `func (h *Hub) Presence(deviceID uuid.UUID) (online bool, attendedBy string)`; substitui `IsOnline`.
- `GET /api/v1/devices`: `status` é `ONLINE`, `BUSY` ou `OFFLINE`; campos novos `attended_by`, `company_name` e `seconds_since_seen` (contado pelo servidor).

- [x] **Step 1:** Testes:
  - `TestPanelsLearnOnlyThatSomethingChanged`: registro, queda, aprovação, fim de sessão e chamado geram exatamente `{"type":"changed"}`; dez mudanças no mesmo segundo geram um; um pedido recusado não gera; quem não é usuário do painel não acompanha; painel que saiu não recebe.
  - `TestTheNoticeStaysInTheCompany`: mudança na Alfa não chega à Beta; chega ao master que está vendo a Alfa.
  - `TestOnlyTheCurrentConnectionCounts`: sessão aprovada → `Presence` devolve o nome; o terminal reconecta com a conexão velha aberta → ligado e sem ninguém; a velha cai → continua ligado.
  - `TestTheListSaysWhoIsAttending` (API): `BUSY` com `attended_by` para o técnico da carteira; o técnico de outra empresa não vê o computador; `company_name` certo; parado há 3 min dá `seconds_since_seen` entre 180 e 185.
  - `TestABlockedUserLearnsNothing` (API): bloqueado com o painel aberto recebe 401 em `/devices`.
  - Mudar o status de um chamado avisa os painéis.
- [x] **Step 2:** Run: `go test ./internal/...`. Expected: FAIL.
- [x] **Step 3:** Hub ganha `watchers map[*Client]struct{}` e `notices map[uuid.UUID]bool`. `watch` inscreve e responde `changed` na hora, para o painel buscar o que perdeu. `Changed` é chamado em: fim de `handleRegister`, `UnregisterClient` do terminal atual, aprovação, `recordEnd`, `openTicket`, e criação e mudança de status de chamado pela API (`NewTicketHandler(store, auditMgr, sigHub)`).
- [x] **Step 4:** `go vet ./... ; go test ./...`. Expected: PASS.

### Task 3: O navegador não registra mais envio de arquivo

**Files:** Modify `server/internal/api/sessions.go`, `router.go`, `server/internal/database/schema.sql`. Test: `api/rbac_m1_test.go`.

- [x] **Step 1:** No lugar do POST do auditor: o gerente faz POST em `/sessions/sess-corp/transfers` e recebe 405; nada entra em `ListFileTransfers` nem `FILE_TRANSFER` na auditoria.
- [x] **Step 2:** Run: `go test ./internal/api/ -run RBAC`. Expected: FAIL (201).
- [x] **Step 3:** Remover o `case http.MethodPost` e o `auditMgr` de `SessionHandler`. Em `schema.sql`, tirar o `DEFAULT 'COMPLETED'` do `CREATE` e acrescentar `ALTER TABLE file_transfers ALTER COLUMN status DROP DEFAULT;`.
- [x] **Step 4:** Mesmo comando. Expected: PASS.

### Task 4: O painel se mantém atualizado

**Files:** Create `viewer/src/services/live.ts`. Modify `viewer/src/services/api.ts`, `viewer/src/components/dashboard/OfficeDashboard.tsx`. Test: `viewer/src/test/live.test.ts`.

**Interfaces — Produces:**
- `keepFresh(refresh: () => void): () => void`: abre o `/ws` com o login no subprotocolo `bearer.<token>`, manda `watch`, chama `refresh` a cada `changed`, a cada 15 s e ao voltar para a aba; com a aba escondida não chama. A cada 15 s manda `ping`; sem resposta até o próximo, ou se a conexão caiu, abre outra. Devolve a função que encerra tudo.
- `inOrder<T>(apply: (value: T) => void): (load: Promise<T>) => Promise<void>`: aplica as respostas na ordem dos pedidos e descarta a que chega depois de uma mais nova.
- `RemoteDevice` ganha `attended_by?`, `company_name?`, `seconds_since_seen`.

- [x] **Step 1:** Testes com `WebSocket` falso e relógio falso: cada regra acima; conexão muda por 30 s é trocada; depois de encerrar, nada mais é chamado; resposta velha descartada; `api.request` leva um `signal` de prazo.
- [x] **Step 2:** Run: `npm test -- live`. Expected: FAIL.
- [x] **Step 3:** Implementar. Em `api.request`, `signal: AbortSignal.timeout(20_000)` (o servidor já desiste em 15 s). No `OfficeDashboard`, a busca de fundo e a manual usam o mesmo `inOrder`, e a falha marca a hora da última atualização boa.
- [x] **Step 4:** Mesmo comando. Expected: PASS.

### Task 5: Lista por empresa

**Files:** Create `viewer/src/utils/devices.ts`. Modify `viewer/src/components/dashboard/DevicesView.tsx`, `viewer/package.json`, `package.json`, `package-lock.json`. Test: `viewer/src/test/devices.test.ts`.

**Interfaces — Produces:**
- `groupByCompany(devices, query, ownName): { name: string; devices: RemoteDevice[]; on: number }[]`: busca por nome, ID ou empresa, sem diferenciar acento nem maiúscula; ordem por empresa e nome, com números em ordem natural; computadores sem empresa-cliente ficam sob o nome da própria empresa. O estado não entra na ordem.
- `deviceState(d): { text: string; look: 'on' | 'busy' | 'lost' }` e `ago(seconds): string`: `agora há pouco` (menos de 1 min), `há 3 min`, `há 2 h`, `há 5 dias`, `há 1 dia`.

- [x] **Step 1:** Testes: textos dos três estados e dos limites 59 s, 60 s, 59 min, 60 min, 24 h e 48 h; a mesma lista com estados trocados sai na mesma ordem; `CAIXA-2` antes de `CAIXA-10`; "clinica" acha "Clínica".
- [x] **Step 2:** Run: `npm test -- devices`. Expected: FAIL.
- [x] **Step 3:** Implementar e trocar a tabela por seções. Cabeçalho `4 ligados de 6 · atualizado agora`; parada, vira a faixa `Sem atualização desde 14:32` e as cores se apagam. Cada estado tem cor, forma e texto. Abaixo de 640 px, cada computador é um cartão com o botão na largura toda. "Conectar" só no ligado. Sai o `@tanstack/react-table`, que só essa tabela usava.
- [x] **Step 4:** `npm test ; npx tsc --noEmit`. Expected: PASS.

**Ruling:** o desenho fala em manter a página atual. Sem a tabela não há páginas: a lista é uma só, e o que se mantém é a posição da rolagem.

### Task 6: Saem os botões falsos

**Files:** Delete `viewer/src/components/{FileTransferModal,InSessionChat}.tsx`. Modify `ControlToolbar.tsx`, `RemoteSession.tsx`, `OfficeDashboard.tsx`, `AuditView.tsx`, `services/{api,webrtc}.ts`.

- [x] **Step 1:** Remover Arquivos, Chat, Ctrl+Alt+Del e Win+L, com `sendControl`, `logFileTransfer` e `FileTransferRecord`. Na auditoria, `FILE_TRANSFER` aparece como `Envio não comprovado`.
- [x] **Step 2:** `npx tsc --noEmit ; npm test`; `grep` por `sendControl|logFileTransfer|ctrl_alt_del|win_l|InSessionChat|FileTransferModal` em `viewer/src` vazio.

### Task 7: Prova de ponta a ponta

- [x] Suítes inteiras de Go e do painel; testes de Postgres no PGlite; `npm run build` e o binário Linux.
- [x] Com servidor local e o agente de verdade, cronometrar: ligar, fechar, cortar a rede, reiniciar o servidor, atender com dois painéis abertos, cortar a internet do técnico. Ver a tela no navegador, também em 375 px.
  - Resultado: ligar 1,0 s; fechar 1,0 s; cortar a rede 44 s; rede de volta 3 s; atendimento aprovado 1,0 s nos dois painéis; internet do técnico cortada 44 s; painel avisa "Sem atualização" 12 s depois de o servidor cair; servidor de volta, painel em 4 s e computador em 14 s.
  - O agente de verdade fez ligar, fechar, rede e reinício. Os atendimentos foram com um terminal simulado: neste PC o agente aprova e não transmite (decisão 25 do desenho da atualização automática).
- [x] Atualizar `docs/DECISOES.md`. `docs/ARQUITETURA_VELODESK.md` é o retrato antigo e fica como está.
- [x] Revisar a mudança inteira contra o desenho.
