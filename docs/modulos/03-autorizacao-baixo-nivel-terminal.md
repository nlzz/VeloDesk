# Módulo 03: Motor de Autorização em Baixo Nível no Terminal (`velodesk-agent`)

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Navegação:** [← Voltar para Arquitetura Principal (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 3 — Gate Local Fail-Closed & Sinalização Autorizada (M3 + M4)  
> **Tag Git Alvo:** `v2.3.0-phase3`  
> **Posição no DAG:** Depende de: [Módulo 01](./01-identidade-tenancy-carteira.md), [Módulo 02](./02-autenticacao-terminais-enrollment.md) → Desbloqueia: [Módulo 04](./04-sinalizacao-webrtc-sessoes.md), [Módulo 05](./05-auditoria-monitoramento-corporativo.md), [Módulo 06](./06-interface-portais-viewer.md), [Módulo 07](./07-infraestrutura-deploy-observabilidade.md)

---

## 1. Cabeçalho & Navegação

| Atributo | Especificação |
| :--- | :--- |
| **Identificador** | M3 (`03-autorizacao-baixo-nivel-terminal`) |
| **Componente Afetado** | `agent/` (`main.rs`, `cli.rs`, `signaling/client.rs`, `service/worker.rs`, `service/process.rs`, `service/desktop.rs`, `service/session.rs`, `privacy/*`, `helpdesk/*`, `input/injector.rs`, novo `auth_gate/` e IPC) |
| **Dependências Anteriores no DAG** | [Módulo 01](./01-identidade-tenancy-carteira.md), [Módulo 02](./02-autenticacao-terminais-enrollment.md) |
| **Módulos Dependentes** | [M4 — Sinalização WebRTC](./04-sinalizacao-webrtc-sessoes.md), [M5 — Auditoria & Monitoramento](./05-auditoria-monitoramento-corporativo.md), [M6 — Interface & Portais](./06-interface-portais-viewer.md), [M7 — Infraestrutura & Deploy](./07-infraestrutura-deploy-observabilidade.md) |
| **Marco de Versionamento** | Etapa 3 (compartilhada com M4) — Tag `v2.3.0-phase3` (`.agents/rules/velodesk-standards.md`) |

---

## 2. Escopo e Objetivos

O Módulo 03 especifica o **controle de acesso em baixo nível dentro do sistema operacional Windows (`velodesk-agent`)**, garantindo que **nenhuma captura de vídeo (`AutoCapturer` / WGC / DXGI), codificação (`MftEncoder`) ou injeção de teclado/mouse (`SendInput`)** possa ocorrer sem que o **Motor de Autorização Local (`AuthorizationGate`)** aprove explicitamente a sessão de acordo com o perfil do terminal (`CLIENT_ON_DEMAND` vs. `CORPORATE_MANAGED`).

Objetivos concretos deste módulo:
1. Instanciar o `AuthorizationGate` com comportamento estritamente ***fail-closed*** na `Session 0` (`NT AUTHORITY\SYSTEM`), isolado do processo gráfico de desktop.
2. Eliminar a exposição de segredos em linha de comando (`--password=` em `agent/src/service/worker.rs:178`) substituindo-a por **IPC local seguro via Named Pipe com ACL restrita a `SYSTEM`/processo autenticado**.
3. Resolver o tratamento de `Winlogon`/UAC e pré-login em `agent/src/service/process.rs:166` (`WTSQueryUserToken`) de acordo com o perfil do terminal.
4. Implementar integralmente os **dois fluxos de autorização local**:
   - **Fluxo 1 (`CLIENT_ON_DEMAND`):** políticas `CODE_ONLY`, `SWITCH_ONLY` e `SWITCH_AND_CODE`, código CSPRNG de 300s *single-use* apenas em memória, cooldown progressivo após 5 falhas e **zero telemetria de atividade**.
   - **Fluxo 2 (`CORPORATE_MANAGED`):** governança por `CorporatePolicy` assinada e cacheada em `%ProgramData%\VeloDesk\`, bloqueio total de `SUPPORT_AGENT` no agente, suporte pré-login apenas quando permitido por política e salvaguardas visuais/periféricas diferenciadas para sessão remota ativa vs. monitoramento passivo.
5. Integrar efetivamente `PrivacyManager` e `DefaultInputInjector::with_preemption` no ciclo de vida de `SignalingClient`, concretizando as APIs Win32 reais de `border.rs`, `banner.rs`, `tray.rs` e `screenshot.rs`.

---

## 3. Responsabilidades e Fronteiras (O que faz vs. O que NÃO faz)

### O que ESTE módulo FAZ
- Mantém na `Session 0` (`SYSTEM`) a máquina de estados autoritativa do `AuthorizationGate`, o lease da sessão remota ativa, os hashes em memória do código temporário, o estado do switch local e a `CorporatePolicy` assinada.
- Proíbe fisicamente a inicialização de `AutoCapturer`, `MftEncoder`, `WebRtcSession` e `DefaultInputInjector` enquanto o gate não estiver em estado `AUTHORIZED`.
- Gerencia a transição de desktops `Default` <-> `Winlogon` (UAC) e sessões WTS via `Session 0` + IPC seguro, mantendo o lease em memória do serviço sem repassar segredos na linha de comando.
- Executa na camada de usuário (`Default`/`Winlogon`) as salvaguardas visuais e de periféricos durante sessões remotas: Moldura 4px (`border.rs`), Banner TopMost + Kill Switch (`banner.rs`), Preempção física de 3s (`lockout.rs` + `injector.rs`), System Tray (`tray.rs`) e captura PNG real (`screenshot.rs`).

### O que este módulo NÃO FAZ
- **Não** define carteiras nem valida atribuição de `client_company_id` no servidor — consome essas garantias do [Módulo 01](./01-identidade-tenancy-carteira.md) e recebe a identidade já validada pelo [Módulo 02](./02-autenticacao-terminais-enrollment.md).
- **Não** gerencia o roteamento de mensagens no servidor nem a criação da tabela `sessions` ou emissão de credenciais TURN pré-consentimento — define a interface `consent_approved`/`consent_denied` consumida pelo [Módulo 04](./04-sinalizacao-webrtc-sessoes.md).
- **Não** implementa o coletor de processos/janelas ou buffer de telemetria corporativa — apenas garante o bloqueio absoluto de telemetria no Fluxo 1 e fornece a `CorporatePolicy` e o estado de Tray de transparência ao [Módulo 05](./05-auditoria-monitoramento-corporativo.md).
- **Não** implementa telas web do Viewer — tratado no [Módulo 06](./06-interface-portais-viewer.md).

---

## 4. Entidades, Estados e Contratos de Interface/Dados

### 4.1 Arquitetura Session 0 (`SYSTEM`), IPC Seguro e Transição UAC/Winlogon

Atualmente, `worker.rs:165-193` encerra e recria o processo filho a cada troca entre `Default` e `Winlogon`, passando `--password=<sha256>` por argumento CLI (`worker.rs:178`), enquanto `process.rs:166` depende exclusivamente de `WTSQueryUserToken`, que falha quando não há usuário logado no desktop `Winlogon` pré-login.

**Arquitetura Alvo de M3:**
1. **Processo Mestre Persistente em `Session 0` (`NT AUTHORITY\SYSTEM`):**
   - Detém **conjuntamente** a conexão WebSocket `/ws` (`SignalingClient`), o `AuthorizationGate`, o **`WebRtcSession` (`RTCPeerConnection`, DTLS-SRTP, ICE e Data Channels `velodesk-input`/`velodesk-control`)**, o lease de sessão ativa, a `CorporatePolicy`, os contadores de cooldown e o código temporário rotativo em memória volátil.
   - Manter `SignalingClient`, `AuthorizationGate` e `WebRtcSession` na `Session 0` garante que a conexão P2P/TURN (`RTCPeerConnection`, ICE e DTLS) sobreviva intacta às trocas de desktop `Default <-> Winlogon` (UAC) sem queda de sessão nem renegociação SDP.
   - Nunca confia em argumentos CLI para segredos (`--password` / `--password=` removidos da interface de spawn entre serviço e worker).
2. **Worker Gráfico Efêmero no Desktop Ativo (`winsta0\default` ou `winsta0\winlogon`):**
   - Executado apenas para captura WGC/DXGI, codificação H.264 MFT, injeção `SendInput`, exibição de Moldura 4px / Banner TopMost / Tray / UI do código temporário e switch local.
   - Ao detectar transição `Default` <-> `Winlogon`, o worker anterior é substituído sem derrubar o WebSocket, o `WebRtcSession` nem o lease do `AuthorizationGate` em `Session 0`; o novo worker apenas se reconecta ao pipe em `Session 0` e retoma o envio de frames H.264 e recepção de inputs em dezenas de milissegundos.
3. **Canal IPC Local Seguro (Named Pipe Win32):**
   - Pipe `\\.\pipe\velodesk-ipc-<session>` (com `<session>` derivado de nonce CSPRNG por instância de serviço) criado pela `Session 0` com `SECURITY_ATTRIBUTES` contendo DACL restrita a `NT AUTHORITY\SYSTEM` (e token verificado via `GetNamedPipeClientProcessId` comparando o PID exato recém-criado por `CreateProcessAsUserW`).
   - Trafega mensagens enquadradas (*framed*) por tipo e comprimento:
     - **Worker $\rightarrow$ `Session 0`:** stream de vídeo H.264 em NALUs enquadradas (para repasse à faixa RTP do `WebRtcSession`), eventos de controle local (`KillSwitchTriggered`, `LocalInputDetected`, `DisplayCodeChanged`, `SwitchStateChanged`, `UserConsentDecision`) e respostas de captura/diagnóstico.
     - **`Session 0` $\rightarrow$ Worker:** lease efêmero de autorização (`AuthorizeWorkerCapture`, `RevokeWorkerCapture`), comandos de entrada já validados do canal `velodesk-input` (`InputMessage`) para injeção via `SendInput`, e eventos de controle (`velodesk-control`, solicitação de prompt local).
4. **Tratamento de `Winlogon` Pré-Login (`process.rs:166`) e Modo Portátil `CLIENT_ON_DEMAND`:**
   - **Quando `WTSQueryUserToken` retornar erro `ERROR_NO_TOKEN` (tela de login inicial sem usuário autenticado):**
     - Se `terminal_profile == CLIENT_ON_DEMAND` (Fluxo 1): comportamento estritamente ***fail-closed*** — não cria processo de captura nem aceita conexão, pois não há usuário local para consentir.
     - Se `terminal_profile == CORPORATE_MANAGED` (Fluxo 2) **e** `CorporatePolicy.allow_prelogin_support == true` **e** a conexão entrante estiver autorizada pela política: o serviço duplica o token de sessão do processo `winlogon.exe` da `active_console_session_id` (ou abre token `SYSTEM` associado à sessão de console via `SetTokenInformation(..., TokenSessionId, ...)`), iniciando o worker com `uiAccess="true"` diretamente em `winsta0\winlogon` mantendo Moldura 4px e Banner TopMost visíveis na tela de login.
   - **Modo Portátil vs. Modo Instalado no Fluxo 1 (`CLIENT_ON_DEMAND`):**
     - Conforme definido no [Módulo 02](./02-autenticacao-terminais-enrollment.md), executáveis em **Modo Portátil** (sem instalação em `%ProgramFiles%` nem serviço `Session 0` assinado com `uiAccess="true"`) não possuem privilégio do Windows para interagir com `winsta0\winlogon` ou caixas de diálogo UAC. Caso um prompt UAC seja disparado durante atendimento portátil, a captura/injeção pausa ou degrada de forma segura exibindo aviso explícito ao técnico e ao cliente de que a elevação UAC exige interação física local do cliente ou uso do agente em **Modo Instalado**.

---

### 4.2 Máquina de Estados do `AuthorizationGate` (*Fail-Closed*)

```text
               [Boot / Reinício]
                      │
                      ▼
            ┌───────────────────┐
            │   LOCKED_CLOSED   │◄───────────────────────────────┐
            └─────────┬─────────┘                                │
                      │ (Fluxo 1: Switch ON ou Código Armado)    │
                      │ (Fluxo 2: CorporatePolicy válida)        │
                      ▼                                          │
            ┌───────────────────┐   5 falhas (Fluxo 1)           │
            │  READY_FOR_CHECK  ├───────────────────────┐        │
            └─────────┬─────────┘                       ▼        │
                      │                         ┌──────────────┐ │
                      │ incoming_connection     │   COOLDOWN   │ │
                      ▼                         └──────┬───────┘ │
            ┌───────────────────┐                      │ expira  │
            │ EVALUATING_GATE   │──────────────────────┴─────────┘
            └────┬─────────┬────┘                                ▲
                 │         │ (Negado: switch_off,                │
      (Aprovado) │         │  invalid_code, role_forbidden,      │
                 │         │  outside_window, user_declined)     │
                 ▼         └─────────────────────────────────────┤
            ┌───────────────────┐                                │
            │    AUTHORIZED     │  Kill Switch / Switch OFF /    │
            │ (Lease Ativo)     ├────────────────────────────────┘
            └───────────────────┘  Disconnect / Lease Expired
```

---

### 4.3 Fluxo 1 — Atendimento Sob Demanda (`CLIENT_ON_DEMAND`)

- **Estado Inicial no Boot:** `LOCKED_CLOSED` / `local_consent_switch = OFF`.
- **Políticas de Consentimento (`consent_policy`):**
  1. `CODE_ONLY`: exige código temporário rotativo local válido. A geração/exibição do código na UI local arma uma janela de consentimento limitada a **300 segundos**; expirado ou consumido, o gate volta a `LOCKED_CLOSED`.
  2. `SWITCH_ONLY`: exige `local_consent_switch == ON` com TTL explícito selecionado pelo cliente (ex.: 15 min, 30 min ou sessão única), podendo exigir confirmação interativa ao chegar `incoming_connection`. Se `OFF`, recusa 100% com `switch_off`.
  3. `SWITCH_AND_CODE`: exige **simultaneamente** `local_consent_switch == ON` **e** código temporário rotativo válido.
- **Regras do Código Temporário Rotativo (`ephemeral_code`):**
  - Gerado exclusivamente em `Session 0` via CSPRNG (`OsRng` / `BCryptGenRandom`), com 6 a 8 dígitos sem ambiguidade visual.
  - **TTL máximo obrigatório:** **300 segundos (5 minutos)**; rotação automática ao expirar e invalidação imediata após uso bem-sucedido (*single-use* por sessão).
  - **Armazenamento exclusivo em memória volátil:** mantido apenas como hash (HMAC-SHA256 com nonce efêmero de memória ou Argon2id), **nunca** gravado em `service.json`, registro do Windows, logs ou CLI.
  - **Proteção Anti-Força Bruta (Cooldown):** após **5 tentativas inválidas** consecutivas, o `AuthorizationGate` entra em estado `COOLDOWN` progressivo (60s na 1ª violação; 300s nas subsequentes), invalidando o código corrente e recusando novas validações com motivo `cooldown_active`.
- **Telemetria de Atividade:** **DESABILITADA** em 100% das sessões e fora delas (nenhum coletor de processos/janelas é instanciado quando `terminal_profile == CLIENT_ON_DEMAND`).

---

### 4.4 Fluxo 2 — Perfil Gerenciado & Auditado (`CORPORATE_MANAGED`)

- **Governança por `CorporatePolicy` Assinada:**
  - Baixada após autenticação do agente em M2 e cacheada sob `%ProgramData%\VeloDesk\policy.signed.json` (ACL `SYSTEM`/Admin) com verificação criptográfica (assinatura do servidor + `policy_version` monotônica + `expires_at` + período de graça offline).
  - Se a assinatura falhar ou o período de graça expirar sem sincronização, o `AuthorizationGate` entra em postura *fail-closed* para conexões remotas entrantes.
- **Validação Criptográfica da Mensagem `incoming_connection` ([Módulo 04](./04-sinalizacao-webrtc-sessoes.md)):**
  - Toda solicitação `incoming_connection` recebida em `Session 0` carrega `pending_request_id`, `operator_user_id`, `operator_name`, `operator_role`, `terminal_profile`, `consent_proof`, `expires_at`, **`server_challenge_sig`** (assinatura do servidor sobre a tupla do desafio) e, quando aplicável, **`break_glass_token`** assinado.
  - O `AuthorizationGate` verifica primeiro `server_challenge_sig` e a validade temporal antes de avaliar `consent_proof` (Fluxo 1) ou `operator_role` + `CorporatePolicy` (Fluxo 2), garantindo que nem um proxy comprometido nem payload adulterado possam forjar `operator_role` ou burlar a verificação local.
- **Regras de Autorização de Operador no Terminal:**
  - `AuthorizationGate` verifica `operator_role` autenticado por `server_challenge_sig`:
    - `COMPANY_ADMIN`: autorizado conforme política (`require_local_prompt` ou autônomo em janela horária corporativa).
    - `INTERNAL_IT_SUPPORT`: autorizado somente se `CorporatePolicy.allow_internal_it_support == true` e dentro da janela permitida.
    - **`SUPPORT_AGENT` (ou qualquer role de carteira externa):** **bloqueado incondicionalmente no agente** (`role_forbidden`), criando defesa em profundidade adicional ao `403` do servidor.
    - `PLATFORM_PROVIDER`: autorizado **apenas** mediante `break_glass_token` assinado válido com escopo `SUPPORT_DIAGNOSTICS` dentro do TTL.
- **Suporte Pré-Login (`Winlogon`):** permitido exclusivamente quando `CorporatePolicy.allow_prelogin_support == true` e operador autorizado pela política.
- **Diferenciação Visual Obrigatória (Sessão Remota Ativa vs. Monitoramento Passivo):**
  - **Durante Sessão Remota Ativa (WebRTC transmitindo vídeo/input):** ativa obrigatoriamente **Moldura 4px** (`border.rs`), **Banner TopMost** com identificação do operador e **Kill Switch** (`banner.rs`), além de **preempção física local de 3s** via `DefaultInputInjector::with_preemption` (`agent/src/input/injector.rs:39`).
  - **Durante Monitoramento Passivo (M5 sem transmissão de tela):** **PROIBIDO exibir a Moldura 4px**. Mantém exclusivamente o indicador permanente de transparência no System Tray corporativo ("Terminal Corporativo Gerenciado — Política de Auditoria Ativa — Empresa X").

---

### 4.5 Concretização Win32 de `PrivacyManager`, `Tray`, `Screenshot` e Injeção de Input

| Subsistema | Estado Atual no Repositório | Evolução Obrigatória em M3 |
| :--- | :--- | :--- |
| **`PrivacyManager` & `DefaultInputInjector`** | `main.rs:192` cria `_privacy = PrivacyManager::new()?` sem utilizá-lo; `signaling/client.rs:52` usa `DefaultInputInjector::new()` sem preempção (`with_preemption` em `injector.rs:39` não é chamado). | Injetar `Arc<PrivacyManager>` no controlador de sessão em `Session 0`/Worker e instanciar `DefaultInputInjector::with_preemption(Arc::new(privacy.preemption.clone()))`, além de hook leve de atividade física local (`WH_MOUSE_LL`/`WH_KEYBOARD_LL` ou `GetLastInputInfo` diferencial excluindo eventos com `dwExtraInfo` do agente) disparando `trigger_local_activity()`. |
| **`CaptureBorderController` (`privacy/border.rs`)** | `run_win32_border_loop` (`border.rs:70-87`) roda `PeekMessageW`/`DispatchMessageW`, mas não cria janela GDI alguma. | Registrar classe `WNDCLASSEXW` e criar 4 janelas finas `4px` (ou janela layered click-through `WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE`) contornando o monitor capturado, respeitando DPI (`GetDpiForMonitor`). |
| **`SessionBannerController` (`privacy/banner.rs`)** | Possui estado lógico (`is_showing`, `panic_callback`, `trigger_panic`), mas não cria janela Win32 visível. | Criar janela `WS_EX_TOPMOST | WS_EX_TOOLWINDOW` ancorada no topo central do monitor com texto do operador, cronômetro em tempo real (`SetTimer`) e botão vermelho `Kill Switch` conectado a `trigger_panic()`, enviando comando imediato ao `Session 0` via IPC para derrubar a sessão WebRTC e destruir captura/input. |
| **`SystemTrayController` (`helpdesk/tray.rs`)** | `main.rs:198` cria `_tray_controller` apenas se `CliCommand::RunTray`, e `run_win32_tray_loop` (`tray.rs:96-115`) também não cria janela oculta nem registra `Shell_NotifyIconW`. | Criar janela oculta de mensagens, registrar ícone via `Shell_NotifyIconW` (`NIM_ADD`/`NIM_MODIFY`/`NIM_DELETE`), exibir menu contextual (`CreatePopupMenu` + `TrackPopupMenu`) com exibição do `agent_id`, código temporário rotativo (Fluxo 1), switch local ON/OFF com seleção de TTL, botão "Abrir Chamado" e "Encerrar Sessão", além de aviso de transparência no Fluxo 2. |
| **`capture_desktop_screenshot` (`helpdesk/screenshot.rs`)** | `capture_desktop_screenshot_win32` (`screenshot.rs:23-82`) executa `BitBlt`, descarta o `HBITMAP` e retorna sempre o PNG 1x1 hardcoded na linha 81. | Extrair os pixels BGRA via `GetDIBits` do `HBITMAP` compatível, codificar PNG real em memória (com redimensionamento/compressão segura dentro do limite de payload do ticket) e retornar `data:image/png;base64,...` autêntico. |

---

## 5. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Princípio da Transparência e Controle do Titular (LGPD Art. 6º, VI):** No Fluxo 1, nenhuma sessão inicia sem consentimento local explícito (`CODE_ONLY` / `SWITCH_ONLY` / `SWITCH_AND_CODE`). Em ambos os fluxos, toda transmissão ativa de tela exibe Moldura 4px + Banner TopMost + Kill Switch e respeita preempção física de 3s.
2. **Prevenção de Vazamento de Credenciais em Processos Locais (LGPD Art. 46º):** Remoção definitiva de `--password=` na linha de comando (`worker.rs:178`) e armazenamento exclusivamente em memória volátil dos hashes de códigos temporários de 300s.
3. **Integridade da Preempção Física:** `DefaultInputInjector::send_inputs` deve marcar seus próprios eventos sintéticos (`dwExtraInfo`) para distinguir movimento físico real do usuário local de eventos injetados remotamente, evitando auto-bloqueio espúrio enquanto garante bloqueio imediato de 3s ao menor movimento físico do usuário.
4. **Proteção contra Força Bruta Local e Remota:** Lockout progressivo no agente após 5 tentativas inválidas no Fluxo 1, combinado com *rate limiting* no `velodesk-server` (M4).
5. **Isolamento de Privilégios `Session 0` vs. Sessão do Usuário:** O processo interativo na sessão do usuário recebe apenas o lease da sessão já validada pela `Session 0` (`SYSTEM`), nunca a chave de dispositivo (`device_secret`) nem capacidade de alterar a `CorporatePolicy` em `%ProgramData%\VeloDesk\`.

---

## 6. Dependências no DAG (Estritamente Acíclicas)

- **Depende de:**
  - [Módulo 01 (`01-identidade-tenancy-carteira.md`)](./01-identidade-tenancy-carteira.md): papéis canônicos (`SUPPORT_AGENT`, `COMPANY_ADMIN`, `INTERNAL_IT_SUPPORT`, `PLATFORM_PROVIDER`) e separação `CLIENT_ON_DEMAND` vs. `CORPORATE_MANAGED`.
  - [Módulo 02 (`02-autenticacao-terminais-enrollment.md`)](./02-autenticacao-terminais-enrollment.md): identidade autenticada do terminal (`device_id`, `terminal_profile`, `service.json` protegido e JWT no `/ws`).
- **É pré-requisito para:**
  - [Módulo 04 (`04-sinalizacao-webrtc-sessoes.md`)](./04-sinalizacao-webrtc-sessoes.md): consome as respostas `consent_approved`/`consent_denied` do `AuthorizationGate` antes de emitir credenciais TURN e iniciar `sessions`.
  - [Módulo 05 (`05-auditoria-monitoramento-corporativo.md`)](./05-auditoria-monitoramento-corporativo.md): utiliza a `CorporatePolicy` validada por M3, o indicador de transparência no Tray e garante ausência de coleta no Fluxo 1.
  - [Módulo 06 (`06-interface-portais-viewer.md`)](./06-interface-portais-viewer.md): reflete na UI do operador os estados do gate (`switch_off`, `cooldown_active`, entrada de código temporário).
  - [Módulo 07 (`07-infraestrutura-deploy-observabilidade.md`)](./07-infraestrutura-deploy-observabilidade.md): provê manifesto e assinatura `uiAccess="true"` necessários para injeção em `winsta0\winlogon`.

---

## 7. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que Já Adere | Lacuna / Ponto de Evolução Identificado |
| :--- | :--- | :--- |
| `agent/src/signaling/client.rs` | Gerencia ciclo `WebRtcSession`, `AutoCapturer`, `MftEncoder` e `InputInjector`. | `start_session` (linhas 252-322) inicia captura WGC/DXGI e `WebRtcSession` imediatamente ao receber `incoming_connection`, sem `AuthorizationGate`, sem código temporário e sem switch local. |
| `agent/src/service/worker.rs` | Executa em `Session 0` (`SYSTEM`), escuta `ServiceControl::SessionChange` e detecta transições `Default` <-> `Winlogon` via `desktop.rs`. | Linha 178 passa `--password=<auth_token_sha256>` na linha de comando ao spawnar o processo filho; não há canal IPC Named Pipe nem custódia de lease de sessão / `AuthorizationGate` na `Session 0`. |
| `agent/src/service/process.rs` | Encapsula `HandleGuard` RAII e `CreateProcessAsUserW` com `lpDesktop` para `winsta0\default` ou `winsta0\winlogon`. | Linha 166 chama `WTSQueryUserToken`, que falha na tela `Winlogon` pré-login quando não há usuário autenticado; falta suporte controlado por `CorporatePolicy` para pré-login corporativo. |
| `agent/src/main.rs` | Carrega `PrivacyManager` e `SystemTrayController` conforme argumentos CLI. | `_privacy` (linha 192) e `_tray_controller` (linha 198) nunca são conectados ao `SignalingClient`, nem ao `WebRtcSession`; não existe subcomando/modo de daemon de autorização local nem `CorporatePolicy`. |
| `agent/src/input/injector.rs` | Possui construtor `DefaultInputInjector::with_preemption` (linha 39) que checa `is_blocked_sync()` antes de `SendInput`. | `SignalingClient::new` (`client.rs:52`) usa `DefaultInputInjector::new()` sem preempção; falta detector de atividade física local (`trigger_local_activity`) e marcação `dwExtraInfo`. |
| `agent/src/privacy/border.rs` & `banner.rs` | Definem constantes (`BORDER_WIDTH_PX = 4`), `PanicCallback` e lógica de ativação/desativação em testes unitários. | `run_win32_border_loop` (`border.rs:70`) não cria janelas GDI reais; `banner.rs` não possui janela Win32 `WS_EX_TOPMOST` com cronômetro e botão Kill Switch clicável. |
| `agent/src/helpdesk/tray.rs` & `screenshot.rs` | Definem `TrayCommand`, ciclo de vida do controlador e `BitBlt` no desktop principal. | `tray.rs:96` não cria janela oculta nem chama `Shell_NotifyIconW`; `screenshot.rs:81` descarta o bitmap do `BitBlt` e devolve PNG 1x1 fixo. |
| `agent/src/webrtc_session/datachannel.rs` | Despacha mensagens JSON do canal `velodesk-input` para `InputInjector`. | Canal `velodesk-control` (linhas 42-47) apenas faz `log::debug!` com quantidade de bytes, sem tratar clipboard, troca de monitor, chat ou envio de `consent`/kill-switch. |

---

## 8. Critérios de Aceitação e Checklist de Validação (`.agents/rules/velodesk-standards.md`)

### Critérios de Aceitação Funcionais e de Segurança
1. `AuthorizationGate` em `Session 0` inicia em `LOCKED_CLOSED` (*fail-closed*): tentativa de `start_session` sem `consent_approved` é impossível por construção de tipo/estado.
2. Em `CLIENT_ON_DEMAND`, as três políticas (`CODE_ONLY`, `SWITCH_ONLY`, `SWITCH_AND_CODE`) funcionam conforme especificado; código CSPRNG expira em 300s, é *single-use*, existe apenas em memória como hash e dispara cooldown após 5 erros consecutivos; telemetria de atividade é zero.
3. Em `CORPORATE_MANAGED`, `CorporatePolicy` sem assinatura válida é rejeitada; tentativas com papel `SUPPORT_AGENT` são recusadas localmente pelo gate mesmo se enviadas via sinalização; suporte pré-login em `Winlogon` só executa se explicitamente habilitado na política.
4. Nenhum segredo (`--password=`) aparece em `cmd.exe`/Task Manager/`Get-CimInstance Win32_Process` durante transições `Default` <-> `Winlogon`; comunicação `Session 0` <-> worker ocorre exclusivamente via Named Pipe `\\.\pipe\velodesk-ipc-<session>` com ACL `SYSTEM`, preservando `SignalingClient`, `AuthorizationGate` e `WebRtcSession` vivos em `Session 0` durante trocas de desktop.
5. Durante qualquer sessão WebRTC ativa (Fluxo 1 ou Fluxo 2), Moldura 4px, Banner TopMost com Kill Switch e preempção física de 3s estão ativos e conectados; durante monitoramento passivo no Fluxo 2, a Moldura 4px permanece **desligada**.
6. `capture_desktop_screenshot()` produz PNG Base64 real da tela capturada e `SystemTrayController` renderiza ícone e menu Win32 funcionais.

### Checklist Obrigatório de Validação ao Implementar (`.agents/rules/velodesk-standards.md` §3)
```powershell
cd d:\Code\VeloDesk\agent
cargo check
cargo fmt --check
cargo clippy --all-targets --all-features -- -D warnings
cargo test
```
**Marco Git:** Commit atômico seguindo Conventional Commits (ex.: `feat(agent): implementar AuthorizationGate fail-closed, IPC Session 0 e salvaguardas Win32`) integrando com M4 para emissão da tag `v2.3.0-phase3` após aprovação completa de `cargo` e `go` sem warnings.
