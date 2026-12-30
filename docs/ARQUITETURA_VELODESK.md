# Arquitetura e Especificação de Produto & Técnica — VeloDesk

> **Leia antes:** [Decisões de arquitetura](./DECISOES.md) prevalecem sobre este documento.

> **Tipo de Documento:** Especificação Principal de Produto e Arquitetura Técnica (Baseline Factual + Evolução Planejada)  
> **Escopo:** Plataforma SaaS Multi-Tenant de Acesso Remoto, Suporte Sob Demanda, Gestão de Terminais Corporativos e Auditoria/Monitoramento LGPD  
> **Diretrizes de Referência:** `macro.md`, `.agents/rules/velodesk-standards.md` e `.agents/skills/remote-access-dev/references/compliance_and_security.md`  
> **Status:** Especificação Arquitetural (Etapa 0 — sem alteração de código-fonte existente)

---

## Sumário

1. [Visão Executiva de Produto, Personas e Princípios Arquiteturais](#1-visão-executiva-de-produto-personas-e-princípios-arquiteturais)
2. [Topologia Técnica End-to-End e Mapeamento Factual sobre o VeloDesk Atual (R1)](#2-topologia-técnica-end-to-end-e-mapeamento-factual-sobre-o-velodesk-atual-r1)
3. [Modelo Multi-Tenant, Hierarquia RBAC, Isolamento por Carteira e Proibição Total de Monitoramento para Atendimento (R2)](#3-modelo-multi-tenant-hierarquia-rbac-isolamento-por-carteira-e-proibição-total-de-monitoramento-para-atendimento-r2)
4. [Dois Fluxos Integrados de Autorização e Bloqueio em Baixo Nível no Terminal (R3)](#4-dois-fluxos-integrados-de-autorização-e-bloqueio-em-baixo-nivel-no-terminal-r3)
5. [Módulo de Auditoria e Monitoramento Corporativo ("Somente Empresa para Funcionários") e LGPD (R4)](#5-módulo-de-auditoria-e-monitoramento-corporativo-somente-empresa-para-funcionários-e-lgpd-r4)
6. [Decomposição Modular (DAG Acíclico), Índice dos 7 Módulos e Roadmap de Versionamento (R5)](#6-decomposição-modular-dag-acíclico-índice-dos-7-módulos-e-roadmap-de-versionamento-r5)

---

## 1. Visão Executiva de Produto, Personas e Princípios Arquiteturais

O **VeloDesk** evolui de uma base de acesso remoto multi-tenant de alta performance (`velodesk-agent` em Rust com captura WGC/DXGI + Media Foundation H.264, `velodesk-server` em Go com PostgreSQL RLS, `velodesk-viewer` em React/Tauri v2 e relay Coturn) para uma plataforma corporativa completa com **dois modos operacionais estritamente segregados**:

1. **Atendimento Remoto Sob Demanda a Clientes Externos (`CLIENT_ON_DEMAND`):** equipes de suporte B2B (ex.: escritórios contábeis, software houses, MSPs) atendem exclusivamente as empresas-clientes associadas à sua carteira, sob consentimento local explícito no PC do cliente (código temporário rotativo local e/ou switch local de permissão) e com **zero coleta de monitoramento corporativo**.
2. **Gestão e Auditoria de Terminais Corporativos Internos (`CORPORATE_MANAGED`):** empresas contratantes governam as estações de trabalho de seus próprios colaboradores internos com política assinada, transparência visual permanente e módulo de auditoria/monitoramento de atividades conforme a LGPD (Lei nº 13.709/2018), acessível **somente pela gerência da própria empresa** (e pelo provedor apenas em governança/integridade ou *break-glass* formalmente autorizado e auditado).

### 1.1 Personas e Atores do Ecossistema

| Persona / Papel Canônico | Perfil Real no Produto | Escopo e Responsabilidade | Restrição Fundamental |
| :--- | :--- | :--- | :--- |
| **`PLATFORM_PROVIDER`** | Operador / Provedor da Plataforma SaaS | Provisiona e suspende Empresas Contratantes (`Tenant`), define limites (`max_devices`), acompanha saúde global da infraestrutura e verifica integridade criptográfica (`VerifyChain` / metadados). | **Não** possui *impersonation* silencioso nem acesso irrestrito à telemetria nominal de funcionários; qualquer acesso a dados operacionais de um tenant exige *break-glass* autorizado pelo `COMPANY_ADMIN` com trilha imutável. |
| **`COMPANY_ADMIN`** | Gerência / Diretoria da Empresa Contratante | Administra usuários internos, empresas-clientes atendidas, carteiras de atendimento, dispositivos corporativos, suporte TI interno, políticas de segurança e visualiza o módulo "Somente Empresa para Funcionários". | Escopo estritamente isolado ao próprio `tenant_id` (via JWT + PostgreSQL RLS). |
| **`CORPORATE_AUDITOR`** | Compliance / Auditoria Interna da Empresa | Consulta e exporta trilhas forenses (`audit_events`) e relatórios de atividade corporativa (`corporate_activity_events`) no próprio tenant. | **Somente leitura**: não inicia sessões remotas, não altera políticas e não gerencia carteiras. |
| **`INTERNAL_IT_SUPPORT`** *(opcional por política)* | Técnico de TI Interno da Empresa | Presta suporte remoto interno aos terminais `CORPORATE_MANAGED` da própria empresa quando habilitado pela política assinada do tenant. | Papel distinto de `SUPPORT_AGENT`. **Proibição total** de visualizar telemetria de atividade dos funcionários e sem acesso a `CLIENT_ON_DEMAND` de carteiras externas. |
| **`SUPPORT_AGENT`** | Funcionário de Atendimento Remoto | Visualiza **apenas** terminais `CLIENT_ON_DEMAND` (incluindo status `ONLINE`/`OFFLINE`/`BUSY`) e chamados das **empresas-clientes da sua carteira**, iniciando atendimento remoto sob demanda via Fluxo 1. | **Proibição total** de acessar, consultar ou visualizar qualquer dado de monitoramento/auditoria corporativa e terminais `CORPORATE_MANAGED`. |
| **`CLIENT_ON_DEMAND`** *(Terminal / Cliente Final)* | Usuário / Cliente Final atendido remotamente | Executa o `velodesk-agent` no modo sob demanda; controla explicitamente quando permite acesso remoto por código temporário local e/ou switch local de permissão. | Postura *fail-closed* por padrão (`OFF`); zero telemetria de atividade de processos/janelas. |
| **`CORPORATE_MANAGED`** *(Terminal / Colaborador Corporativo)* | Colaborador interno usando estação da empresa | Executa o `velodesk-agent` como serviço gerenciado vinculado ao `tenant_id`, com aviso permanente de política corporativa no System Tray e garantias visuais/preempção em suporte ativo. | Transparência obrigatória ao colaborador; sem keylogging e sem captura contínua oculta de tela. |

### 1.2 Princípios Arquiteturais Inegociáveis

1. **Zero Trust de Fronteira no Backend:** A UI (`viewer/`) nunca é a única barreira de segurança. Toda restrição de tenant, carteira, papel e bloqueio de monitoramento é imposta no servidor Go (REST, `/ws`, `/ws/hub`) e reforçada no PostgreSQL com `FORCE ROW LEVEL SECURITY`.
2. **Fail-Closed em Baixo Nível no Terminal:** O `AuthorizationGate` residente no serviço Windows `Session 0` (`NT AUTHORITY\SYSTEM`) bloqueia captura WGC/DXGI, codificação H.264 e injeção `SendInput` até que o consentimento válido (Fluxo 1) ou a política corporativa assinada válida (Fluxo 2) sejam verificados.
3. **Separação Estrita entre Atendimento Externo e Monitoramento Interno:** Atendimento remoto a clientes finais e monitoramento corporativo interno são fluxos incompatíveis no mesmo perfil de terminal e separados por RBAC, esquema de banco, rotas HTTP, canais WebSocket e interface visual.
4. **Conformidade LGPD por Construção:** Minimização de dados (zero argumentos de linha de comando em eventos de processo, zero keylogging, zero captura oculta contínua), mascaramento de campos sensíveis (`IsPasswordPropertyId` + *deny-list*), transparência ao colaborador e integridade tamper-evident (`audit_events` + `audit_checkpoints`).

---

## 2. Topologia Técnica End-to-End e Mapeamento Factual sobre o VeloDesk Atual (R1)

Esta seção mapeia a arquitetura alvo diretamente sobre os componentes verificados em `d:\Code\VeloDesk`, distinguindo rigorosamente o que **já existe no código** do que constitui **lacuna / evolução necessária**.

### 2.1 Diagrama de Topologia End-to-End

```text
+========================================================================================+
|                           CAMADA DE TERMINAIS WINDOWS (agent/)                         |
|                                                                                        |
|  [ Terminal Cliente Final: CLIENT_ON_DEMAND ]   [ Terminal Corporativo: CORPORATE_MANAGED ]
|   - Serviço Session 0 (SYSTEM) + Tray Gate       - Serviço Session 0 (SYSTEM) + Tray Corp |
|   - AuthorizationGate: CODE / SWITCH             - CorporatePolicy Assinada + Coletor LGPD|
|   - Zero telemetria de atividades                - Buffer Offline Criptografado (%ProgramData%)
|   - WGC/DXGI -> MftEncoder H.264 -> WebRTC       - WGC/DXGI -> MftEncoder H.264 -> WebRTC |
+=======================+==============================================+=================+
                        | WSS (/ws com JWT de Terminal)                |
                        | HTTPS (Enrollment / Políticas / Telemetria)  |
                        v                                              v
+========================================================================================+
|                 INFRAESTRUTURA CENTRAL (infra/ & Raiz PaaS + server/)                  |
|                                                                                        |
|  [ Edge / PaaS ]                                                                       |
|   - StayCloud PaaS: server.js (:8080 proxy + SPA dist/) -> bin/velodesk-server (:8081) |
|   - Docker Compose (infra/docker-compose.yml):                                         |
|       * signaling (server/Dockerfile -> :8080)                                         |
|       * postgres:16-alpine (:5432, RLS forçado)                                        |
|       * chrony (cturra/ntp:latest, a/b/c.st1.ntp.br, :123/udp)                         |
|       * coturn (coturn/coturn:latest, host net, :3478 UDP/TCP, :443 TLS, 49152-65535)  |
|                                                                                        |
|  [ velodesk-server (Go) ]                                                              |
|   - REST API (/api/v1/*): Auth Argon2id+JWT, Carteiras, Enrollment, Sessões, Auditoria  |
|   - Signaling Hub (/ws): Validação JWT + Carteira + Gate Pré-Consentimento -> TURN     |
|   - Realtime Hub (/ws/hub): Eventos autenticados e filtrados por Papel/Carteira        |
|   - Audit Manager (HMAC-SHA256 Hash Chain) + Corporate Monitoring Store (LGPD)         |
+=======================+==============================================+=================+
                        ^                                              ^
                        | HTTPS + WSS (/ws, /ws/hub)                   |
                        | (Sem monitoramento para SUPPORT_AGENT)       |
+=======================+==============================================+=================+
|                      PORTAIS WEB & DESKTOP (viewer/ — React + Tauri v2)                |
|                                                                                        |
|  1. Portal Provedor (/admin): Tenants, Limites, Saúde Global, Break-Glass Auditado     |
|  2. Portal Gerência (/company): Carteiras, Terminais Corp., "Somente Empresa p/ Func." |
|  3. Portal Atendimento (/support): Somente CLIENT_ON_DEMAND da Carteira + Código/Switch|
|  4. Viewer WebRTC P2P/TURN: <video> H.264 + velodesk-input (UDP-like) + velodesk-control
+========================================================================================+

Tráfego de Mídia/Controle:
  [velodesk-agent] <==== WebRTC DTLS-SRTP P2P (~80%) ====> [velodesk-viewer]
         \                                                        /
          \==== Fallback Cifrado via Coturn Relay (~20%) ========/
```

### 2.2 Inventário Factual Verificado da Base Atual

#### A. Backend Go (`server/`)
- **Entrypoint (`server/cmd/server/main.go`):**
  - Carrega `config.LoadConfig()` (`server/internal/config/config.go`).
  - Seleciona `database.NewPostgresStore(cfg.DatabaseURL)` + `pgStore.Migrate(..., database.SchemaSQL)` ou fallback `database.NewMemoryStore()`.
  - Executa `seedSuperAdmin(...)`, criando `admin@velodesk.com` (`RoleSuperAdmin`, `TenantID: uuid.Nil`) com hash Argon2id quando `CountUsers == 0`.
  - Instancia `audit.NewManager([]byte(cfg.AuditMasterKey))`, `hub.NewRealtimeHub()`, `signaling.NewHub(cfg)` e `handler.NewHandler(sigHub, cfg)`.
  - Registra `api.SetupRouter(...)`, `/ws` (`h.HandleWebSocket`), `/api/v1/health` (`h.HandleHealth`), `/api/v1/turn-credentials` (`h.HandleTURNCredentials`) e fallback estático SPA (`cfg.StaticDir`), encapsulados em `api.CORSMiddleware(mux)`.
- **Rotas REST e WebSockets observadas (`server/internal/api/router.go` e `main.go`):**
  - Autenticação & Branding: `POST /api/v1/auth/login` (`HandleTenantLogin`), `GET /api/v1/auth/me` (`HandleMe`), `POST /api/v1/super-admin/login` (`HandleSuperAdminLogin`), `GET /api/v1/tenants/{slug}` (`HandleGetPublicTenant`).
  - Administração Master: `GET, POST /api/v1/admin/tenants`, `GET, PUT /api/v1/admin/tenants/{id}`, `GET, POST /api/v1/admin/users`, `GET, POST /api/v1/super-admin/tenants` (alias legado).
  - Gestão do Tenant: `GET, POST /api/v1/tenants/users`.
  - Dispositivos, Grupos e Tags: `GET, POST /api/v1/devices`, `POST /api/v1/devices/{id}/tags`, `GET, POST /api/v1/groups`, `GET, POST /api/v1/tags`.
  - Helpdesk & Chamados: `GET, POST /api/v1/tickets`, `GET, PUT /api/v1/tickets/{id}`, `GET, POST /api/v1/tickets/{id}/messages`.
  - Sessões & Transferências: `GET, POST /api/v1/sessions`, `POST /api/v1/sessions/{id}/close`, `GET, POST /api/v1/sessions/{id}/transfers`.
  - Auditoria Forense: `GET /api/v1/audit/events`, `GET /api/v1/audit/verify`.
  - Auxiliares e WebSockets: `GET /api/v1/health`, `GET /api/v1/turn-credentials`, `/ws` (`handler.HandleWebSocket`), `/ws/hub` (`realtimeHub`).
- **Persistência e RLS (`server/internal/database/schema.sql`, `models.go`, `postgres.go`):**
  - 11 tabelas atuais: `tenants`, `users`, `device_groups`, `tags`, `devices`, `device_tags`, `tickets`, `ticket_messages`, `sessions`, `file_transfers`, `audit_events`.
  - RLS forçado (`ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY` + política `AS RESTRICTIVE` comparando `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::uuid`) em 9 tabelas (`users`, `device_groups`, `tags`, `devices`, `tickets`, `ticket_messages`, `sessions`, `file_transfers`, `audit_events`). `tenants` e `device_tags` não possuem RLS atualmente.
  - `PostgresStore.WithTenantTx` injeta `SET LOCAL app.current_tenant_id = $1`.
  - Constantes de papéis em `models.go`: `RoleSuperAdmin` (`"SUPERADMIN"`), `RoleLegacySuperAdmin` (`"SUPER_ADMIN"`), `RoleAdmin` (`"ADMIN"`), `RoleTechnician` (`"TECHNICIAN"`), `RoleTechUnattended` (`"TECH_UNATTENDED"`), `RoleTechAttended` (`"TECH_ATTENDED"`), `RoleAuditor` (`"AUDITOR"`).
- **Segurança, Sinalização e Auditoria (`server/internal/auth/`, `signaling/`, `audit/`):**
  - `auth/passwords.go`: Argon2id (`64 MB`, `t=1`, `p=4`, `salt=16B`, `key=32B`).
  - `auth/jwt.go`: JWT HS256 com `JWTClaims { TenantID, UserID, Name, Email, Role }`.
  - `auth/turn.go`: credenciais efêmeras Coturn via HMAC-SHA1 (`unix_expiry:clientID`).
  - `signaling/hub.go`: mapas em memória (`agents`, `viewers`, `sessions` protegidos por `sync.RWMutex`) e mensagens `register`, `register_ack`, `connect_request`, `incoming_connection`, `connect_ack`, `connect_error`, `webrtc_offer`, `webrtc_answer`, `ice_candidate`, `disconnect`, `ping`, `pong`.
  - `audit/audit.go`: cadeia tamper-evident (`GenesisHash`, `ComputePayloadHash`, `ComputeHMAC`, `CreateAuditEvent`, `VerifyChain`).

#### B. Host Agent Rust (`agent/`)
- **Entrypoint & CLI (`agent/src/main.rs`, `cli.rs`, `config.rs`):**
  - Comandos suportados: `--install-service`, `--uninstall-service`, `--start`, `--stop`, `--status`, `--service`, `--set-password <SENHA>`, `--request-support`, `--overlay-info`, `--tray`, `--server/-s`, `--id`, `--password/-p`, `--fps`, `--bitrate`, `--desktop`, `--interactive`.
- **PE Overlay (`agent/src/overlay.rs`):** lê estrutura `VD_OVERLAY_V1\0` (14 bytes) + tamanho LE (4 bytes) + JSON `TenantOverlayMetadata` (`tenant_id`, `tenant_slug`, `tenant_name`, `server_url`, `primary_color`, `group_id`, `preassigned_tags`).
- **Captura, Encoder, WebRTC e Input (`agent/src/capture/`, `encoder/`, `webrtc_session/`, `input/`, `protocol/`):**
  - `AutoCapturer`: prioridade WGC (`wgc.rs`), fallback DXGI (`dxgi.rs`), fallback sintético `Mock` (`capture/mod.rs`).
  - `MftEncoder` (`encoder/mft.rs`, `mft_interop.rs`, `nalu.rs`): codificação H.264 Media Foundation.
  - `WebRtcSession` (`webrtc_session/mod.rs`): H.264 PT 102 + Data Channels `velodesk-input` (`ordered: false, max_retransmits: Some(0)`) e `velodesk-control` (`ordered: true`).
  - `DataChannelDispatcher` (`webrtc_session/datachannel.rs`): despacha `velodesk-input` (`mm`, `md`, `mu`, `kd`, `ku`, `wh`) para `DefaultInputInjector` (`SendInput`).
- **Serviço Windows, UAC & Privacidade (`agent/src/service/`, `privacy/`, `helpdesk/`):**
  - `service/worker.rs`: executa em `Session 0` (`NT AUTHORITY\SYSTEM`), monitora eventos WTS (`session.rs`) e desktop ativo (`desktop.rs`), e instancia processo interativo via `process.rs` (`spawn_agent_in_session`).
  - `service/unattended.rs`: persiste `%ProgramData%\VeloDesk\service.json` com `password_hash_argon2` e `auth_token_sha256`.
  - `privacy/`: `PrivacyManager` compõe `CaptureBorderController` (`border.rs`), `SessionBannerController` (`banner.rs`), `InputPreemptionManager` (`lockout.rs`), `PrivacyMaskingController` (`masking.rs`) e `QuarantineManager` (`amsi.rs`).

#### C. Frontend Web / Desktop (`viewer/`)
- **Roteamento (`viewer/src/App.tsx`):** `/` (`RootRedirect`), `/login` (`LoginPage`), `/admin` (`ProtectedRoute requiredRole="SUPERADMIN"` -> `SuperAdminDashboard`), `/dashboard` (`ProtectedRoute` -> `OfficeDashboard`), `/viewer` (`OfficeDashboard defaultTab="direct"`).
- **Dashboard (`viewer/src/components/dashboard/OfficeDashboard.tsx`, `TenantNavbar.tsx`):** abas `devices` (`DevicesView`), `helpdesk` (`HelpdeskView`), `audit` (`AuditView`), `direct` (`ConnectionModal`), além de `RemoteSession`, `InSessionChat`, `FileTransferModal` e serviços `services/webrtc.ts` / `services/signaling.ts`.
- **Tauri v2 (`viewer/src-tauri/`):** `lib.rs` e `commands.rs` expõem atualmente apenas `get_system_info`.

#### D. Infraestrutura e PaaS (`infra/` e Raiz)
- `infra/docker-compose.yml`: serviços `postgres` (`postgres:16-alpine`), `chrony` (`cturra/ntp:latest` com `a/b/c.st1.ntp.br`), `coturn` (`coturn/coturn:latest`, `network_mode: "host"`) e `signaling` (`../server/Dockerfile`).
- `infra/turnserver.conf`: `listening-port=3478`, `tls-listening-port=443`, `min-port=49152`, `max-port=65535`, `use-auth-secret`, `no-tcp-relay`, `stale-nonce=600`.
- Raiz PaaS: `server.js` (proxy Node em `:8080` iniciando `bin/velodesk-server-linux` em `:8081` e servindo `dist/`), `scripts/copy-dist.js`, `Dockerfile`, `docker-compose.yml`.

### 2.3 Tabela Completa de Aderência vs. Lacunas e Evoluções Necessárias

| Componente | O que Já Existe e Adere à Proposta | Lacunas Críticas e Evoluções Necessárias (Planejadas) |
| :--- | :--- | :--- |
| **`server/` (Go)** | • RLS forçado via `WithTenantTx` + `SET LOCAL app.current_tenant_id` (`schema.sql`, `postgres.go`)<br>• Argon2id (`auth/passwords.go`), JWT HS256 (`auth/jwt.go`), TURN HMAC-SHA1 (`auth/turn.go`)<br>• Cadeia forense `audit.VerifyChain` (`audit/audit.go`)<br>• Estrutura base de API REST, `/ws` e `/ws/hub` | 1. **RBAC e Auditoria:** `router.go:92-93` protege `/api/v1/audit/*` apenas com `techRoles` (que inclui `TECHNICIAN`, `TECH_ATTENDED`, `TECH_UNATTENDED`); deve proibir `SUPPORT_AGENT` e `INTERNAL_IT_SUPPORT`.<br>2. **Escalação Cross-Tenant em `/api/v1/admin/users`:** `router.go:55` usa `adminRole` (aceita `ADMIN` de tenant), permitindo listar `ListAllUsers()` e criar `SUPERADMIN` (`admin.go:216,275`); além disso, `admin.go:274-284` colapsa roles desconhecidas (incluindo `AUDITOR`) em `TECHNICIAN`.<br>3. **Modelo de Carteira e Dispositivos:** Faltam tabelas/regras para `client_companies`, `portfolio_assignments`, `terminal_profile` (`CLIENT_ON_DEMAND` vs `CORPORATE_MANAGED`), `corporate_activity_events` e `audit_checkpoints`. `devices.agent_id` possui `UNIQUE` global (`schema.sql:58`) com `ON CONFLICT (agent_id) DO UPDATE` (`postgres.go:411`), gerando risco de colisão entre tenants; há ainda drift de colunas (`Ticket.AgentID`, `SessionLog.TechName` em `models.go` vs `schema.sql`).<br>4. **Tickets, Sessões, Grupos, Tags e Devices sem escopo de carteira:** `GET /api/v1/tickets`, `GET /api/v1/sessions`, `/transfers`, `GET /api/v1/groups`, `GET /api/v1/tags` e `POST /api/v1/devices` não filtram por carteira nem `terminal_profile` (permitindo vazamento de grupos/tags corporativos e histórico de sessões para técnicos externos).<br>5. **TURN e WebSockets sem blindagem:** `GET /api/v1/turn-credentials` (`main.go:69`) não exige autenticação; `/ws` (`websocket.go:85`) descarta `claims` (`_ = claims`) e tem `CheckOrigin: true`; `/ws/hub` (`router.go:17,108-126`) permite assinatura `ANONYMOUS` via `?tenant=<slug>` e broadcast irrestrito por tenant.<br>6. **Sinalização Pré-Consentimento:** `signaling/hub.go:217-258` compara hashes diretamente e cria `Session` + emite `connect_ack` com `TURNCredentials` antes de aprovação local do agente; falta persistência automática de status `ONLINE`/`OFFLINE` em `devices` e ciclo em `sessions`.<br>7. **Segredos e CORS:** `CORSMiddleware` usa `*` (`middleware.go:39`) e `config.go:31-46` possui fallbacks hardcoded de desenvolvimento (`TURN_SECRET`, `JWT_SECRET`, `AUDIT_MASTER_KEY`, `VeloDeskAdmin2026!`). |
| **`agent/` (Rust)** | • Windows Service `Session 0` (`service/worker.rs`) + UAC/Winlogon (`desktop.rs`, `process.rs`) + eventos WTS (`session.rs`)<br>• Captura `AutoCapturer` WGC/DXGI (`capture/`) + `MftEncoder` H.264 (`encoder/`)<br>• WebRTC + `DataChannelDispatcher` + `DefaultInputInjector` (`SendInput`)<br>• `PrivacyManager` (borda, banner, preempção 3s, masking, AMSI) e leitor PE Overlay (`overlay.rs`) | 1. **Identidade & Overlay:** `generate_default_agent_id()` (`config.rs:97`) usa nanossegundos de `SystemTime::now()` (previsível/colidível); `overlay.rs` lê `VD_OVERLAY_V1\0` sem checksum/assinatura, devendo evoluir exclusivamente para **`VD_OVERLAY_V2\0` com SHA-256 + Ed25519 (64 bytes)**; `SignalingClient::run` (`signaling/client.rs:66`) conecta ao `/ws` sem enviar token JWT.<br>2. **Portão de Autorização Local (`AuthorizationGate`):** `SignalingClient::start_session` (`signaling/client.rs:191-199`) inicia `WebRtcSession` imediatamente ao receber `incoming_connection`, sem código temporário local, sem switch local e sem verificação de `CorporatePolicy`.<br>3. **Segredos na CLI, `WebRtcSession` & Winlogon:** `worker.rs:165-193` reinicia o filho a cada troca `Default <-> Winlogon` passando `--password=<sha256>` por CLI (`worker.rs:178`); `process.rs:166` usa `WTSQueryUserToken`, que falha no `Winlogon` sem usuário logado. `SignalingClient`, `AuthorizationGate` e `WebRtcSession` devem residir em `Session 0` + IPC Named Pipe com o worker gráfico efêmero.<br>4. **Integração de Privacidade & Win32:** `PrivacyManager` e `SystemTrayController` em `main.rs:192-217` (`_privacy`, `_tray_controller`) não são conectados ao `SignalingClient` nem ao `DefaultInputInjector::with_preemption` (`injector.rs:39`); `border.rs` e `tray.rs` precisam de janelas/ícones Win32 reais; `screenshot.rs:81` retorna PNG 1x1 de fallback.<br>5. **DataChannel & Coletor Corporativo:** `velodesk-control` apenas loga bytes (`datachannel.rs:42-47`); faltam modo corporativo, UIA `IsPasswordPropertyId` real (`masking.rs:56-60` hoje usa 4 strings), *deny-list*, coletor de atividades LGPD, banner Tray permanente e buffer offline criptografado. |
| **`viewer/` (React / Tauri)** | • Fluxo de login e rotas `/login`, `/admin`, `/dashboard`, `/viewer` (`App.tsx`)<br>• White-label dinâmico por tenant<br>• `DevicesView`, `HelpdeskView`, `AuditView`, `ConnectionModal`, `RemoteSession`, `webrtc.ts`, `signaling.ts` | 1. **Exposição Indevida de Auditoria:** `OfficeDashboard.tsx:424` e `TenantNavbar.tsx:89-100` exibem a aba `audit` (`AuditView`) para qualquer papel autenticado, incluindo `TECHNICIAN`.<br>2. **Ausência de Carteiras e Portais Segregados:** Não há separação entre portal de Provedor, Gerência da Empresa e Atendimento; falta gestão de Empresas-Clientes e Carteiras.<br>3. **Impersonation Silencioso:** `SuperAdminDashboard.tsx:444` (`api.setTenant(t); navigate('/dashboard')`) combinado com `middleware.go:81-99` permite entrada silenciosa em qualquer tenant sem consentimento nem auditoria.<br>4. **UX dos Fluxos 1 e 2:** `ConnectionModal` e `DevicesView` não suportam código temporário rotativo local nem indicador de switch local; falta painel "Monitoramento Corporativo (Somente Empresa para Funcionários)".<br>5. **Distribuição:** `DeviceActionModals` referencia `/download/velodesk-agent-setup.exe?tenant=...` e `install.ps1`, inexistentes no `server/`. |
| **`infra/` & Raiz** | • Compose completo (`postgres`, `chrony` NTP BR, `coturn`, `signaling`)<br>• `turnserver.conf` com `use-auth-secret` e `no-tcp-relay`<br>• Suporte PaaS (`server.js`, `copy-dist.js`) | 1. **Migrações Versionadas:** evoluir `SchemaSQL` único para migrações incrementais versionadas.<br>2. **Empacotamento Assinado:** pipeline para gerar instalador assinado (`uiAccess="true"`) + injetor PE Overlay **`VD_OVERLAY_V2\0` (SHA-256 + Ed25519 64 bytes)** e endpoint real de download.<br>3. **Hardening de Borda & PaaS:** remover CORS `*` e fallback `VeloDeskAdmin2026!` de `server.js:28,71-73`, adicionar rate limiting/TLS e configurar políticas de retenção/expurgo LGPD e backup no PostgreSQL. |

---

## 3. Modelo Multi-Tenant, Hierarquia RBAC, Isolamento por Carteira e Proibição Total de Monitoramento para Atendimento (R2)

### 3.1 Modelo de Dados Conceitual

```text
[ Plataforma (Provedor: PLATFORM_PROVIDER) ]
        │ 1:N
        ▼
[ Empresa Contratante (Tenant: tenant_id) ]
   ├──► [ Usuários Internos (users: COMPANY_ADMIN, CORPORATE_AUDITOR, INTERNAL_IT_SUPPORT, SUPPORT_AGENT) ]
   │
   ├──► [ Empresas-Clientes (client_companies: tenant_id, id) ]
   │         ├──► [ Carteiras (portfolio_assignments: tenant_id, user_id <-> client_company_id) ]
   │         └──► [ Terminais Sob Demanda (devices: terminal_profile = 'CLIENT_ON_DEMAND', client_company_id NOT NULL) ]
   │
   └──► [ Terminais Corporativos (devices: terminal_profile = 'CORPORATE_MANAGED', client_company_id IS NULL, assigned_employee_user_id) ]
             ├──► [ Políticas Corporativas Assinadas (corporate_policies) ]
             └──► [ Telemetria LGPD (corporate_activity_events) ]
```

**Regras estruturais obrigatórias de vínculo:**
1. **`CLIENT_ON_DEMAND`:** Pertence obrigatoriamente a um `(tenant_id, client_company_id)`. Nunca gera registros em `corporate_activity_events`.
2. **`CORPORATE_MANAGED`:** Pertence obrigatoriamente a `(tenant_id)` com `client_company_id IS NULL`, associado via `assigned_employee_user_id` (`UUID NULL REFERENCES users(id)`) ao colaborador interno ou departamento da própria Empresa Contratante.
3. **`PortfolioAssignment`:** Relação N:N dentro do **mesmo `tenant_id`** ligando um usuário com papel `SUPPORT_AGENT` às `client_companies` que ele atende. Se não houver vínculo ativo na carteira, o `SUPPORT_AGENT` **não vê nem mesmo a existência ou status `ONLINE`/`OFFLINE` do terminal**.
4. **Denormalização & Validação em `tickets` e `sessions`:** As tabelas `tickets` e `sessions` carregam os campos `client_company_id` e `terminal_profile` sincronizados com o dispositivo alvo; no `POST /api/v1/tickets`, o servidor valida a compatibilidade entre `device_id`, `tenant_id`, `client_company_id` e `terminal_profile` antes de persistir.
5. **Unicidade e Identidade de Dispositivo:** O atual `UNIQUE(agent_id)` global (`schema.sql:58`) e `ON CONFLICT (agent_id) DO UPDATE` (`postgres.go:411`) devem ser substituídos por identidade criptográfica de enrollment por dispositivo (`device_id` UUID + `agent_public_key` / `agent_code` escopado por tenant), eliminando qualquer possibilidade de sequestro ou colisão cross-tenant.

### 3.2 Papéis Canônicos e Mapeamento de Aliases Legados

| Papel Canônico | Aliases Legados Aceitos na Migração | Escopo de Dados | Observação de Normalização |
| :--- | :--- | :--- | :--- |
| `PLATFORM_PROVIDER` | `SUPERADMIN`, `SUPER_ADMIN` | Global (governança SaaS) | `TenantID = uuid.Nil` no JWT; sem *impersonation* silencioso de dados operacionais. |
| `COMPANY_ADMIN` | `ADMIN` | Próprio `tenant_id` | Autoridade máxima dentro da Empresa Contratante. |
| `CORPORATE_AUDITOR` | `AUDITOR` | Próprio `tenant_id` | Correção obrigatória em `admin.go:274-284` para nunca cair no `default` como técnico. |
| `INTERNAL_IT_SUPPORT` | *(Novo papel canônico)* | Próprio `tenant_id`, apenas `CORPORATE_MANAGED` | Papel opcional por política do tenant; jamais colapsado em `SUPPORT_AGENT`. Sujeito à política de função única (*Single-Role Policy*). |
| `SUPPORT_AGENT` | `TECHNICIAN`, `TECH_ATTENDED`, `TECH_UNATTENDED` | Próprio `tenant_id` + carteira (`portfolio_assignments`), apenas `CLIENT_ON_DEMAND` | Aliases legados de técnico são normalizados para `SUPPORT_AGENT` durante a transição, nunca ganhando privilégios corporativos ou de auditoria. |

**Segregação de Funções (Single-Role Policy):** `users.role` é estritamente monovalorado; **`INTERNAL_IT_SUPPORT` e `SUPPORT_AGENT` são mutuamente exclusivos por conta de usuário**. Caso um mesmo colaborador humano necessite atuar tanto no suporte interno corporativo quanto no atendimento a clientes externos, deve possuir **duas contas distintas**, garantindo separação completa de credenciais, JWTs, trilhas de auditoria e carteiras.

### 3.3 Matriz RBAC Completa

| Recurso / Operação | `PLATFORM_PROVIDER` | `COMPANY_ADMIN` | `CORPORATE_AUDITOR` | `INTERNAL_IT_SUPPORT` | `SUPPORT_AGENT` |
| :--- | :---: | :---: | :---: | :---: | :---: |
| Gerenciar Tenants e Limites (`/api/v1/admin/tenants*`) | **Sim (Global)** | Não (`403`) | Não (`403`) | Não (`403`) | **Não (`403`)** |
| Gerenciar Usuários Globais (`/api/v1/admin/users`) | **Sim (Global)** | **Não (`403`)** *(corrigir `adminRole` atual)* | Não (`403`) | Não (`403`) | **Não (`403`)** |
| Gerenciar Usuários, Empresas-Clientes & Carteiras do Tenant | Apenas *break-glass* auditado | **Sim (Próprio Tenant)** | Não (`403`) | Não (`403`) | **Não (`403`)** |
| Cadastrar/Alterar Dispositivos (`POST /api/v1/devices`) | Apenas *break-glass* auditado | **Sim (Próprio Tenant)** | Não (`403`) | Conforme política de TI | **Não (`403`)** *(apenas enrollment autenticado ou Admin)* |
| Ver `CLIENT_ON_DEMAND` e Status `ONLINE`/`OFFLINE` | Metadados agregados / *break-glass* | **Sim (Todo o Tenant)** | Somente leitura | **Não (`403`)** | **Somente empresas-clientes da sua carteira** |
| Iniciar Sessão Remota em `CLIENT_ON_DEMAND` (Fluxo 1) | Não (emergência *break-glass* se política permitir) | Conforme política do tenant | Não (`403`) | **Não (`403`)** | **Sim (Somente carteira + Gate local Fluxo 1)** |
| Ver Terminais `CORPORATE_MANAGED` e Status | Saúde agregada / *break-glass* | **Sim (Próprio Tenant)** | Somente leitura | **Sim (Próprio Tenant)** | **PROIBIÇÃO TOTAL (`403` / oculto)** |
| Iniciar Sessão Remota em `CORPORATE_MANAGED` (Fluxo 2) | Apenas *break-glass* auditado | **Sim (conforme política)** | Não (`403`) | **Sim (conforme política)** | **PROIBIÇÃO TOTAL (`403`)** |
| **Módulo Auditoria & Monitoramento Corporativo** (`/api/v1/audit/*`, `/api/v1/monitoring/*`, Aba UI) | Padrão: apenas `VerifyChain` / saúde; dados nominais somente via ***break-glass* autorizado pelo tenant + trilha imutável** | **Sim (Próprio Tenant — "Somente Empresa para Funcionários")** | **Sim (Somente Leitura — Próprio Tenant)** | **PROIBIÇÃO TOTAL (`403` / oculto)** | **PROIBIÇÃO TOTAL (`403` / oculto / zero WS)** |
| Acessar Fila de Chamados (`tickets`) e Sessões (`sessions`) | Apenas *break-glass* auditado | **Sim (Próprio Tenant)** | Somente leitura | Somente chamados/sessões internas | **Somente carteira (`CLIENT_ON_DEMAND`)** |

### 3.4 Invariantes Negativos Absolutos ("Proibição Total")

1. **Invariante de Proibição Total para `SUPPORT_AGENT` (Atendimento Remoto):**
   - **Camada UI (`viewer/`):** Nenhuma rota, aba (`AuditView`), botão ou card de monitoramento corporativo ou de dispositivos `CORPORATE_MANAGED` pode ser montado para `SUPPORT_AGENT` (eliminando o comportamento atual de `OfficeDashboard.tsx:424` e `TenantNavbar.tsx:89-100`).
   - **Camada REST (`server/internal/api/`):** Todas as rotas `/api/v1/audit/*`, `/api/v1/monitoring/*` (incluindo `GET/PUT /api/v1/monitoring/policy`), `/api/v1/admin/*`, `POST /api/v1/devices` e qualquer consulta a dispositivo, sessão, transferência ou ticket cujo `terminal_profile = 'CORPORATE_MANAGED'` ou cujo `client_company_id` não conste em `portfolio_assignments` do `user_id` autenticado retornam **`403 Forbidden`** (ou `404` quando aplicável para evitar enumeração). Além disso, `GET /api/v1/groups` e `GET /api/v1/tags` são estritamente filtrados por `terminal_profile` e carteira (`SUPPORT_AGENT` jamais visualiza grupos ou tags de terminais corporativos internos), e `POST /api/v1/tickets` valida a coerência de `device_id` com `tenant_id`, `client_company_id` e `terminal_profile`.
   - **Camada WebSocket `/ws/hub` (`server/internal/api/router.go` & `hub/hub.go`):** Fica **proibida** a assinatura anônima via `?tenant=<slug>` (`subRole = "ANONYMOUS"` em `router.go:108-126`). Canais de tenant exigem JWT válido, armazenam `UserID`, `Role` e `PortfolioIDs` no `hub.Subscriber`, e aplicam filtragem obrigatória antes de enfileirar qualquer evento (`device_status`, `new_ticket`, `ticket_update`, `ticket_message`, `file_transfer_alert`, nunca emitindo eventos de monitoramento a `SUPPORT_AGENT`). Clientes finais conectam-se exclusivamente com `ticket_token` assinado com escopo restrito ao `ticket_id`.
   - **Camada WebSocket `/ws` (`handler/websocket.go` & `signaling/hub.go`):** `HandleWebSocket` deve propagar `claims` (`TenantID`, `UserID`, `Role`) para o `signaling.Client` (eliminando `_ = claims` em `websocket.go:85`). No `handleConnectRequest`, o hub valida no servidor que o operador pertence ao mesmo `tenant_id`, possui carteira ativa para o `client_company_id` do alvo e que o terminal é `CLIENT_ON_DEMAND`.
   - **Camada SQL / RLS (`database/schema.sql` & `postgres.go`):** Além do `SET LOCAL app.current_tenant_id`, consultas operacionais de dispositivos, grupos, tags, tickets e sessões utilizam `app.current_user_id` / `JOIN portfolio_assignments` + filtro de `terminal_profile` quando o papel é `SUPPORT_AGENT`, e `corporate_activity_events` possui política restritiva vedando leitura por papéis de atendimento.

2. **Invariante Anti-Impersonation Silencioso para `PLATFORM_PROVIDER`:**
   - É **proibido** manter o fluxo atual de entrada silenciosa em tenants (`SuperAdminDashboard.tsx:444` com `api.setTenant(t)` + `middleware.go:81-99`).
   - O acesso operacional ou à telemetria nominal de um tenant pelo `PLATFORM_PROVIDER` depende de **Concessão *Break-Glass* (`provider_break_glass_grants`)** emitida/aprovada pelo `COMPANY_ADMIN` com motivo, escopo e TTL curto (**padrão de 60 minutos, máximo de 4 horas**), registrando obrigatoriamente `PROVIDER_BREAK_GLASS_ACCESS` na cadeia imutável `audit_events` do tenant, visível no painel de auditoria da empresa contratante.

---

## 4. Dois Fluxos Integrados de Autorização e Bloqueio em Baixo Nível no Terminal (R3)

No estado atual, `SignalingClient::start_session` (`agent/src/signaling/client.rs:191-199`) inicia a sessão WebRTC assim que recebe `incoming_connection`, enquanto `PrivacyManager` e `SystemTrayController` (`agent/src/main.rs:192-217`) ficam ociosos e `worker.rs:178` repassa `--password=<sha256>` por linha de comando.

Na arquitetura especificada, o `velodesk-agent` adota um **Motor de Autorização Local (`AuthorizationGate`)** residente no serviço **`Session 0` (`NT AUTHORITY\SYSTEM`)**, com postura **`fail-closed` absoluta**: nenhuma instância de captura (`AutoCapturer` WGC/DXGI), codificação (`MftEncoder`) ou injeção (`DefaultInputInjector`) pode ser ativada sem um **lease de autorização válido** emitido pelo `AuthorizationGate`.

### 4.1 Arquitetura `AuthorizationGate` e `WebRtcSession` em `Session 0` + IPC Local Seguro

```text
+-----------------------------------------------------------------------------+
|  WINDOWS SESSION 0 (Serviço VeloDeskAgent — NT AUTHORITY\SYSTEM)            |
|                                                                             |
|  [ SignalingClient (/ws) ] <---> [ AuthorizationGate (Estado Autoritativo) ] |
|         │                              │                                    |
|         ▼                              ├── Modo CLIENT_ON_DEMAND:           |
|  [ WebRtcSession (Persistente) ]       │    * CSPRNG Ephemeral Code (300s)  |
|   - RTCPeerConnection / ICE / DTLS     │    * Local Consent Switch (OFF def)|
|   - DataChannels (input / control)     │    * Cooldown pós-5 falhas         |
|   - Sobrevive a trocas UAC/Winlogon    ├── Modo CORPORATE_MANAGED:          |
|         │                              │    * CorporatePolicy assinada      |
|         │                              │    * Coletor LGPD + Buffer Cripto  |
|         │                              └── Lease de Sessão Ativa (TTL/UAC)  |
|         │                                                                   |
|         └── IPC Seguro (Named Pipe ACL SYSTEM/Token: NALU H.264, Input,    |
|                         Controle de Consentimento) ─────────────────────┐   |
+-------------------------------------------------------------------------│---+
                                                                          │
               (Sem segredos/hashes via argumentos CLI --password=)       ▼
+-----------------------------------------------------------------------------+
|  SESSÃO INTERATIVA DE CONSOLE (Worker Efêmero: "Default" ou "Winlogon"/UAC) |
|                                                                             |
|  [ Worker Gráfico & Captura ]                                               |
|   - Tray App (Shell_NotifyIconW): Código/Switch (Fluxo 1) ou Aviso LGPD (F2)|
|   - Em Sessão Ativa: Moldura 4px + Banner TopMost + Kill Switch + Preempção |
|   - AutoCapturer (WGC/DXGI) -> MftEncoder (H.264 NALUs via IPC p/ Session 0)|
|   - DefaultInputInjector::with_preemption(3s) (recebe inputs via IPC)       |
+-----------------------------------------------------------------------------+
```

**Regras transversais para `Session 0` e transição UAC (`Default` <-> `Winlogon`):**
1. **Eliminação de segredos na linha de comando:** `worker.rs:178` deixa de passar `--password=` para o processo filho. A coordenação entre `Session 0` e o worker gráfico efêmero ocorre exclusivamente por **IPC local autenticado** (Named Pipe com SDDL restrita a `SYSTEM` e validação do processo/PID filho gerado por `Session 0`), transportando **frames H.264 NALU, comandos de entrada (`InputMessage`) e controle de consentimento**.
2. **Persistência de `WebRtcSession` e Lease através do UAC:** `SignalingClient`, `AuthorizationGate` e **`WebRtcSession`** (`RTCPeerConnection`/ICE/DTLS) residem no serviço persistente **`Session 0` (`NT AUTHORITY\SYSTEM`)**. Quando o desktop alterna `Default` -> `Winlogon` -> `Default` (observado em `worker.rs:165-193`), apenas o worker gráfico efêmero é recriado no novo desktop, enquanto a conexão WebRTC, o túnel ICE/DTLS e o lease autorizado no `AuthorizationGate` permanecem intactos e sem queda de sessão.

---

### 4.2 Fluxo 1 — Atendimento Sob Demanda (Terminal de Cliente Final — `CLIENT_ON_DEMAND`)

- **Atores:** Cliente Final (operador local no terminal), `velodesk-agent` (`Session 0` + Tray local), `velodesk-server` (Signaling + Validador de Carteira/Rate-Limit), `SUPPORT_AGENT` (autenticado no portal/viewer).
- **Políticas Explícitas de Consentimento Local (`consent_policy`):**
  Cada terminal `CLIENT_ON_DEMAND` opera sob exatamente uma regra explícita configurada pelo tenant/instalador:
  1. **`CODE_ONLY`:** Exige código temporário rotativo local válido gerado pelo cliente no PC; exibir/gerar o código arma a janela temporária de consentimento (máx. 300s), sem exigir chave fixa ligada.
  2. **`SWITCH_ONLY`:** Exige que o switch local de permissão esteja explicitamente em **`PERMITIDO` (`ON`)** dentro de seu TTL ativo; se `OFF`, recusa 100% das conexões (`switch_off`).
  3. **`SWITCH_AND_CODE`:** Exige **simultaneamente** switch local `ON` **e** código temporário rotativo local válido.

- **Regras do Código Temporário Rotativo Local (Modo A):**
  - Gerado localmente no `AuthorizationGate` (`Session 0`) via **CSPRNG** (6 a 8 dígitos sem ambiguidade visual), exibido apenas na janela/Tray local do cliente.
  - **TTL curto de 300 segundos (5 minutos)** com rotação automática na expiração e **invalidamento imediato após o primeiro uso bem-sucedido (single-use por sessão)**.
  - Armazenado **exclusivamente em memória volátil** como hash com nonce de sessão local (Argon2id/HMAC-SHA256); nunca persistido em disco nem passado em argumentos CLI.
  - **Proteção Anti-Força Bruta:** Após **5 tentativas inválidas**, o `AuthorizationGate` entra em *lockout* progressivo com **cooldown obrigatório** (ex.: 60s na 1ª violação, 300s nas subsequentes), invalidando o código corrente; em paralelo, o servidor aplica *rate limiting* por `(operator_user_id, target_id)`.

- **Regras do Switch Local de Permissão (Modo B):**
  - Estado inicial padrão no boot, após desconexão e após reinício do serviço: **`BLOQUEADO` (`OFF`)** — *fail-closed*.
  - Ao acionar **`PERMITIDO` (`ON`)**, o cliente escolhe um TTL explícito (ex.: 15 min, 30 min ou sessão única), podendo exigir confirmação interativa nominal (*"Permitir que [Nome do Atendente] acesse esta tela?"*).
  - Desligar o switch ou clicar no **Kill Switch** do Banner TopMost revoga instantaneamente o lease em `Session 0`, encerra `WebRtcSession`, interrompe WGC/DXGI e zera `DefaultInputInjector`.

- **Máquina de Estados de Sinalização Pré-Consentimento (Proibição de TURN/Session antes da aprovação):**
  1. `SUPPORT_AGENT` insere o código informado pelo cliente (ou solicita conexão em `SWITCH_ONLY`) na página/viewer e envia `connect_request` (`target_id`, `consent_proof`, `operator_info`).
  2. `signaling.Hub` valida: (a) JWT válido, (b) `tenant_id` coincidente, (c) `SUPPORT_AGENT` vinculado à `client_company_id` via `portfolio_assignments`, (d) `terminal_profile == 'CLIENT_ON_DEMAND'`, (e) *rate limit*. **Neste estágio o servidor NÃO cria nem vincula `Session` ativa e NÃO emite `TURNCredentials`.**
  3. Servidor cria apenas um `pending_request_id` efêmero (timeout de 30s) e encaminha `incoming_connection` / desafio ao `velodesk-agent`.
  4. `AuthorizationGate` avalia localmente a política (`CODE_ONLY` / `SWITCH_ONLY` / `SWITCH_AND_CODE`), estado do switch, validade/hash do código e cooldown, respondendo `consent_approved` ou `consent_denied` (`switch_off`, `invalid_code`, `cooldown_active`, `user_declined`).
  5. **Somente ao receber `consent_approved`**, o `signaling.Hub` cria/vincula a `Session`, persiste o início em `sessions` + evento `CONSENT_GRANTED` / `SESSION_STARTED` em `audit_events`, e envia `connect_ack` com `TURNCredentials` efêmeras ao Viewer para início da troca SDP Offer/Answer.

- **Modos de Execução (`CLIENT_ON_DEMAND`), UAC/`Winlogon` e Modo Offline/Falha:**
  - **Modo Instalado (Recomendado para Suporte Elevado):** Instalado em `Program Files`, binário assinado com `uiAccess="true"` e serviço persistente em `Session 0` (`SYSTEM`). Mantém `WebRtcSession` ativa em `Session 0` durante transições `Default -> Winlogon -> Default` (UAC), preservando Kill Switch e preempção física sem interromper o atendimento.
  - **Modo Portátil (Execução Sem Instalação):** Executado diretamente no desktop `Default` do usuário sem privilégios de serviço nem `uiAccess="true"`. Em prompts UAC/`Winlogon`, **degrada de forma segura** (não consegue capturar nem injetar entrada no desktop seguro `Winlogon`), pausando a interação remota e exibindo aviso para que o cliente local confirme o UAC diretamente ou utilize o Modo Instalado.
  - **Pré-login (`Winlogon` sem usuário logado):** Quando `WTSQueryUserToken` não encontra usuário interativo autenticado (`process.rs:166`), o Fluxo 1 permanece *fail-closed* (recusa conexões, pois não há cliente local para consentir).
  - **Offline / Falha de Rede:** Sem conexão com `/ws`, o dispositivo aparece `OFFLINE` na carteira; localmente, código expirado, cooldown ou switch `OFF` bloqueiam 100% das tentativas.
  - **Telemetria de Atividade:** **Desabilitada por arquitetura.** Apenas metadados de ciclo de vida da sessão de suporte (`CONSENT_GRANTED`, `CONSENT_REVOKED`, `SESSION_STARTED`, `SESSION_ENDED`, `FILE_TRANSFER`) são gravados na cadeia `audit_events`.

---

### 4.3 Fluxo 2 — Perfil Gerenciado & Auditado (Terminal Corporativo Interno — `CORPORATE_MANAGED`)

- **Atores:** `COMPANY_ADMIN` (define políticas e realiza suporte/auditoria), `INTERNAL_IT_SUPPORT` (quando habilitado pela política corporativa para suporte TI sem telemetria), Colaborador Interno (usuário do terminal), `velodesk-agent` (`Session 0` + Worker + Tray de Transparência), `velodesk-server`.
- **Provisionamento e Política Corporativa Assinada (`CorporatePolicy`):**
  - O terminal é provisionado com instalador contendo PE Overlay **`VD_OVERLAY_V2\0` com SHA-256 + Ed25519 (64 bytes)** (corrigindo a ausência de validação em `agent/src/overlay.rs`) e realiza enrollment autenticado vinculando-se exclusivamente a `(tenant_id, terminal_profile = 'CORPORATE_MANAGED')`.
  - Na autenticação (e sob alterações feitas pelo `COMPANY_ADMIN` via **`GET/PUT /api/v1/monitoring/policy`**, persistidas em **`corporate_policies`**), o agente recebe a **`CorporatePolicy` assinada criptograficamente** e a armazena em cache protegido sob `%ProgramData%\VeloDesk\` (ACL restrita a `SYSTEM` e Administradores locais).
- **Regras de Bloqueio/Liberação em Baixo Nível:**
  - **Filtro de Operadores:** O `AuthorizationGate` verifica a assinatura da política e o `operator_role` enviado pelo servidor autenticado: permite suporte remoto interno **somente** para `COMPANY_ADMIN` (e `INTERNAL_IT_SUPPORT` se explicitamente habilitado na `CorporatePolicy`), rejeitando categoricamente qualquer `SUPPORT_AGENT` (mesmo em caso de erro no servidor — defesa em profundidade).
  - **Modo de Consentimento Corporativo:** A `CorporatePolicy` define se o suporte TI interno exige confirmação interativa do colaborador ou permite acesso gerenciado dentro de janelas corporativas autorizadas.
  - **UAC e Pré-Login em `Winlogon`:** Suporte pré-login em `Winlogon` (quando não há usuário logado no console) é permitido **somente** no perfil `CORPORATE_MANAGED` quando autorizado explicitamente na `CorporatePolicy`, gerenciado pelo serviço `Session 0` (`SYSTEM`) sem expor segredos em CLI.
- **Salvaguardas Obrigatórias Durante Sessão Remota Ativa:**
  - Exibição obrigatória da **Moldura Perimetral Colorida (4px)** e do **Banner TopMost Irremovível** (`WS_EX_TOPMOST | WS_EX_TOOLWINDOW`) identificando nome/papel do administrador ou técnico interno e cronômetro da sessão.
  - **Preempção Física Local (3 segundos):** `DefaultInputInjector::with_preemption(...)` bloqueia comandos remotos por 3s sempre que houver movimento físico de mouse ou teclado local.
  - **Botão de Pânico / Kill Switch:** Presente no Banner TopMost; conforme a `CorporatePolicy`, executa encerramento imediato ou solicitação auditada de encerramento, sempre garantindo transparência total de que a tela está sendo transmitida.
- **Postura em Monitoramento Passivo:**
  - Durante a coleta contínua de telemetria corporativa (Seção 5), **não há captura/transmissão de vídeo nem exibição da moldura perimetral de 4px**. A transparência é garantida pelo indicador permanente no System Tray corporativo.
- **Modo Offline / Falha:**
  - Se o servidor estiver inacessível, novas sessões remotas ficam bloqueadas; o agente aplica a última `CorporatePolicy` assinada válida dentro do período de graça e enfileira eventos de atividade corporativa em **buffer local criptografado sob `%ProgramData%\VeloDesk\`** (ACL `SYSTEM`) com cota máxima e TTL. Ao atingir o limite (*drop-oldest*), registra evento explícito **`TELEMETRY_GAP`**. Se a assinatura da política falhar ou expirar além do período de graça, o `AuthorizationGate` entra em postura *fail-closed* para conexões remotas.

---

## 5. Módulo de Auditoria e Monitoramento Corporativo ("Somente Empresa para Funcionários") e LGPD (R4)

### 5.1 Escopo Estrito e Controle de Acesso

- **Regra de Ouro ("Somente Empresa para Funcionários"):** O módulo aplica-se **exclusivamente** a terminais com `terminal_profile = 'CORPORATE_MANAGED'` vinculados ao `tenant_id` da Empresa Contratante.
- **Atores Autorizados:**
  - `COMPANY_ADMIN`: visualização completa, configuração de política corporativa/retenção (`GET/PUT /api/v1/monitoring/policy`, tabela `corporate_policies`) e exportação no próprio `tenant_id`.
  - `CORPORATE_AUDITOR`: consulta e exportação em modo **somente leitura** no próprio `tenant_id`.
  - `PLATFORM_PROVIDER`: por padrão, acesso apenas à saúde operacional e verificação criptográfica (`VerifyChain`) sem dados nominais de colaboradores; acesso nominal excepcional exige *break-glass* formalmente autorizado pelo `COMPANY_ADMIN` com evento `PROVIDER_BREAK_GLASS_ACCESS` na cadeia imutável.
- **Atores Totalmente Bloqueados:**
  - **`SUPPORT_AGENT`:** Proibição total (`403` em API, oculto na UI, filtrado no `/ws/hub`, bloqueado em RLS).
  - **`INTERNAL_IT_SUPPORT`:** Proibição total de consultar telemetria de atividade dos colaboradores (`corporate_activity_events`), mantendo acesso apenas ao atendimento técnico remoto conforme política.
  - **Terminais `CLIENT_ON_DEMAND`:** Nunca enviam nem armazenam eventos de monitoramento corporativo.

### 5.2 Eventos Coletados (Minimização de Dados LGPD)

Todos os eventos recebem carimbo temporal sincronizado via **Chrony NTP Stratum 1** (`infra/docker-compose.yml`, `a/b/c.st1.ntp.br`):

1. **Execução de Processos (`PROCESS_START`, `PROCESS_EXIT`):**
   - Campos: `process_name`, caminho normalizado do executável, `pid`, `ppid`, conta/sessão Windows, duração, timestamp UTC.
   - **Proibição de argumentos CLI:** Por padrão, argumentos de linha de comando **não são coletados**, evitando captura acidental de tokens OAuth, senhas, strings de conexão ou URLs com dados pessoais.
2. **Foco de Janela e Aplicações Abertas (`APP_FOCUS_CHANGED`):**
   - Campos: `process_name`, `window_title` sanitizado e truncado, `focus_duration_ms`, `is_masked` (booleano).
   - **Privacidade Dinâmica:** Se o `PrivacyMaskingController` (evoluído além das 4 strings atuais em `agent/src/privacy/masking.rs:56-60` para usar Windows UI Automation `IsPasswordPropertyId == TRUE` + *deny-list* configurável de apps/domínios sensíveis como bancos, gerenciadores de senhas e navegação privada) detectar contexto sensível, o título é substituído por **`[MASKED_SENSITIVE_CONTEXT]`**.
3. **Eventos de Sessão do Sistema (`WTS_LOGON`, `WTS_LOGOFF`, `WTS_LOCK`, `WTS_UNLOCK`, `IDLE_START`, `IDLE_END`):**
   - Coletados a partir das notificações `SessionNotificationEvent` em `agent/src/service/session.rs`, diferenciando atividade efetiva de estação bloqueada/ociosa.
4. **Trilha de Sessão Remota e Transferência de Arquivos:**
   - Eventos `SESSION_STARTED`, `SESSION_ENDED`, `KILL_SWITCH_TRIGGERED`, `FILE_TRANSFER` (com hash SHA-256 + veredito Windows AMSI `AmsiScanBuffer` de `agent/src/privacy/amsi.rs`) mantidos na cadeia forense `audit_events`.

### 5.3 Proibições Explícitas e Transparência ao Colaborador

| Salvaguarda LGPD (Art. 6º, 7º, 46º e 48º) | Regra Arquitetural Obrigatória |
| :--- | :--- |
| **Zero Keylogging** | É terminantemente proibido registrar teclas digitadas, buffers de entrada, senhas, conteúdo de e-mails/chats ou payloads de formulários. |
| **Zero Captura Contínua Oculta** | Não há gravação contínua de vídeo nem screenshots periódicos ocultos em monitoramento passivo. A moldura de 4px **não** aparece em monitoramento passivo — ela sinaliza exclusivamente transmissão ativa de tela em sessão remota. |
| **Transparência Permanente** | Todo terminal `CORPORATE_MANAGED` exibe ícone e tooltip/painel permanente no System Tray (*"Terminal Corporativo Gerenciado — Monitoramento de Conformidade Ativo — [Empresa]"*), informando política vigente e prazo de retenção. |
| **Quarentena AMSI em Transferências** | Arquivos recebidos via Data Channel passam por `%LOCALAPPDATA%\VeloDesk\quarantine\`, cálculo SHA-256 e `AmsiScanBuffer` antes de liberação. |

### 5.4 Separação entre Cadeia Forense Contínua (`audit_events`) e Retenção LGPD (`corporate_activity_events`)

No código atual (`server/internal/audit/audit.go:113-147`), `VerifyChain` exige sequência contínua iniciando em `SequenceNumber == 1` e `GenesisHash` (`64` zeros). Deletar registros antigos diretamente quebraria a cadeia matemática (`ErrBrokenSequence` / `ErrPreviousHashMismatch`).

Para conciliar **imutabilidade forense** com o **princípio da necessidade/limitação de retenção da LGPD**, a arquitetura separa dois repositórios complementares:

1. **`audit_events` (Cadeia Forense Contínua — M1/M5):**
   - Mantém eventos críticos de governança, autenticação, consentimento, sessões remotas, transferências de arquivos, `PROVIDER_BREAK_GLASS_ACCESS` e marcos de manutenção (`RETENTION_PURGE`), encadeados via `SequenceNumber`, `PreviousEventHash`, `PayloadHash` e `HMACSHA256`.
   - **Atomicidade de Sequência:** Cada inserção na cadeia ocorre em **transação única com alocação atômica de `sequence_number` serializada por tenant** (`pg_advisory_xact_lock` ou *lock* exclusivo no cabeçalho/último elo da cadeia do tenant), impedindo bifurcações ou falhas de `UNIQUE(tenant_id, sequence_number)` sob alta concorrência.
2. **`corporate_activity_events` (Telemetria Operacional com Retenção Configurável — M5):**
   - Armazena eventos de processos, foco de janelas e eventos WTS em partições temporais com `FORCE ROW LEVEL SECURITY` por `tenant_id`, assinatura por lote/registro e TTL configurável por política da empresa em `corporate_policies` (ex.: 90, 180 ou 365 dias).
   - Quando a rotina de expurgo LGPD remove/arquiva partições expiradas, ela gera um registro em **`audit_checkpoints`** assinado com **`checkpoint_signature_hmac` (derivado da `AUDIT_MASTER_KEY`)** ancorando a raiz HMAC do intervalo podado e grava o evento **`RETENTION_PURGE`** em `audit_events`. Dessa forma, `audit.VerifyChain` passa a aceitar verificação a partir de `GenesisHash` **ou** do `audit_checkpoint` assinado mais antigo ainda retido, preservando prova matemática sem violar a retenção LGPD.

---

## 6. Decomposição Modular (DAG Acíclico), Índice dos 7 Módulos e Roadmap de Versionamento (R5)

### 6.1 Grafo de Dependências dos Módulos (DAG Estrito)

```text
[ Módulo 1: Identidade, Tenancy, RBAC e Carteira de Clientes ]
                             │
                             ▼
[ Módulo 2: Identidade, Provisionamento e Autenticação de Terminais ]
                             │
                             ▼
[ Módulo 3: Motor de Autorização em Baixo Nível no Terminal (agent) ]
                             │
                             ▼
[ Módulo 4: Sinalização WebRTC, Controle de Sessão e Roteamento Seguro ]
                             │
                             ▼
[ Módulo 5: Auditoria Forense e Monitoramento Corporativo LGPD ]
                             │
                             ▼
[ Módulo 6: Portais Segregados por Papel e Viewer Web/Tauri ]
                             │
                             ▼
[ Módulo 7: Infraestrutura, Deploy, Distribuição Assinada e Observabilidade ]
```

> **Invariante de Decomposição:** Todas as dependências formam um Grafo Acíclico Dirigido (`M1 -> M2 -> M3 -> M4 -> M5 -> M6 -> M7`). Nenhum módulo anterior depende de contratos implementados apenas em módulos posteriores.

### 6.2 Índice dos Documentos Dedicados por Módulo

| Ordem | Módulo | Documento Dedicado | Escopo Principal |
| :---: | :--- | :--- | :--- |
| **M1** | Identidade, Tenancy, RBAC e Carteira | [Módulo 1](./modulos/01-identidade-tenancy-carteira.md) | `tenants`, `client_companies`, `portfolio_assignments`, papéis canônicos (`INTERNAL_IT_SUPPORT`, `SUPPORT_AGENT`, `CORPORATE_AUDITOR` + *Single-Role Policy*), matriz RBAC, proibição total de monitoramento para atendimento, `provider_break_glass_grants` auditado e RLS. |
| **M2** | Autenticação de Terminais e Enrollment | [Módulo 2](./modulos/02-autenticacao-terminais-enrollment.md) | Identidade criptográfica de dispositivo, `terminal_profile` (`CLIENT_ON_DEMAND` vs `CORPORATE_MANAGED`), fim do `UNIQUE(agent_id)` global e do ID por timestamp, PE Overlay `VD_OVERLAY_V2\0` (SHA-256 + Ed25519 64 bytes) e JWT/credencial no `/ws`. |
| **M3** | Autorização em Baixo Nível no Terminal | [Módulo 3](./modulos/03-autorizacao-baixo-nivel-terminal.md) | `AuthorizationGate` e `WebRtcSession` persistentes em `Session 0`, IPC Named Pipe seguro (sem `--password=` na CLI), Fluxo 1 (`CODE_ONLY` / `SWITCH_ONLY` / `SWITCH_AND_CODE` + cooldown + Modo Instalado vs Portátil), Fluxo 2 (`CorporatePolicy` assinada), UAC/`Winlogon`, `PrivacyManager` + preempção 3s + Win32 Tray/Banner/Borda 4px. |
| **M4** | Sinalização WebRTC e Controle de Sessão | [Módulo 4](./modulos/04-sinalizacao-webrtc-sessoes.md) | Máquina de estados pré-consentimento (`pending_request_id` antes de `Session`/`TURNCredentials`), propagação de `claims` no `/ws`, autenticação de `/api/v1/turn-credentials`, persistência de `devices`/`sessions`, filtragem em `/ws/hub` e canal `velodesk-control`. |
| **M5** | Auditoria e Monitoramento Corporativo LGPD | [Módulo 5](./modulos/05-auditoria-monitoramento-corporativo.md) | Escopo "Somente Empresa para Funcionários", `corporate_policies` (`GET/PUT /api/v1/monitoring/policy`), coletor de processos (sem CLI args), foco de janela com UIA `IsPasswordPropertyId` e *deny-list*, WTS events, transparência no Tray (sem borda 4px passiva), buffer offline em `%ProgramData%\VeloDesk\` (`TELEMETRY_GAP`), `corporate_activity_events`, atomicidade `pg_advisory_xact_lock` e `audit_checkpoints` (`checkpoint_signature_hmac` + `RETENTION_PURGE`). |
| **M6** | Interface, Portais por Papel e Viewer | [Módulo 6](./modulos/06-interface-portais-viewer.md) | Portais segregados (Provedor sem impersonation silencioso, Gerência da Empresa, Atendimento por Carteira), remoção de `AuditView` para suporte, UX de código temporário/switch no `ConnectionModal` e `DevicesView`, painel de monitoramento corporativo e Tauri v2. |
| **M7** | Infraestrutura, Deploy e Observabilidade | [Módulo 7](./modulos/07-infraestrutura-deploy-observabilidade.md) | Evolução de migrações SQL, pipeline de instaladores assinados (`uiAccess="true"`) + PE Overlay `VD_OVERLAY_V2\0` (SHA-256 + Ed25519), endurecimento de CORS/`CheckOrigin`/segredos (`config.go`, `server.js`), Docker Compose/StayCloud PaaS, Chrony NTP, retenção LGPD e observabilidade. |

### 6.3 Roadmap de Implementação em Etapas e Versionamento Git

Alinhado a `.agents/rules/velodesk-standards.md` e `macro.md` (Seções 6 e 7):

| Etapa | Módulos | Escopo de Entrega | Dependência | Marco / Tag Git |
| :---: | :---: | :--- | :---: | :--- |
| **Etapa 0** | Todos (`docs/`) | Especificação principal (`docs/ARQUITETURA_VELODESK.md`) e os 7 documentos de módulo (`docs/modulos/01..07*.md`), sem alterações de código. | — | Commit: `docs: especificar arquitetura multi-tenant, fluxos de terminal e roadmap modular` |
| **Etapa 1** | **M1** | Migração SQL/RLS (`client_companies`, `portfolio_assignments`, `terminal_profile`, correção de drift `models.go` vs `schema.sql`), correção RBAC em `router.go` e `admin.go` (bloqueio total de `SUPPORT_AGENT` e `INTERNAL_IT_SUPPORT` em auditoria, restrição de `/api/v1/admin/users` ao provedor), remoção de assinatura `ANONYMOUS` no `/ws/hub`, escopo de `tickets`/`sessions`/`devices` por carteira e *break-glass* auditado. | Etapa 0 | `git tag -a v2.1.0-phase1 -m "Etapa 1: Fundacao Multi-Tenant, RBAC Estrito e Carteira"` |
| **Etapa 2** | **M2** | Credenciais e enrollment por perfil (`CLIENT_ON_DEMAND` vs `CORPORATE_MANAGED`), remoção de `UNIQUE(agent_id)` global e ID por timestamp (`config.rs:97`), integridade criptográfica no PE Overlay (`overlay.rs`), handshake autenticado no `/ws` e sincronização `ONLINE`/`OFFLINE` em `devices`. | Etapa 1 | `git tag -a v2.2.0-phase2 -m "Etapa 2: Autenticacao de Terminais, Enrollment e Presenca"` |
| **Etapa 3** | **M3 + M4** | `AuthorizationGate` *fail-closed* em `Session 0` + IPC seguro (sem `--password=` na CLI), políticas Fluxo 1 (`CODE_ONLY`/`SWITCH_ONLY`/`SWITCH_AND_CODE` + cooldown) e Fluxo 2 (`CorporatePolicy` assinada + UAC/pré-login), máquina pré-consentimento no `signaling.Hub`, autenticação em `/api/v1/turn-credentials`, integração real de `PrivacyManager` + `DefaultInputInjector::with_preemption` + Win32 Tray/Banner/Borda 4px + persistência automática de `sessions`. | Etapa 2 | `git tag -a v2.3.0-phase3 -m "Etapa 3: Gate Local Fail-Closed e Sinalizacao Autorizada"` |
| **Etapa 4** | **M5** | Coletor corporativo (processos sem CLI args, UIA `IsPasswordPropertyId`, *deny-list*, eventos WTS), transparência permanente no Tray corporativo (sem borda 4px em monitoramento passivo), buffer offline criptografado em `%ProgramData%\VeloDesk\` (`TELEMETRY_GAP`), ingestão em `corporate_activity_events` e expurgo LGPD com `audit_checkpoints` + `RETENTION_PURGE` preservando `audit.VerifyChain`. | Etapa 3 | `git tag -a v2.4.0-phase4 -m "Etapa 4: Auditoria Forense e Monitoramento Corporativo LGPD"` |
| **Etapa 5** | **M6** | Portais segregados no `viewer/` (removendo impersonation silencioso e `AuditView` para suporte), gestão de empresas-clientes e carteiras, fluxo de conexão sob demanda com código temporário/switch e painel "Somente Empresa para Funcionários". | Etapa 4 | `git tag -a v2.5.0-phase5 -m "Etapa 5: Portais Segregados por Papel e UX do Viewer"` |
| **Etapa 6** | **M7** | Distribuidor real de instaladores assinados (`uiAccess="true"`) + injeção PE Overlay, endurecimento de CORS/`CheckOrigin`/segredos de produção (`config.go`, `server.js`), migrações versionadas, observabilidade e testes E2E integrados. | Etapa 5 | `git tag -a v3.0.0 -m "VeloDesk v3.0.0: Arquitetura Multi-Tenant Corporativa, Carteiras e Compliance LGPD"` |

#### Padrão de Commits e Checklist Obrigatório de Qualidade (`.agents/rules/velodesk-standards.md`)

- **Conventional Commits:** `feat(<escopo>): ...`, `fix(<escopo>): ...`, `refactor(<escopo>): ...`, `test(<escopo>): ...`, `docs(<escopo>): ...`, `chore(<escopo>): ...`.
- **Regra de Ouro:** nenhum commit ou tag de etapa pode ser criado com warnings ou falhas nos pipelines abaixo:
  - **Rust (`agent/`):** `cargo check` -> `cargo fmt --check` -> `cargo clippy --all-targets --all-features -- -D warnings` -> `cargo test`
  - **Go (`server/`):** `gofmt -l -w .` -> `go vet ./...` -> `go test -v -race -cover ./...`
  - **Frontend (`viewer/`):** `npm test` -> `npm run build`
