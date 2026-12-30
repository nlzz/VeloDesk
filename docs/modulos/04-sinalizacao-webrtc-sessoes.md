# Módulo 4 — Sinalização WebRTC, Controle de Sessão e Roteamento Seguro

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Documento Principal:** [Arquitetura VeloDesk (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 3 — Gate Local Fail-Closed & Sinalização Autorizada (em conjunto com o [Módulo 3](./03-autorizacao-baixo-nivel-terminal.md))  
> **Tag Git Alvo:** `v2.3.0-phase3`  
> **Posição no DAG:**  
> - **Depende de:** [Módulo 1 — Identidade, Multi-Tenancy, RBAC e Carteira](./01-identidade-tenancy-carteira.md), [Módulo 2 — Identidade, Provisionamento e Autenticação de Terminais](./02-autenticacao-terminais-enrollment.md), [Módulo 3 — Motor de Autorização em Baixo Nível no Terminal](./03-autorizacao-baixo-nivel-terminal.md)  
> - **Dependentes diretos/indiretos:** [Módulo 5 — Auditoria Forense e Monitoramento Corporativo](./05-auditoria-monitoramento-corporativo.md), [Módulo 6 — Portais Segregados e Viewer Web/Tauri](./06-interface-portais-viewer.md), [Módulo 7 — Infraestrutura, Deploy, Distribuição e Observabilidade](./07-infraestrutura-deploy-observabilidade.md)

---

## 1. Escopo e Objetivos

O **Módulo 4** governa o plano de sinalização WebRTC (`/ws`), o plano de eventos em tempo real (`/ws/hub`), o provisionamento autenticado de credenciais STUN/TURN (`/api/v1/turn-credentials`), a máquina de estados pré-consentimento de sessões remotas e os contratos de transporte P2P/Data Channels (`velodesk-input` e `velodesk-control`) entre o `velodesk-server` (Go), o `velodesk-agent` (Rust) e o `velodesk-viewer` (Web/Tauri).

Seus objetivos centrais são:
1. Vincular criptograficamente cada conexão WebSocket `/ws` à identidade autenticada (`claims` JWT do operador ou credencial de dispositivo do agente), eliminando descarte de contexto de autorização.
2. Impor uma **máquina de estados pré-consentimento** no `signaling.Hub` onde nenhuma `Session` é vinculada e nenhuma credencial efêmera Coturn (`TURNCredentials`) é emitida para o operador **antes** da aprovação explícita do `AuthorizationGate` local no terminal.
3. Aplicar isolamento por `tenant_id`, perfil do terminal (`CLIENT_ON_DEMAND` vs. `CORPORATE_MANAGED`), carteira de clientes (`PortfolioAssignment`) e *rate-limiting* por `(operator_user_id, target_id)` antes de encaminhar qualquer pedido ao terminal.
4. Garantir persistência automática do ciclo de vida de sessões (`sessions`), transferências de arquivo (`file_transfers`) com verificação SHA-256 + AMSI, e filtragem estrita de `/ws/hub` e `/api/v1/sessions` por papel e carteira.

---

## 2. Responsabilidades e Fronteiras

### O que ESTE módulo faz
- **Retenção de identidade no `/ws`:** extrai e valida `JWTClaims` em `Handler.HandleWebSocket` (`server/internal/handler/websocket.go`) e armazena `TenantID`, `UserID`, `Role`, `ClientScope` e `DeviceID` diretamente em `signaling.Client` (`server/internal/signaling/client.go`).
- **Orquestração pré-consentimento (`signaling.Hub`):** gerencia a transição `connect_request` $\rightarrow$ validação de RBAC/carteira/rate-limit $\rightarrow$ `pending_request_id` $\rightarrow$ `incoming_connection` / desafio ao agente $\rightarrow$ `consent_approved` / `consent_denied` $\rightarrow$ criação de `Session` + `connect_ack` + `TURNCredentials`.
- **Rate-limiting e proteção anti-força bruta no plano de sinalização:** limita requisições por par `(operator_user_id, target_id)` e propaga bloqueios/cooldown do `AuthorizationGate` sem revelar informações indevidas sobre terminais fora da carteira.
- **Autenticação obrigatória de `/api/v1/turn-credentials`:** remove a exposição não autenticada em `server/cmd/server/main.go:69` e exige `AuthMiddleware` + política de sessão ativa.
- **Persistência automática de sessões e status:** grava `SESSION_STARTED` / `SESSION_ENDED` em `sessions` e `audit_events` automaticamente no `signaling.Hub` (sem depender de chamada manual posterior do frontend) e sincroniza `BUSY` / `ONLINE` / `OFFLINE` em `devices`.
- **Filtragem de `/ws/hub` e `/api/v1/sessions`:** exige autenticação no `/ws/hub` para canais de tenant/dispositivos (removendo assinatura anônima via `?tenant=<slug>`), escopa `BroadcastToTenant` por carteira/papel e restringe `/api/v1/sessions` às sessões autorizadas do operador.
- **Contratos de Data Channels (`velodesk-input` e `velodesk-control`):** especifica o protocolo binário/JSON de entrada, chat em sessão, sincronização de área de transferência (conforme política), troca de monitor e transferência de arquivos em chunks de 64 KB com SHA-256 + quarentena AMSI.

### O que este módulo NÃO faz
- **Não** define papéis RBAC nem regras de atribuição de carteiras (responsabilidade do [Módulo 1](./01-identidade-tenancy-carteira.md)).
- **Não** substitui a validação criptográfica de enrollment do agente (responsabilidade do [Módulo 2](./02-autenticacao-terminais-enrollment.md)).
- **Não** decide localmente código rotativo, switch local, preempção `SendInput` nem captura WGC/DXGI em `Session 0` (responsabilidade do [Módulo 3](./03-autorizacao-baixo-nivel-terminal.md)).
- **Não** coleta nem armazena telemetria passiva de processos/janelas corporativas (responsabilidade do [Módulo 5](./05-auditoria-monitoramento-corporativo.md)).
- **Não** renderiza interface React/Tauri (responsabilidade do [Módulo 6](./06-interface-portais-viewer.md)).

---

## 3. Entidades, Estados e Contratos de Interface/Dados

### 3.1 Extensão de `signaling.Client` e `signaling.Hub`

O `signaling.Client` (`server/internal/signaling/client.go`) deixa de ser uma estrutura anônima pós-handshake e passa a reter o contexto autenticado validado no upgrade WebSocket:

```go
type ClientClaimsContext struct {
    TenantID        uuid.UUID
    UserID          uuid.UUID // uuid.Nil quando Role == RoleAgent
    DeviceID        uuid.UUID // uuid.Nil quando Role == RoleViewer
    AgentID         string    // ID canônico do terminal autenticado
    ActorRole       string    // PLATFORM_PROVIDER, COMPANY_ADMIN, INTERNAL_IT_SUPPORT, SUPPORT_AGENT, CLIENT_ENDPOINT, CORPORATE_ENDPOINT
    TerminalProfile string    // CLIENT_ON_DEMAND | CORPORATE_MANAGED (para RoleAgent)
    ClientCompanyID *uuid.UUID
    BreakGlassID    *uuid.UUID
}
```

Regras de consistência no registro (`handleRegister` em `server/internal/signaling/hub.go`):
1. Um cliente cujo token JWT/credencial pertença a papel de operador (`SUPPORT_AGENT`, `COMPANY_ADMIN`, `INTERNAL_IT_SUPPORT`, etc.) **nunca** pode executar `TypeRegister` como `RoleAgent`.
2. Um agente autenticado só pode registrar o `AgentID` vinculado às suas credenciais de enrollment ([Módulo 2](./02-autenticacao-terminais-enrollment.md)), impedindo sequestro de `h.agents[agentID]` por colisão ou spoofing.
3. A chave interna de indexação de agentes online no `Hub` passa a ser escopada por `(tenant_id, agent_id)` (ou `device_id` UUID único), garantindo que não haja colisão cross-tenant.

### 3.2 Máquina de Estados Pré-Consentimento (`handleConnectRequest`)

Diferente do fluxo atual (`hub.go:217-258`), que compara `agent.PasswordHash != msg.PasswordHash` em memória e imediatamente cria `Session` + envia `connect_ack` com `TURNCredentials` antes de o terminal responder, o fluxo obrigatório é:

```text
[IDLE]
  │  Viewer -> Server: connect_request(target_id, consent_proof, requested_mode)
  ▼
[VALIDATING_AUTHZ]
  ├─ Falha JWT / Tenant / Perfil / Carteira / Rate-Limit
  │     └─► Server -> Viewer: connect_error(code="forbidden" | "rate_limited" | "offline")
  ▼
[PENDING_CONSENT]  (sem Session ativa; sem TURNCredentials; TTL = 30s)
  │  Server gera pending_request_id e envia:
  │  Server -> Agent: incoming_connection(pending_request_id, operator_user_id, operator_name, operator_role, terminal_profile, server_challenge_sig, [break_glass_token], consent_proof, expires_at)
  │
  ├─ Timeout (30s) ou desconexão do peer
  │     └─► Server -> Viewer: connect_error(code="consent_timeout")
  │     └─► Server -> Agent: cancel_pending_request(pending_request_id)
  │
  ├─ Agent (AuthorizationGate) -> Server: consent_denied(pending_request_id, reason)
  │     └─► reason ∈ {switch_off, invalid_code, cooldown_active, policy_denied, user_rejected}
  │     └─► Server registra tentativa negada (audit_events se aplicável) e envia:
  │         Server -> Viewer: connect_error(code=reason)
  │
  └─ Agent (AuthorizationGate) -> Server: consent_approved(pending_request_id, lease_id, granted_capabilities)
        │  SOMENTE AQUI:
        │  1. Cria Session em memória + persiste em `sessions` (status = ACTIVE)
        │  2. Atualiza `devices.status = 'BUSY'`
        │  3. Grava `SESSION_STARTED` / `CONSENT_GRANTED` em `audit_events`
        │  4. Gera credenciais Coturn HMAC-SHA1 com TTL limitado
        │  5. Server -> Viewer: connect_ack(session_id, target_id, turn_credentials)
        ▼
[SESSION_ACTIVE]
  │  WebRTC Offer / Answer / ICE Candidates trafegam com session_id validado
  │  Kill Switch / Disconnect / Peer Drop -> encerra `sessions` + `SESSION_ENDED` + `devices.status = 'ONLINE'`
  ▼
[CLOSED]
```

### 3.3 Contratos de Mensagens de Sinalização (`server/internal/signaling/message.go`)

Novos tipos e extensões do envelope JSON em `/ws`:
- `connect_request`: inclui `target_id`, `consent_proof` (código temporário de Fluxo 1 ou marcador de solicitação interativa), `operator_info` (informativo; a identidade autoritativa vem das `ClientClaimsContext` do servidor).
- `incoming_connection`: carregada pelo servidor com `pending_request_id` (`request_id`), `operator_user_id`, `operator_name`, `operator_role`, `terminal_profile`, `consent_proof`, `expires_at`, `server_challenge_sig` (assinatura HMAC/Ed25519 do servidor sobre `request_id + target_id + operator_user_id + operator_role + terminal_profile + expires_at`) e `break_glass_token` opcional (obrigatório quando `operator_role == PLATFORM_PROVIDER`).
- `webrtc_reoffer`: mensagem opcional de renegociação SDP/ICE-restart durante a sessão caso o transporte do peer precise restabelecer conectividade sem derrubar o lease autorizado.
- `consent_approved`: enviado exclusivamente pelo `RoleAgent` com `pending_request_id`, `lease_id`, `consent_mode` (`CODE_ONLY`, `SWITCH_ONLY`, `SWITCH_AND_CODE`, `CORPORATE_MANAGED`) e `capabilities` (`video`, `input`, `file_transfer`, `clipboard`).
- `consent_denied`: enviado pelo `RoleAgent` com `pending_request_id`, `reason` (`switch_off`, `invalid_code`, `cooldown_active`, `policy_denied`, `user_rejected`) e opcionalmente `retry_after_seconds`.
- `cancel_pending_request`: enviado pelo servidor ao agente quando o operador cancela ou expira o timeout de 30s.

### 3.4 Rate-Limiting por `(operator_user_id, target_id)`

Para mitigar enumeração e força bruta contra códigos de 6–8 dígitos no Fluxo 1:
- **Janela no Servidor:** máximo de **5 tentativas** de `connect_request` por tupla `(operator_user_id, target_id)` em janela deslizante de 5 minutos, além de limite secundário por `operator_user_id` global (ex.: 20 solicitações/minuto) para impedir varredura horizontal entre terminais da carteira.
- **Sincronia com o Cooldown do Agente:** se o `AuthorizationGate` retornar `cooldown_active` com `retry_after_seconds`, o `signaling.Hub` aplica bloqueio imediato no servidor pelo mesmo intervalo antes de voltar a encaminhar desafios ao agente.
- **Não-vazamento de existência:** quando `target_id` pertence a outro `tenant_id`, a outro `terminal_profile` não permitido (`CORPORATE_MANAGED` para `SUPPORT_AGENT`) ou a cliente fora da carteira, o servidor retorna resposta genérica uniforme (`403`/`target_unavailable`) sem vazar status `ONLINE`/`OFFLINE`.

### 3.5 Autenticação Obrigatória em `/api/v1/turn-credentials`

No código atual (`server/cmd/server/main.go:69` e `server/internal/handler/websocket.go:103-119`), `GET /api/v1/turn-credentials` é público e gera credenciais HMAC-SHA1 para qualquer `client_id` arbitrário. Na arquitetura alvo:
1. A rota é movida para dentro de `SetupRouter` protegida por `authMiddleware` (e validação de tenant ativo).
2. O parâmetro `client_id` arbitrário via query string é ignorado para emissão livre; o `username` da credencial TURN passa a derivar de `claims.UserID` (ou `claims.DeviceID`) combinado com janela temporal curta (`TURN_TTL_SECONDS` reduzido para sessões, ex.: 3600s em vez de 86400s quando em uso sob demanda), opcionalmente vinculada a uma sessão/pending request válida.

### 3.6 Persistência Automática de `sessions` e `file_transfers`

1. **`sessions`:**
   - Criada no banco (`PostgresStore.CreateSession`) **automaticamente** no instante em que `consent_approved` promove a conexão para `SESSION_ACTIVE`.
   - Encerrada (`PostgresStore.CloseSession`) **automaticamente** em `handleDisconnect`, `UnregisterClient` (queda abrupta de rede) ou sinalização de `KILL_SWITCH_TRIGGERED` pelo agente, calculando `ended_at` e `duration_seconds` com carimbo UTC sincronizado via Chrony e gravando `SESSION_ENDED` na cadeia `audit_events`.
2. **`file_transfers`:**
   - O registro em `/api/v1/sessions/{id}/transfers` exige verificação de propriedade da sessão (o operador ou agente deve pertencer à sessão e ao `tenant_id`) e status real reportado após confirmação de hash SHA-256 + resultado da varredura Windows AMSI (`COMPLETED`, `QUARANTINED`, `BLOCKED_AMSI`, `HASH_MISMATCH`), gravando `FILE_TRANSFER` na cadeia `audit_events`.

### 3.7 Filtragem de `/ws/hub` e `/api/v1/sessions` por Carteira e `CLIENT_ON_DEMAND`

1. **Remoção do acesso anônimo no `/ws/hub` (`server/internal/api/router.go:96-147`):**
   - Assinatura em `tenantSubs` passa a exigir JWT válido; conexões sem token que informam apenas `?tenant=<slug>` **não** podem mais receber eventos `BroadcastToTenant` (`device_status`, `new_ticket`, `file_transfer_alert`, etc.).
   - Clientes finais em atendimento de chamado usam exclusivamente token assinado de escopo restrito ao `ticket_id` (`ticket_token`), inscrevendo-se somente em `ticketSubs[ticketID]`.
2. **Filtragem de broadcasts por papel e carteira (`server/internal/hub/hub.go`):**
   - `Subscriber` armazena `UserID`, `Role`, `AllowedClientCompanyIDs` (para `SUPPORT_AGENT`) e `TerminalScope`.
   - Eventos `device_status`, `new_ticket`, `ticket_update`, `file_transfer_alert` carregam metadados de roteamento (`terminal_profile`, `client_company_id`, `session_id`):
     - `SUPPORT_AGENT`: recebe **apenas** eventos de terminais `CLIENT_ON_DEMAND` cuja `client_company_id` está em sua carteira. Nunca recebe eventos de `CORPORATE_MANAGED` nem de monitoramento corporativo.
     - `INTERNAL_IT_SUPPORT`: recebe apenas eventos de `CORPORATE_MANAGED` de TI interna (nunca monitoramento passivo).
     - `COMPANY_ADMIN` / `CORPORATE_AUDITOR`: recebem eventos do próprio `tenant_id` conforme escopo do canal.
3. **Filtragem de `/api/v1/sessions`, `/api/v1/groups` e `/api/v1/tags` (`server/internal/api/sessions.go`, `devices.go`):**
   - A tabela `sessions` incorpora as colunas desnormalizadas `client_company_id` e `terminal_profile` (alinhadas ao [Módulo 1](./01-identidade-tenancy-carteira.md)) para filtragem direta e auditável sem depender de join frágil por `agent_id`.
   - `GET /api/v1/sessions` (e `GET /api/v1/sessions/{id}/transfers`) para `SUPPORT_AGENT` retorna apenas sessões com `terminal_profile = 'CLIENT_ON_DEMAND'` cujo `client_company_id` pertence à sua carteira ativa, nunca expondo sessões corporativas internas de `COMPANY_ADMIN` ou `INTERNAL_IT_SUPPORT`.
   - `GET /api/v1/groups` e `GET /api/v1/tags` também são filtrados para `SUPPORT_AGENT` de modo a retornar apenas grupos/etiquetas vinculados a dispositivos `CLIENT_ON_DEMAND` de sua carteira (nunca expondo grupos/etiquetas internos de estações corporativas).
   - `POST /api/v1/sessions` manual deixa de criar sessões arbitrárias fora do ciclo validado pelo `signaling.Hub` (mantendo-se apenas para leitura/encerramento autenticado ou sincronização idempotente vinculada à sessão ativa).

### 3.8 Canais de Dados WebRTC (`velodesk-input` & `velodesk-control`) e Persistência UAC em `Session 0`

| Canal | Configuração SCTP | Direção | Payload & Segurança |
| :--- | :--- | :--- | :--- |
| `velodesk-input` | `ordered: false`, `maxRetransmits: 0` | Viewer $\rightarrow$ Agent | JSON compacto (`mm`, `md`, `mu`, `kd`, `ku`, `wh`). No agente, só alcança `DefaultInputInjector` se o `AuthorizationGate` estiver `AUTHORIZED`, a capability `input` estiver concedida e `InputPreemptionManager` (3s) não estiver bloqueado. |
| `velodesk-control` | `ordered: true` | Bidirecional | Mensagens estruturadas com validação estrita de tamanho máximo e tipo: `chat`, `clipboard_sync` (habilitável/desabilitável por política), `switch_monitor`, `system_shortcut` (ex.: `ctrl_alt_del` mediado por SAS em `Session 0`), `file_start` / `file_chunk` (64 KB) / `file_end` (validação SHA-256 + quarentena `%LOCALAPPDATA%\VeloDesk\quarantine` + `AmsiScanBuffer`) e `kill_switch_ack`. |

**Persistência da `WebRtcSession` em `Session 0` (`SYSTEM`) durante transições UAC (`Default` <-> `Winlogon`):**
- A `PeerConnection` (`WebRtcSession`) reside no processo persistente `Session 0` (`SYSTEM`) — junto ao `SignalingClient` e ao `AuthorizationGate` — e **não** no worker gráfico efêmero.
- Quando ocorre elevação UAC ou bloqueio (`Default` <-> `Winlogon`), o serviço `Session 0` substitui apenas o worker gráfico de captura/input; o novo worker conecta-se via **Named Pipe IPC autenticado** para enviar NALUs H.264 codificadas ao `Session 0` (para transmissão contínua na trilha RTP) e receber eventos de `velodesk-input` para `DefaultInputInjector`, mantendo os túneis ICE/DTLS-SRTP ininterruptos.
- Caso ocorra queda temporária de rede ou troca de interface durante a sessão, o protocolo prevê fallback com **ICE-restart / `webrtc_reoffer`** mantendo o mesmo `session_id` e lease validado no `AuthorizationGate`.

---

## 4. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Zero credencial TURN antes do consentimento:** evita consumo abusivo do relay Coturn na VPS e impede descoberta de rede ou tentativa de conexão WebRTC em máquinas cujo cliente não autorizou o atendimento.
2. **Privacidade do cliente final vs. isolamento da carteira:** `SUPPORT_AGENT` não consegue conectar, assinar eventos `/ws/hub` ou consultar histórico `/api/v1/sessions` de qualquer máquina fora da carteira ou de máquinas `CORPORATE_MANAGED`.
3. **Integridade de arquivos transferidos (Art. 46 LGPD):** todo arquivo recebido no canal `velodesk-control` passa obrigatoriamente por verificação do SHA-256 por chunk/arquivo completo e varredura via Windows AMSI (`agent/src/privacy/amsi.rs`) antes de sair da quarentena; detecções geram descarte imediato e registro `BLOCKED_AMSI` em `file_transfers` e `audit_events`.
4. **Criptografia de transporte:** sinalização via WSS (TLS) e mídia/Data Channels via WebRTC DTLS-SRTP obrigatório. Nenhuma senha em texto puro trafega na sinalização.
5. **Concorrência segura em Go (`velodesk-standards.md`):** goroutines de `ReadPump`, `WritePump` e `PumpSubscriber` vinculadas a cancelamento limpo de contexto/canal, sem vazamento de goroutines quando o peer cai.

---

## 5. Dependências no DAG (Estritamente Acíclicas)

```text
M1 (RBAC & Carteira) ──► M2 (Auth Terminais) ──► M3 (Gate Local Agent) ──► M4 (Sinalização & Sessões)
                                                                                  │
                                                      ┌───────────────────────────┼──────────────────────────┐
                                                      ▼                           ▼                          ▼
                                            M5 (Auditoria/Monit.)       M6 (Portais & Viewer)      M7 (Infra & Deploy)
```

- **Entradas consumidas de M1–M3:** matriz de papéis e carteiras (M1), autenticação de agentes e `device_id` único (M2), protocolo do `AuthorizationGate` e `PrivacyManager` integrados no `velodesk-agent` (M3).
- **Saídas fornecidas a M5–M7:** eventos de sessão/transferência consistentes para a cadeia forense (M5), fluxo de sinalização pré-consentimento e eventos `/ws/hub` filtrados para o frontend (M6), e métricas/endpoints autenticados para proxy e observabilidade (M7).

---

## 6. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que já adere | Lacunas / Pontos de Evolução Identificados |
| :--- | :--- | :--- |
| `server/internal/handler/websocket.go` | Exige JWT no `/ws` (query, header `Bearer` ou `Sec-WebSocket-Protocol`) e valida com `auth.ValidateToken`. | Linha 85 descarta `claims` (`_ = claims`) sem preencher identidade/tenant/role no `signaling.Client`. Linhas 28–31 têm `CheckOrigin` retornando `true` irrestritamente. Linhas 103–119 expõem `HandleTURNCredentials` sem autenticação (registrado diretamente em `server/cmd/server/main.go:69`). |
| `server/internal/signaling/hub.go` & `client.go` & `message.go` | Roteamento básico `register`, `connect_request`, `webrtc_offer`, `webrtc_answer`, `ice_candidate`, `disconnect`, `ping`/`pong`, protegido por `sync.RWMutex`. | `handleRegister` (`hub.go:144-185`) aceita `agent_id` livre sem validar vínculo com `tenant_id` nem credencial do dispositivo. `handleConnectRequest` (`hub.go:188-261`) não verifica tenant, carteira ou `terminal_profile`, compara `agent.PasswordHash != msg.PasswordHash` em texto de hash e cria `Session` + emite `connect_ack` com `TURNCredentials` **antes** do consentimento local; não há máquina de estados `PENDING_CONSENT`, rate-limiting nem persistência no banco (`sessions`/`devices`). |
| `server/internal/api/router.go` & `hub/hub.go` | `RealtimeHub` já segmenta `tenantSubs` e `ticketSubs`, e `PumpSubscriber` isola envio por canal. | `router.go:108-122` permite conexão `/ws/hub` sem JWT usando apenas `?tenant=<slug>` (`subRole = "ANONYMOUS"`), recebendo todos os broadcasts de `BroadcastToTenant`. `hub.go:133-162` não filtra por `client_company_id`, `terminal_profile` ou `Role`. |
| `server/internal/api/sessions.go` | Endpoints `GET/POST /api/v1/sessions`, `/close` e `/transfers` já gravam em `audit_events` (`SESSION_STARTED`, `SESSION_ENDED`, `FILE_TRANSFER`). | Não filtra `ListSessions` por carteira do `SUPPORT_AGENT` nem restringe acesso a sessões corporativas (`CORPORATE_MANAGED`); depende de o frontend chamar `POST /api/v1/sessions` manualmente em vez de persistir via ciclo de vida do `signaling.Hub`. |
| `agent/src/signaling/client.rs` | Loop de reconexão exponencial, heartbeat de 15s e integração com `WebRtcSession`. | Linha 66 conecta em `self.config.server_url` sem enviar token JWT no handshake `/ws`; linhas 191–199 e 252–322 disparam `start_session` imediatamente ao receber `incoming_connection`, sem `AuthorizationGate`, sem envio de `consent_approved`/`consent_denied` e sem `PrivacyManager`. |
| `agent/src/webrtc_session/datachannel.rs` & `agent/src/privacy/amsi.rs` | `velodesk-input` despacha `mm/md/mu/kd/ku/wh` para `InputInjector`; `QuarantineManager` implementa SHA-256 + `AmsiScanBuffer`. | `datachannel.rs:42-47` apenas loga o tamanho de bytes recebidos em `velodesk-control`, sem handler real de transferência em chunks de 64 KB conectando ao `QuarantineManager`, chat, clipboard ou troca de monitor. |
| `viewer/src/services/signaling.ts` & `webrtc.ts` | Cliente WebSocket com heartbeat e `RTCPeerConnection` com `velodesk-input` (não-ordenado) e `velodesk-control` (ordenado). | `signaling.ts` não trata códigos tipados de recusa pré-consentimento (`switch_off`, `invalid_code`, `cooldown_active`, `consent_timeout`); `webrtc.ts:160` apenas faz `console.log` em `controlChannel.onmessage`, e `handleSendFile` (`OfficeDashboard.tsx:286-304`) envia apenas `file_start` sem chunking binário de 64 KB. |

---

## 7. Critérios de Aceitação e Checklist de Validação

### Critérios de Aceitação do Módulo 4
1. **Bloqueio de TURN e Sessão Pré-Consentimento:** Nenhuma chamada a `connect_request` retorna `connect_ack` ou `TURNCredentials` enquanto o `AuthorizationGate` do agente não responder `consent_approved` dentro do timeout de 30s.
2. **Isolamento Estrito no `/ws` e `/ws/hub`:** Conexões `/ws` retêm `claims` em `signaling.Client`; um `SUPPORT_AGENT` recebe erro uniforme ao tentar conectar em `CORPORATE_MANAGED` ou em `CLIENT_ON_DEMAND` fora da sua carteira, e não recebe broadcasts `/ws/hub` desses terminais; assinaturas anônimas por `?tenant=<slug>` no `/ws/hub` são rejeitadas.
3. **Fechamento de `/api/v1/turn-credentials`:** Requisições não autenticadas a `/api/v1/turn-credentials` retornam `401 Unauthorized`.
4. **Persistência e Auditoria Automática:** Toda sessão aprovada cria registro em `sessions` e elo `SESSION_STARTED` em `audit_events`, e toda desconexão/Kill Switch atualiza `ended_at`, `duration_seconds` e grava `SESSION_ENDED`.
5. **Data Channels Completos:** Transferências em `velodesk-control` utilizam chunks de 64 KB validados por SHA-256 + `AmsiScanBuffer` antes de conclusão, e `velodesk-input` respeita o `InputPreemptionManager` de 3 segundos.

### Checklist de Validação (`.agents/rules/velodesk-standards.md`)
- **Go (`server/`):**
  - `gofmt -l -w .` (zero arquivos fora de formatação)
  - `go vet ./...` (zero avisos)
  - `go test -v -race -cover ./...` (incluindo testes concorrentes de máquina de estados pré-consentimento, rate-limit, filtro de carteira em `/ws/hub` e `/api/v1/sessions`, e rejeição de `/api/v1/turn-credentials` sem auth)
- **Rust (`agent/`):**
  - `cargo check`
  - `cargo fmt --check`
  - `cargo clippy --all-targets --all-features -- -D warnings`
  - `cargo test` (testes de protocolo `velodesk-control` chunking/SHA-256/AMSI e rejeição de `incoming_connection` sem `consent_approved`)
- **Versionamento:** Commits atômicos Conventional Commits (`feat(signaling): ...`, `fix(security): ...`) culminando na tag `v2.3.0-phase3` (etapa conjunta M3+M4).
