# Módulo 5 — Auditoria Forense e Monitoramento Corporativo ("Somente Empresa para Funcionários")

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Documento Principal:** [Arquitetura VeloDesk (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 4 — Auditoria Forense & Monitoramento Corporativo LGPD  
> **Tag Git Alvo:** `v2.4.0-phase4`  
> **Posição no DAG:**  
> - **Depende de:** [Módulo 1 — Identidade, Multi-Tenancy, RBAC e Carteira](./01-identidade-tenancy-carteira.md), [Módulo 2 — Identidade, Provisionamento e Autenticação de Terminais](./02-autenticacao-terminais-enrollment.md), [Módulo 3 — Motor de Autorização em Baixo Nível no Terminal](./03-autorizacao-baixo-nivel-terminal.md), [Módulo 4 — Sinalização WebRTC, Controle de Sessão e Roteamento Seguro](./04-sinalizacao-webrtc-sessoes.md)  
> - **Dependentes diretos/indiretos:** [Módulo 6 — Portais Segregados e Viewer Web/Tauri](./06-interface-portais-viewer.md), [Módulo 7 — Infraestrutura, Deploy, Distribuição e Observabilidade](./07-infraestrutura-deploy-observabilidade.md)

---

## 1. Escopo e Objetivos

O **Módulo 5** especifica o subsistema de **Auditoria Forense e Monitoramento de Atividades Corporativas**, desenhado sob o princípio inegociável **"Somente Empresa para Funcionários"** e em estrita conformidade com os Arts. 6º, 7º, 46º e 48º da LGPD (Lei 13.709/2018) e com `.agents/skills/remote-access-dev/references/compliance_and_security.md`.

Seus objetivos são:
1. Permitir que a **gerência da Empresa Contratante** (`COMPANY_ADMIN` e `CORPORATE_AUDITOR`) acompanhe **exclusivamente** o que o colaborador fez, abriu e executou nos **terminais corporativos internos (`CORPORATE_MANAGED`)** da própria empresa — proibindo coleta em terminais de clientes finais (`CLIENT_ON_DEMAND`).
2. Garantir **proibição total** (UI, REST, WebSocket e SQL/RLS) de acesso à auditoria e ao monitoramento para funcionários de atendimento (`SUPPORT_AGENT`) e suporte TI interno (`INTERNAL_IT_SUPPORT`), bem como bloquear acesso silencioso do `PLATFORM_PROVIDER` (permitido apenas via *break-glass* autorizado pelo tenant e registrado em trilha imutável).
3. Impedir vigilância abusiva ou captura indiscriminada (zero keylogging, zero vídeo/prints ocultos em repouso, mascaramento por UI Automation `IsPasswordPropertyId` e *deny-list* de aplicações sensíveis).
4. Separar arquiteturalmente a **cadeia forense imutável** (`audit_events` + `audit_checkpoints`) da **telemetria operacional sujeita a retenção/expurgo LGPD** (`corporate_activity_events`), preservando integralmente a verificação matemática de `audit.VerifyChain` (`server/internal/audit/audit.go:113-147`).

---

## 2. Responsabilidades e Fronteiras

### O que ESTE módulo faz
- **Coleta corporativa de metadados no `velodesk-agent`:** ativa o coletor exclusivamente quando `terminal_profile == CORPORATE_MANAGED` e existe `CorporatePolicy` assinada habilitando os eventos permitidos (`PROCESS_START`/`PROCESS_EXIT`, `APP_FOCUS_CHANGED`, eventos WTS via `agent/src/service/session.rs` e ociosidade).
- **Transparência visual permanente no terminal corporativo:** exibe indicador fixo no System Tray corporativo informando o vínculo gerenciado, a empresa controladora e o link para a política de privacidade/retenção — **sem** acionar a moldura perimetral de 4px durante monitoramento passivo.
- **Privacy Masking evoluído:** substitui a heurística atual de 4 palavras em `agent/src/privacy/masking.rs:56-60` por inspeção UI Automation (`IsPasswordPropertyId == TRUE`) + *deny-list* configurável na `CorporatePolicy`.
- **Buffer offline criptografado em disco:** armazena lotes pendentes sob `%ProgramData%\VeloDesk\` (ACL restrita a `SYSTEM`) com cota máxima, TTL e emissão explícita de `TELEMETRY_GAP` em caso de overflow (*drop-oldest*).
- **Ingestão, consulta e verificação no `velodesk-server`:** disponibiliza rotas exclusivas (`/api/v1/monitoring/*` e `/api/v1/audit/*`) protegidas contra `SUPPORT_AGENT` e `INTERNAL_IT_SUPPORT`, com *checkpoints* assinados (`audit_checkpoints`) e evento `RETENTION_PURGE` para expurgo LGPD sem quebrar `audit.VerifyChain`.

### O que este módulo NÃO faz
- **Não** coleta qualquer atividade em terminais `CLIENT_ON_DEMAND` (Fluxo 1).
- **Não** implementa keylogging, captura de conteúdo de formulários, leitura de área de transferência pessoal ou captura contínua de tela/áudio em repouso.
- **Não** controla sessão WebRTC nem injeta `SendInput` (responsabilidade dos Módulos 3 e 4).
- **Não** renderiza gráficos ou tabelas na interface Web/Tauri (responsabilidade do [Módulo 6](./06-interface-portais-viewer.md)).

---

## 3. Entidades, Estados e Contratos de Interface/Dados

### 3.1 Escopo de Visibilidade ("Somente Empresa para Funcionários")

| Papel Canônico | `corporate_activity_events` (Monitoramento) | `audit_events` + `VerifyChain` (Auditoria) | Observação de Governança |
| :--- | :---: | :---: | :--- |
| `COMPANY_ADMIN` | **Sim** (próprio `tenant_id`, somente `CORPORATE_MANAGED`) | **Sim** (próprio `tenant_id`) | Gerencia política de monitoramento e retenção. |
| `CORPORATE_AUDITOR` | **Sim** (somente leitura no próprio `tenant_id`) | **Sim** (somente leitura + `VerifyChain`) | Sem controle remoto e sem alteração de política. |
| `PLATFORM_PROVIDER` | **Não por padrão** (somente via *break-glass* autorizado pelo tenant + log imutável) | Padrão: apenas `VerifyChain`/saúde; detalhes nominais apenas via *break-glass* | Elimina acesso silencioso do provedor. |
| `INTERNAL_IT_SUPPORT` | **PROIBIÇÃO TOTAL (403)** | **PROIBIÇÃO TOTAL (403)** | Atende apenas chamados/suporte TI interno sem ver monitoramento dos colegas. |
| `SUPPORT_AGENT` | **PROIBIÇÃO TOTAL (403)** | **PROIBIÇÃO TOTAL (403)** | Atende apenas `CLIENT_ON_DEMAND` da própria carteira. |

### 3.2 Eventos Monitorados no Terminal Corporativo (`CORPORATE_MANAGED`)

| Categoria | Tipo de Evento | Campos Coletados | Salvaguardas Obrigatórias |
| :--- | :--- | :--- | :--- |
| **Execução de Processos** | `PROCESS_START`, `PROCESS_EXIT` | `process_name`, `executable_path` (normalizado), `pid`, `parent_pid`, `windows_session_id`, `windows_user_sid_hash` (ou usuário corporativo mapeado), `exit_code` (em `EXIT`), `occurred_at` (NTP). | **Zero argumentos de linha de comando (`command_line`) por padrão**, evitando vazamento de tokens OAuth, senhas CLI, URLs com query strings ou parâmetros sensíveis. |
| **Uso de Aplicações / Foco** | `APP_FOCUS_CHANGED` | `process_name`, `sanitized_window_title` (truncado, máx. 128 chars), `duration_ms`, `is_masked`, `occurred_at`. | Passa pelo `PrivacyMaskingController` antes de gravar no buffer: se `IsPasswordPropertyId == TRUE` ou título/processo na *deny-list* (bancos, gerenciadores de senha, abas anônimas, RH/saúde), grava apenas `[MASKED_SENSITIVE_CONTEXT]` e `is_masked = true`. |
| **Sessão Windows (WTS)** | `WTS_LOGON`, `WTS_LOGOFF`, `WTS_LOCK`, `WTS_UNLOCK`, `IDLE_START`, `IDLE_END` | `windows_session_id`, `event_subtype`, `idle_threshold_secs`, `occurred_at`. | Reaproveita `SessionNotificationEvent` de `agent/src/service/session.rs` acoplado ao serviço `Session 0`. |
| **Resiliência do Coletor** | `TELEMETRY_GAP` | `dropped_events_count`, `window_start`, `window_end`, `reason` (`buffer_overflow` / `tamper_detected`). | Garante auditabilidade honesta quando a máquina fica offline além da capacidade do buffer. |

### 3.3 Separação Estrita: `audit_events` vs. `corporate_activity_events` + `audit_checkpoints`

Manter telemetria de processos/janelas dentro de `audit_events` inviabilizaria o expurgo LGPD (porque apagar linhas de `audit_events` quebraria `sequence_number` e `previous_event_hash` em `audit.VerifyChain`). Portanto, o modelo de dados separa as duas camadas:

1. **`audit_events` (Cadeia Forense Imutável — `server/internal/database/schema.sql:125-136`):**
   - Registra eventos de governança, custódia e compliance: `AUTH_LOGIN`, `PROVIDER_BREAK_GLASS_ACCESS`, `CONSENT_GRANTED`, `CONSENT_REVOKED`, `SESSION_STARTED`, `SESSION_ENDED`, `KILL_SWITCH_TRIGGERED`, `FILE_TRANSFER`, `CORPORATE_POLICY_UPDATED`, `RETENTION_PURGE`.
   - Mantém `sequence_number`, `previous_event_hash`, `payload_hash`, `hmac_sha256` e RLS forçado por `tenant_id`.
   - **Alocação Atômica de Sequência (`WithTenantTx` + `pg_advisory_xact_lock`):** Toda gravação em `audit_events` ocorre em transação única via `WithTenantTx`, adquirindo `pg_advisory_xact_lock(hashtext('audit_events:' || tenant_id::text))` antes de consultar o último `sequence_number` e `hmac_sha256`, garantindo que gravações concorrentes de sessões ([Módulo 4](./04-sinalizacao-webrtc-sessoes.md)) e eventos `RETENTION_PURGE` deste módulo nunca colidam na restrição `UNIQUE(tenant_id, sequence_number)`.
2. **`audit_checkpoints` (Nova Tabela com RLS Forçado e Assinatura Anti-Forjamento):**
   - Campos: `id UUID`, `tenant_id UUID NOT NULL`, `checkpoint_seq BIGINT NOT NULL`, `checkpoint_hmac VARCHAR(64) NOT NULL`, `purged_before_seq BIGINT NOT NULL`, `purged_at TIMESTAMPTZ NOT NULL`, `audit_event_id UUID NOT NULL REFERENCES audit_events(id)`, `checkpoint_signature_hmac VARCHAR(64) NOT NULL`, `reason TEXT`, `created_at TIMESTAMPTZ DEFAULT NOW()`.
   - **Proteção contra Truncamento/Forjamento em Banco (`checkpoint_signature_hmac`):** `checkpoint_signature_hmac` é calculado exclusivamente no servidor utilizando `AUDIT_MASTER_KEY` sobre a tupla canônica `(tenant_id, checkpoint_seq, checkpoint_hmac, purged_before_seq, purged_at, audit_event_id)` e vinculado diretamente ao evento `RETENTION_PURGE` em `audit_events`. Sem a chave mestra fora do banco, um atacante com acesso SQL não consegue truncar linhas iniciais e fabricar um checkpoint válido.
   - **Evolução de `audit.VerifyChain` (`server/internal/audit/audit.go:113-147`):**
     - Hoje `VerifyChain` assume rigidamente `expectedPrevHash := GenesisHash` e `expectedSeq := int64(i + 1)` (`audit.go:118-120`).
     - Com `audit_checkpoints`, `VerifyChainFromCheckpoint(events, checkpoint)` **valida primeiro `checkpoint_signature_hmac`** com `AUDIT_MASTER_KEY` (falhando imediatamente se o checkpoint tiver assinatura ausente ou inválida) e só então inicia a validação contínua a partir de `GenesisHash` (se não houve poda) **ou** do `checkpoint_seq` / `checkpoint_hmac` validado, verificando ainda a presença do evento `RETENTION_PURGE` correspondente no encadeamento ativo — derrotando truncamentos/forjamentos apenas via banco sem gerar falsos positivos de `ErrBrokenSequence` ou `ErrPreviousHashMismatch`.
3. **`corporate_activity_events` (Nova Tabela de Telemetria Corporativa com RLS Forçado):**
   - Campos: `id UUID`, `tenant_id UUID NOT NULL`, `device_id UUID NOT NULL REFERENCES devices(id)`, `assigned_employee_user_id UUID REFERENCES users(id) ON DELETE SET NULL`, `agent_id VARCHAR(64) NOT NULL`, `event_type VARCHAR(32) NOT NULL`, `process_name VARCHAR(255)`, `executable_path TEXT`, `window_title_sanitized VARCHAR(255)`, `is_masked BOOLEAN DEFAULT FALSE`, `duration_ms BIGINT DEFAULT 0`, `session_user_ref VARCHAR(128)`, `batch_hmac VARCHAR(64) NOT NULL`, `occurred_at TIMESTAMPTZ NOT NULL`, `ingested_at TIMESTAMPTZ DEFAULT NOW()`.
   - Índices otimizados para consulta gerencial por `(tenant_id, device_id, occurred_at DESC)` e particionamento/expurgo por `occurred_at` conforme `retention_days` da política do tenant em `corporate_policies` (ex.: 90, 180 ou 365 dias).
4. **`corporate_policies` (Nova Tabela com RLS Forçado):**
   - Armazena a configuração corporativa do tenant (`enabled`, `collect_process_events`, `collect_window_focus`, `collect_wts_events`, `deny_list_processes`, `deny_list_title_patterns`, `retention_days`, `policy_version`, `policy_signature`) vinculada às rotas `GET/PUT /api/v1/monitoring/policy`.

### 3.4 Contratos de API e Ingestão

- **Ingestão pelo Agente (`POST /api/v1/agent/telemetry/batch`):**
  - Autenticação exclusiva de agente enrolado com `terminal_profile == CORPORATE_MANAGED` (rejeita `403` para `CLIENT_ON_DEMAND` ou credencial de usuário).
  - Recebe lotes assinados com `batch_hmac` / `nonce` e carimbo temporal local + sincronização NTP no servidor.
- **Consulta Gerencial (`GET /api/v1/monitoring/events`, `GET /api/v1/monitoring/summary`, `GET /api/v1/monitoring/devices/{id}/timeline`, `POST /api/v1/monitoring/export`):**
  - Middleware estrito: `tenantMiddleware + authMiddleware + RequireRoles(COMPANY_ADMIN, CORPORATE_AUDITOR)` (+ `PLATFORM_PROVIDER` **somente** com header/contexto de `break_glass_id` válido e ativo).
  - **Qualquer** requisição de `SUPPORT_AGENT` ou `INTERNAL_IT_SUPPORT` recebe `403 Forbidden` e registra tentativa negada em log de segurança.
- **Política de Monitoramento e Retenção (`GET/PUT /api/v1/monitoring/policy`):**
  - Exclusiva de `COMPANY_ADMIN`: define `enabled`, `collect_process_events`, `collect_window_focus`, `collect_wts_events`, `deny_list_processes`, `deny_list_title_patterns`, `retention_days` e versão assinada da `CorporatePolicy`.
- **Auditoria Forense (`GET /api/v1/audit/events`, `GET /api/v1/audit/verify`):**
  - Movida de `techRoles` (`router.go:92-93`) para `auditRoles` (`COMPANY_ADMIN`, `CORPORATE_AUDITOR`; `PLATFORM_PROVIDER` apenas em `/verify` ou com *break-glass* auditado em `/events`).

### 3.5 Buffer Offline Criptografado no Terminal Corporativo

- Localização: `%ProgramData%\VeloDesk\telemetry\spool.enc` com ACL NTFS restrita a `NT AUTHORITY\SYSTEM` e `BUILTIN\Administrators` (sem leitura/escrita por usuários padrão, impedindo adulteração ou exclusão pelo colaborador local).
- Criptografia em repouso utilizando chave protegida por **Windows DPAPI (`CryptProtectData` com escopo `CRYPTPROTECT_LOCAL_MACHINE`)** ou chave derivada vinculada à identidade do serviço.
- Limites configuráveis (ex.: 50 MB / 7 dias); ao atingir o teto, aplica política *drop-oldest* e insere evento sintético `TELEMETRY_GAP` com contagem de registros descartados.

---

## 4. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Minimização e Finalidade (Art. 6º, III LGPD):** coleta apenas metadados corporativos estritamente necessários (executável sem CLI args, título sanitizado/mascarado, logon/lock).
2. **Proibição de Vigilância Indiscriminada:**
   - **Zero Keylogging:** nenhuma chamada `SetWindowsHookEx(WH_KEYBOARD_LL)` ou captura de teclas é permitida para fins de monitoramento.
   - **Zero Captura Contínua de Tela/Áudio:** o módulo não grava vídeo nem tira screenshots periódicos em segundo plano.
   - **Regra da Moldura 4px:** a moldura colorida perimetral de 4px (`CaptureBorderController`) **NÃO** é exibida durante o monitoramento passivo corporativo; ela é exclusiva de sessões WebRTC ativas com transmissão de tela.
3. **Transparência Obrigatória ao Funcionário (Art. 6º, VI e Art. 9º LGPD):**
   - O System Tray corporativo exibe permanentemente o status *"Terminal Corporativo Gerenciado — Monitoramento de Atividade Corporativa Ativo ([Nome da Empresa])"*, permitindo visualizar a política de privacidade, os tipos de metadados coletados e o prazo de retenção (`retention_days`).
4. **Privacy Masking Dinâmico:** evolução de `PrivacyMaskingController` (`agent/src/privacy/masking.rs`) para combinar:
   - UI Automation (`IUIAutomationElement::CurrentIsPassword` / `IsPasswordPropertyId == TRUE`);
   - Detecção de Secure Desktop (`Winlogon` / UAC);
   - *Deny-list* de processos e padrões de título definidos na `CorporatePolicy` (ex.: `keepass.exe`, `1password.exe`, `bitwarden.exe`, bancos, navegação privada).
5. **Prevenção de Vazamento de Goroutines e Segurança de Memória (`velodesk-standards.md`):**
   - `unsafe` necessário para UI Automation COM ou DPAPI isolado em submódulos dedicados (ex.: `src/privacy/uia_interop.rs`) com invariantes `// SAFETY:` documentados e zero `.unwrap()`.

---

## 5. Dependências no DAG (Estritamente Acíclicas)

```text
M1 (RBAC & Carteira) ──► M2 (Auth Terminais) ──► M3 (Gate Local) ──► M4 (Sinalização & Sessões)
                                                                              │
                                                                              ▼
                                                                    M5 (Auditoria & Monit. Corp.)
                                                                              │
                                                                 ┌────────────┴────────────┐
                                                                 ▼                         ▼
                                                       M6 (Portais & Viewer)     M7 (Infra & Deploy)
```

- **Entradas consumidas:** papéis e bloqueio de `SUPPORT_AGENT` / `INTERNAL_IT_SUPPORT` (M1), `device_id` e perfil `CORPORATE_MANAGED` (M2), serviço `Session 0`, WTS e `PrivacyManager` (M3), eventos de sessão remota e transferência de arquivos (M4).
- **Saídas fornecidas:** APIs de monitoramento e verificação forense para o portal gerencial (M6) e políticas de retenção/expurgo automatizado + sincronização NTP Chrony (M7).

---

## 6. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que já adere | Lacunas / Pontos de Evolução Identificados |
| :--- | :--- | :--- |
| `server/internal/api/router.go:91-93` & `audit.go` | Existem endpoints `GET /api/v1/audit/events` e `GET /api/v1/audit/verify` utilizando `auditMgr.VerifyChain`. | **Lacuna Crítica:** ambas as rotas usam `techRoles` (`router.go:43`), permitindo que `TECHNICIAN` (`SUPPORT_AGENT`), `TECH_ATTENDED` e `TECH_UNATTENDED` acessem auditoria forense. Não existem rotas `/api/v1/monitoring/*` nem `/api/v1/agent/telemetry/batch`. |
| `server/internal/audit/audit.go:113-147` | Implementa cadeia sequencial por tenant (`GenesisHash`, `ComputePayloadHash`, `ComputeHMAC`, `VerifyChain`). | Não suporta `audit_checkpoints` nem `RETENTION_PURGE` — qualquer remoção de eventos antigos por retenção LGPD dispara `ErrBrokenSequence` / `ErrPreviousHashMismatch`. |
| `server/internal/database/schema.sql:125-136` & `models.go:160-171` | Tabela `audit_events` já possui `FORCE ROW LEVEL SECURITY` e índice `UNIQUE(tenant_id, sequence_number)`. | Faltam tabelas `corporate_activity_events`, `audit_checkpoints` (com `checkpoint_signature_hmac` e vínculo a `audit_event_id`) e `corporate_policies` (todas com RLS forçado), além da coluna `assigned_employee_user_id` em `devices`/`corporate_activity_events`. |
| `agent/src/privacy/masking.rs:41-67` | Estrutura `PrivacyMaskingController` com `is_sensitive_active()` thread-safe (`AtomicBool`). | Atualmente usa apenas `GetWindowTextW` e 4 palavras-chave (`credential`, `segurança do windows`, `senha`, `password` nas linhas 56–60), sem UI Automation `IsPasswordPropertyId` e sem *deny-list* configurável por política. |
| `agent/src/service/session.rs` & `agent/src/helpdesk/tray.rs` | `SessionNotificationEvent` tipado para `Logon`, `Logoff`, `Lock`, `Unlock`, `ConsoleConnect`; `SystemTrayController` estruturado. | Eventos WTS não são emitidos para um coletor de atividade corporativa; não existe coletor de processos (`PROCESS_START`/`EXIT`) sem CLI args nem foco de janela (`APP_FOCUS_CHANGED`), nem buffer offline criptografado em `%ProgramData%\VeloDesk\`, e `tray.rs` ainda não instancia ícone/menu Win32 completo com aviso de transparência corporativa. |

---

## 7. Critérios de Aceitação e Checklist de Validação

### Critérios de Aceitação do Módulo 5
1. **Bloqueio Absoluto para Atendimento e TI Interna:** Requisições de `SUPPORT_AGENT` e `INTERNAL_IT_SUPPORT` para `/api/v1/monitoring/*` e `/api/v1/audit/*` retornam `403 Forbidden`; nenhuma telemetria corporativa é coletada em `CLIENT_ON_DEMAND`.
2. **Acesso do Provedor Auditado:** `PLATFORM_PROVIDER` só consulta dados nominais de monitoramento com *break-glass* válido e ativo, gerando `PROVIDER_BREAK_GLASS_ACCESS` em `audit_events`.
3. **Conformidade LGPD no Coletor:** Coletor registra `PROCESS_START`/`EXIT` sem argumentos CLI, `APP_FOCUS_CHANGED` mascarado via UIA `IsPasswordPropertyId` + *deny-list*, eventos WTS, transparência no Tray corporativo e zero borda 4px durante monitoramento passivo.
4. **Resiliência Offline e Integridade Forense:** Desconexão do servidor armazena eventos criptografados sob `%ProgramData%\VeloDesk\` (ACL `SYSTEM`) com emissão de `TELEMETRY_GAP` em overflow; poda por retenção gera `audit_checkpoints` + `RETENTION_PURGE` mantendo `VerifyChain` íntegra.

### Checklist de Validação (`.agents/rules/velodesk-standards.md`)
- **Go (`server/`):**
  - `gofmt -l -w .`
  - `go vet ./...`
  - `go test -v -race -cover ./...` (testes de RBAC `403` em `/monitoring/*` e `/audit/*`, ingestão em lote, `VerifyChain` com `audit_checkpoints` e `RETENTION_PURGE`, e *break-glass* auditado)
- **Rust (`agent/`):**
  - `cargo check`
  - `cargo fmt --check`
  - `cargo clippy --all-targets --all-features -- -D warnings`
  - `cargo test` (testes de sanitização sem CLI args, *deny-list* de `PrivacyMaskingController`, buffer offline com overflow `TELEMETRY_GAP` e bloqueio de coleta quando `terminal_profile == CLIENT_ON_DEMAND`)
- **Versionamento:** Tag Git alvo `v2.4.0-phase4`.
