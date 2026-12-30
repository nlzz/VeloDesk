# Módulo 7 — Infraestrutura, Deploy, Distribuição Assinada e Observabilidade

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Documento Principal:** [Arquitetura VeloDesk (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 6 — Infraestrutura, Empacotamento Assinado e Produção  
> **Tag Git Alvo:** `v3.0.0`  
> **Posição no DAG:**  
> - **Depende de:** [Módulo 1](./01-identidade-tenancy-carteira.md), [Módulo 2](./02-autenticacao-terminais-enrollment.md), [Módulo 3](./03-autorizacao-baixo-nivel-terminal.md), [Módulo 4](./04-sinalizacao-webrtc-sessoes.md), [Módulo 5](./05-auditoria-monitoramento-corporativo.md), [Módulo 6](./06-interface-portais-viewer.md)  
> - **Dependentes:** Nenhum (nó terminal do DAG de entrega em produção).

---

## 1. Escopo e Objetivos

O **Módulo 7** consolida a camada de infraestrutura de produção, distribuição segura do agente Windows, endurecimento criptográfico/rede e observabilidade operacional sobre `infra/`, `server/`, `Dockerfile`, `server.js` (StayCloud PaaS) e pipelines de build/release.

Seus objetivos são:
1. Evoluir a stack Docker Compose (`infra/docker-compose.yml`: PostgreSQL 16, Chrony `ntp.br`, Coturn `3478`/`443`/`49152-65535`, `signaling`) e o runtime StayCloud PaaS (`server.js` + `scripts/copy-dist.js`) para operação segura em produção conforme `.agents/skills/remote-access-dev/references/vps_deployment.md`.
2. Implantar **migrações versionadas de schema** no PostgreSQL substituindo o arquivo único `Migrate(..., SchemaSQL)` por histórico rastreável de evoluções idempotentes com RLS forçado.
3. Prover o **serviço de geração e distribuição de instaladores Windows assinados (`uiAccess="true"`)** com injeção dinâmica de PE Overlay V2 (`VD_OVERLAY_V2\0`) contendo checksum SHA-256 (32B) e assinatura Ed25519 (64B) verificável pelo `velodesk-agent`.
4. Eliminar todos os pontos de fragilidade de produção presentes hoje na base: `CheckOrigin: true` irrestrito (`websocket.go:28`, `router.go:17`), CORS wildcard (`server.js:71-73`, `config.go:66`, `middleware.go:39`) e segredos/senhas fallback hardcoded (`config.go:9,31-46`, `server.js:28`).
5. Definir proxy reverso TLS, *rate limiting* na borda, rotina de backup cifrado, automação de retenção/expurgo LGPD (`audit_checkpoints` + `RETENTION_PURGE`) e observabilidade compatível com a regra de ouro de VPS (< 25% CPU, zero transcodificação de mídia na VPS).

---

## 2. Responsabilidades e Fronteiras

### O que ESTE módulo faz
- **Orquestração de Containers & StayCloud PaaS:** mantém e endurece `infra/docker-compose.yml`, `infra/turnserver.conf`, `server/Dockerfile`, `Dockerfile` raiz e `server.js` (proxy reverso Node em `:8080` iniciando `bin/velodesk-server-linux` em `:8081`).
- **Migrações Versionadas de Banco:** versiona a evolução do schema PostgreSQL (`001_initial_rls.sql`, `002_tenancy_portfolios.sql`, `003_device_enrollment.sql`, `004_monitoring_checkpoints.sql`) preservando `ENABLE/FORCE ROW LEVEL SECURITY` e papel de banco não-superuser (`NOBYPASSRLS`) para que o RLS seja efetivamente aplicado em runtime.
- **Pipeline de Empacotamento e Assinatura Windows (`uiAccess="true"`):** assina o executável `velodesk-agent.exe` com certificado Authenticode (EV/Code Signing), configura manifesto com `uiAccess="true"` para captura e injeção em telas UAC/`Winlogon`, e provê endpoint autenticado de geração de instalador com PE Overlay V2 assinado (`VD_OVERLAY_V2\0` + SHA-256 (32B) + assinatura Ed25519 (64B)).
- **Hardening de Rede, CORS, Origem WebSocket e Segredos:**
  - `CheckOrigin` com allowlist explícita (`ALLOWED_ORIGINS`) em `/ws` e `/ws/hub`;
  - CORS estrito no `server.js` e `CORSMiddleware` (sem `*` em produção);
  - Fail-fast na inicialização se `JWT_SECRET`, `TURN_SECRET`, `AUDIT_MASTER_KEY`, `OVERLAY_SIGNING_KEY` ou senha inicial de bootstrap estiverem ausentes ou com valores padrão de desenvolvimento quando `APP_ENV=production`.
- **Proxy TLS, Rate-Limiting e Firewall VPS:** terminação TLS 1.2/1.3 (Caddy/Nginx/Traefik ou ingress PaaS), *rate limiting* em rotas sensíveis (`/api/v1/auth/login`, `/api/v1/super-admin/login`, `/api/v1/tickets`, `/ws`) e regras `sysctl.conf` + firewall para portas Coturn (`3478`, `443`, `49152-65535/udp`).
- **Backup, Retenção LGPD e Observabilidade:** política de snapshot cifrado do PostgreSQL, cron/worker diário de expurgo LGPD de `corporate_activity_events` + geração de `audit_checkpoints`, métricas estruturadas (`/api/v1/health` autenticado/interno + Prometheus/logs JSON sem dados sensíveis) e sincronismo Chrony (`ntp.br`).

### O que este módulo NÃO faz
- **Não** altera regras de negócio RBAC, consentimento local ou mascaramento de privacidade (apenas hospeda, distribui, protege e monitora operacionalmente os Módulos 1–6).
- **Não** realiza decodificação, gravação ou transcodificação de streams de vídeo WebRTC na VPS (o tráfego passa P2P ou encapsulado DTLS-SRTP via Coturn).

---

## 3. Entidades, Estados e Contratos Operacionais

### 3.1 Topologia de Serviços (`infra/docker-compose.yml` e StayCloud PaaS)

```text
[Internet / Clientes & Operadores]
        │
        ├── HTTPS/WSS (:443) ──► [Reverse Proxy TLS + Rate Limit]
        │                              │
        │                              ▼
        │                       [velodesk-server (:8080 / :8081 via server.js)]
        │                              │
        │                              ├──► [PostgreSQL 16 (RLS Forçado, role NOBYPASSRLS)]
        │                              └──► [Chrony NTP (a/b/c.st1.ntp.br)]
        │
        └── STUN/TURN (:3478 UDP/TCP, :443 TLS, :49152-65535 UDP)
                                       │
                                       ▼
                                [Coturn Relay (shared static-auth-secret)]
```

1. **Docker Compose (`infra/docker-compose.yml`):**
   - `postgres`: `postgres:16-alpine` com usuário de migração separado do usuário de runtime (`velodesk_app` com `NOSUPERUSER NOBYPASSRLS` para garantir aplicação real das políticas RLS).
   - `chrony`: `cturra/ntp:latest` com servidores `a.st1.ntp.br,b.st1.ntp.br,c.st1.ntp.br,pool.ntp.br` garantindo carimbo temporal consistente para `audit_events`, `corporate_activity_events` e validade de credenciais TURN.
   - `coturn`: `coturn/coturn:latest` em `network_mode: "host"`, `turnserver.conf` com `use-auth-secret`, `no-tcp-relay`, `no-tlsv1`, `no-tlsv1_1`, `stale-nonce=600`, `no-cli`, `no-multicast-peers` e `static-auth-secret` injetado via variável/template seguro em vez de string fixa no arquivo versionado (`turnserver.conf:17`).
   - `signaling`: container multi-stage Go (`server/Dockerfile`) consumindo assets web sincronizados por `scripts/copy-dist.js`.
2. **Modo StayCloud PaaS (`server.js`):**
   - Mantém compatibilidade de processo único (`server.js` servindo `dist/` e proxyando `/api/*` e `/ws*` para `bin/velodesk-server-linux` em `127.0.0.1:8081`), aplicando o mesmo endurecimento de CORS, headers de segurança e ausência de credenciais hardcoded.

### 3.2 Migrações Versionadas de Schema

Evolução de `pgStore.Migrate(..., database.SchemaSQL)` (`server/cmd/server/main.go:40`):
- Adoção de diretório `server/internal/database/migrations/` (ex.: `golang-migrate` ou executor transacional interno com tabela `schema_migrations`).
- Separação entre **DDL de migração** e **reaplicação idempotente de políticas RLS** em todas as tabelas multi-tenant (`users`, `device_groups`, `tags`, `devices`, `device_tags`, `tickets`, `ticket_messages`, `sessions`, `file_transfers`, `audit_events`, `client_companies`, `portfolio_assignments`, `provider_break_glass_grants`, `enrollment_tokens`, `corporate_policies`, `corporate_activity_events`, `audit_checkpoints`).
- Validação automática pós-migração garantindo que nenhuma tabela multi-tenant fique sem `FORCE ROW LEVEL SECURITY`.

### 3.3 Serviço de Geração e Assinatura de Instaladores Windows (`uiAccess="true"`)

Substitui os caminhos inexistentes referenciados hoje em `DeviceActionModals.tsx:60,107`:
1. **Binário Base Assinado:**
   - Compilado em pipeline Windows (`cargo build --release`) com manifesto embutido solicitando `uiAccess="true"` (exigido pelo Windows para interagir com `winsta0\winlogon` e prompts UAC sem bloqueio UIPI) e assinado via Authenticode (`signtool.exe` com certificado válido + timestamp RFC 3161).
   - O binário base autenticado e seu hash SHA-256 são disponibilizados ao servidor de distribuição em volume somente leitura (ex.: `/var/lib/velodesk/artifacts/velodesk-agent-base.exe`).
2. **Injeção de PE Overlay V2 Assinado (`POST /api/v1/installers/generate`):**
   - Endpoint autenticado com RBAC estrito: `COMPANY_ADMIN` pode gerar `CORPORATE_MANAGED` ou `CLIENT_ON_DEMAND`; `INTERNAL_IT_SUPPORT` fica restrito exclusivamente a `terminal_profile = CORPORATE_MANAGED` quando habilitado em política (retornando **`403 Forbidden`** para `CLIENT_ON_DEMAND`); e **`SUPPORT_AGENT` recebe `403 Forbidden`** em qualquer geração. Valida `tenant_id`, `terminal_profile`, `client_company_id` (obrigatório em `CLIENT_ON_DEMAND`) e `consent_policy`.
   - Gera **token de enrollment** de uso único ou limitado ([Módulo 2](./02-autenticacao-terminais-enrollment.md)), monta `TenantOverlayMetadataV2`, calcula `SHA-256` (32 bytes) sobre `Magic || Len || JSON` e assina exclusivamente com chave privada **Ed25519** (64 bytes) do servidor (`OVERLAY_SIGNING_KEY`).
   - Anexa após a última seção PE (`OVERLAY_MAGIC = b"VD_OVERLAY_V2\0"` + `len` + `payload` + `sha256 (32B)` + `ed25519_sig (64B)`), preservando a integridade da seção assinada pelo Authenticode do PE base e retornando o executável em stream com header `X-Installer-SHA256`.

### 3.4 Hardening de Origem, CORS e Eliminação de Segredos Fallback

| Controle | Estado Atual Inseguro | Contrato Endurecido (`v3.0.0`) |
| :--- | :--- | :--- |
| **`CheckOrigin` em `/ws` e `/ws/hub`** | `websocket.go:28-31` e `router.go:17-19` retornam `true` para qualquer `Origin`. | Função compartilhada `ValidateWSOrigin(allowedOrigins []string)`: em conexões browser (quando header `Origin` está presente), valida match exato contra `ALLOWED_ORIGINS`; conexões nativas do `velodesk-agent` sem header `Origin` exigem autenticação de dispositivo válida no handshake. |
| **CORS HTTP** | `config.go:66` fixa `[]string{"*"}`; `middleware.go:39` envia `*`; `server.js:71-73` envia `Access-Control-Allow-Origin: *` e `Access-Control-Allow-Headers: *`. | `ALLOWED_ORIGINS` configurável por ambiente (lista explícita de domínios HTTPS/Tauri); resposta com `Vary: Origin` e headers estritamente enumerados (`Content-Type, Authorization, X-Tenant-Slug, X-Tenant-ID`). Em `APP_ENV=production`, `*` é rejeitado na inicialização. |
| **Segredos e Senha Bootstrap** | `config.go:9,31-47` e `server.js:28` possuem strings hardcoded (`VeloDeskAdmin2026!`, `velodesk_super_secret_turn_key_change_in_production`, `velodesk_enterprise_jwt_super_secret_key_32_bytes`, `velodesk_forensic_audit_hmac_master_secret_2026`); `turnserver.conf:17` possui segredo estático versionado. | Em `APP_ENV=production`, `config.LoadConfig()` falha no boot (`log.Fatalf`) se qualquer segredo crítico estiver vazio, menor que 32 bytes ou igual aos valores de exemplo de desenvolvimento. `seedSuperAdmin` exige `ADMIN_INITIAL_PASSWORD` forte explícita ou gera senha única aleatória impressa apenas uma vez no provisionamento inicial (ou desabilita seed se não configurada). `turnserver.conf` é renderizado no entrypoint do container a partir de `TURN_SECRET` do ambiente. |

### 3.5 Proxy TLS, Rate-Limiting, Backup, Retenção LGPD e Observabilidade

1. **Proxy TLS & Rate-Limiting:**
   - Terminação TLS 1.2/1.3 obrigatória diante do `:8080` com HSTS, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY` e suporte completo a WebSocket Upgrade (`/ws`, `/ws/hub`).
   - Rate-limiting na borda e na aplicação: login (`/api/v1/auth/login`, `/api/v1/super-admin/login`) limitado por IP+email; abertura de tickets públicos limitada por IP + validação anti-spam; sinalização limitada conforme [Módulo 4](./04-sinalizacao-webrtc-sessoes.md).
2. **Backup & Retenção LGPD Automatizada:**
   - Backup diário `pg_dump` criptografado (AES-256/age) fora da VPS com teste periódico de restauração e retenção controlada.
   - Worker agendado no `velodesk-server` executa expurgo LGPD de `corporate_activity_events` vencidos (`occurred_at < NOW() - retention_days`) por tenant, e poda controlada de janelas antigas de auditoria gerando `audit_checkpoints` + evento `RETENTION_PURGE` em `audit_events`.
3. **Observabilidade:**
   - Logs estruturados em JSON com `request_id`, `tenant_id`, `actor_role` e **redação automática** de tokens JWT, códigos temporários, hashes e segredos TURN.
   - Métricas operacionais (conexões `/ws` ativas, sessões WebRTC ativas, taxa de fallback TURN vs. P2P, latência de ingestão de telemetria, uso de CPU/memória na VPS < 25%, offset NTP do Chrony) expostas em endpoint administrativo protegido (nunca público sem restrição de rede/token).

---

## 4. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Princípio de Menor Privilégio no Banco:** conexão da aplicação PostgreSQL **não** pode usar role `SUPERUSER` ou `BYPASSRLS`, garantindo que o RLS forçado seja barreira física contra bugs de aplicação.
2. **Integridade da Cadeia de Distribuição (Supply Chain):** nenhum instalador `CLIENT_ON_DEMAND` ou `CORPORATE_MANAGED` é servido sem assinatura Authenticode no binário base e verificação criptográfica no PE Overlay, impedindo adulteração de `server_url` ou `tenant_id` em trânsito (`compliance_and_security.md` §4).
3. **Proteção de Credenciais em Produção:** proibição absoluta de rodar em produção com chaves de fallback conhecidas no repositório público (`config.go`, `server.js`, `infra/.env.example`, `infra/turnserver.conf`).
4. **Conformidade Temporal e Expurgo LGPD (Arts. 15, 16 e 46 LGPD):** sincronismo Chrony (`ntp.br`) obrigatório para validade jurídica de `audit_events` e execução determinística do ciclo de retenção/eliminação de `corporate_activity_events`.

---

## 5. Dependências no DAG (Estritamente Acíclicas)

```text
M1 ──► M2 ──► M3 ──► M4 ──► M5 ──► M6 ──► M7 (Infraestrutura, Deploy, Distribuição & Observabilidade)
```

- **Entradas consumidas:** todas as migrações e requisitos de RLS (M1–M2, M5), binário compilado `velodesk-agent.exe` e regras de PE Overlay assinado (M2–M3), endpoints autenticados de sinalização/TURN (M4), rotinas de expurgo e checkpoints (M5) e bundle estático `viewer/dist` + binário `velodesk-viewer` (M6).
- **Saída final:** plataforma VeloDesk v3.0.0 pronta para produção na VPS Staycloud / Docker Compose com pipeline CI/CD e quality gates automatizados.

---

## 6. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que já adere | Lacunas / Pontos de Evolução Identificados |
| :--- | :--- | :--- |
| `infra/docker-compose.yml` & `infra/.env.example` | Orquestra `postgres:16-alpine` (com healthcheck), `chrony` (`ntp.br`), `coturn` (`host` network) e `signaling`. | Usa usuário único `velodesk` no PostgreSQL (risco se tiver privilégio elevado frente ao RLS); mantém fallbacks de segredos de dev no Compose e `.env.example`; não inclui proxy reverso TLS nem serviço/volume de backup. |
| `infra/turnserver.conf` | Configurado com `listening-port=3478`, `tls-listening-port=443`, `49152-65535`, `use-auth-secret`, `no-tcp-relay`, `no-tlsv1`, `no-tlsv1_1`, `stale-nonce=600`. | Linha 17 contém `static-auth-secret=velodesk_super_secret_turn_key_change_in_production` hardcoded e linha 18 usa `realm=turn.velodesk.local` fixo, sem renderização dinâmica por ambiente e sem certificados TLS montados para a porta `443`. |
| `server/cmd/server/main.go:40` & `server/internal/database/schema.sql` | Executa `pgStore.Migrate` no boot e habilita `FORCE ROW LEVEL SECURITY` em 9 tabelas. | Migração monolítica única (`SchemaSQL`) sem controle de versão (`schema_migrations`), dificultando alterações incrementais em produção; faltam novas tabelas dos Módulos 1, 2 e 5. |
| `server/internal/config/config.go:9,31-47,66` & `server/internal/api/middleware.go:39` | Carregamento centralizado de variáveis de ambiente e middleware CORS dedicado. | Fallbacks hardcoded inseguros (`VeloDeskAdmin2026!`, chaves fixas de JWT/TURN/Audit) e `AllowedOrigins: []string{"*"}` sem modo estrito `APP_ENV=production` fail-fast. |
| `server/internal/handler/websocket.go:28-31` & `server/internal/api/router.go:17-19` | Upgraders Gorilla WebSocket separados para `/ws` e `/ws/hub`. | Ambos retornam `CheckOrigin: func(...) bool { return true }` irrestritamente. |
| `server.js:25-28,71-73` & `scripts/copy-dist.js` | Proxy StayCloud PaaS funcional gerindo processo Go em `:8081`, SPA fallback e sync de `viewer/dist`. | `server.js:28` mantém fallback `VeloDeskAdmin2026!` e linhas 71–73 aplicam CORS `Access-Control-Allow-Origin: *` e `Access-Control-Allow-Headers: *` irrestritos; não aplica rate-limiting nem cabeçalhos de segurança HTTP. |
| `agent/src/overlay.rs` & `viewer/src/components/dashboard/DeviceActionModals.tsx:60,107` | Leitura e escrita atuais no código usam PE Overlay legado (`VD_OVERLAY_V1\0`). | Falta evoluir para **`VD_OVERLAY_V2\0`** com checksum SHA-256 (32B) + assinatura Ed25519 (64B) no `overlay.rs`, falta pipeline de assinatura `uiAccess="true"` e falta o endpoint real `POST /api/v1/installers/generate` no servidor para substituir `/download/velodesk-agent-setup.exe?tenant=...` e `install.ps1`. |

---

## 7. Critérios de Aceitação e Checklist de Validação

### Critérios de Aceitação do Módulo 7
1. **Boot Fail-Fast em Produção:** Servidor recusa iniciar se `APP_ENV=production` e houver qualquer segredo fallback de desenvolvimento, `ALLOWED_ORIGINS=*` ou `DATABASE_URL` com role que ignore RLS (`BYPASSRLS`).
2. **Origem e CORS Endurecidos:** Requisições `/ws`, `/ws/hub` e REST de origens não autorizadas são rejeitadas; `server.js` não emite mais `Access-Control-Allow-Origin: *` nem fallback `VeloDeskAdmin2026!`.
3. **Distribuição Assinada Funcional:** Endpoint de geração de instalador entrega `velodesk-agent-setup.exe` com binário base assinado (`uiAccess="true"`) + PE Overlay válido com checksum SHA-256 e assinatura verificável pelo agente.
4. **Migrações Versionadas e Retenção LGPD:** Migrações aplicam-se de forma versionada e idempotente; job de expurgo LGPD remove telemetria expirada e grava `audit_checkpoints` + `RETENTION_PURGE` sem quebrar `VerifyChain`.
5. **Saúde VPS e Coturn:** Teste Trickle ICE confirma candidatos `srflx` (`3478`) e `relay` (`49152-65535`) autenticados via HMAC-SHA1 com Chrony sincronizado, mantendo CPU na VPS abaixo de 25%.

### Checklist de Validação (`.agents/rules/velodesk-standards.md`)
- **Go (`server/`):**
  - `gofmt -l -w .`
  - `go vet ./...`
  - `go test -v -race -cover ./...` (testes de fail-fast de config, validação `CheckOrigin`/CORS, executor de migrações versionadas e injeção/assinatura de PE Overlay)
- **Rust (`agent/`):**
  - `cargo check`
  - `cargo fmt --check`
  - `cargo clippy --all-targets --all-features -- -D warnings`
  - `cargo test` (testes de validação de assinatura e checksum do PE Overlay)
- **Frontend (`viewer/`):**
  - `npm test`
  - `npm run build`
- **Infra & E2E:**
  - `docker compose -f infra/docker-compose.yml config` (validação sintática)
  - Smoke test E2E de boot com PostgreSQL + Chrony + Coturn + Signaling
- **Versionamento:** Tag Git alvo `v3.0.0`.
