# Módulo 01: Identidade, Multi-Tenancy, RBAC e Carteira de Clientes

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Navegação:** [← Voltar para Arquitetura Principal (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 1 — Fundação Multi-Tenant, RBAC Estrito e Carteira  
> **Tag Git Alvo:** `v2.1.0-phase1`  
> **Posição no DAG:** Raiz do grafo (Sem dependências anteriores) → Desbloqueia: [Módulo 02](./02-autenticacao-terminais-enrollment.md), [Módulo 03](./03-autorizacao-baixo-nivel-terminal.md), [Módulo 04](./04-sinalizacao-webrtc-sessoes.md), [Módulo 05](./05-auditoria-monitoramento-corporativo.md), [Módulo 06](./06-interface-portais-viewer.md), [Módulo 07](./07-infraestrutura-deploy-observabilidade.md)

---

## 1. Cabeçalho & Navegação

| Atributo | Especificação |
| :--- | :--- |
| **Identificador** | M1 (`01-identidade-tenancy-carteira`) |
| **Componente Principal Afetado** | `server/` (Go: `database/`, `api/`, `auth/`, `audit/`, `hub/`) e contratos de domínio para `viewer/` e `agent/` |
| **Dependências Anteriores no DAG** | Nenhuma (Módulo fundacional) |
| **Módulos Dependentes** | [M2 — Autenticação de Terminais](./02-autenticacao-terminais-enrollment.md), [M3 — Autorização em Baixo Nível](./03-autorizacao-baixo-nivel-terminal.md), [M4 — Sinalização WebRTC](./04-sinalizacao-webrtc-sessoes.md), [M5 — Auditoria & Monitoramento](./05-auditoria-monitoramento-corporativo.md), [M6 — Interface & Portais](./06-interface-portais-viewer.md), [M7 — Infraestrutura & Deploy](./07-infraestrutura-deploy-observabilidade.md) |
| **Marco de Versionamento** | Etapa 1 — Tag `v2.1.0-phase1` (`.agents/rules/velodesk-standards.md`) |

---

## 2. Escopo e Objetivos

O Módulo 01 estabelece a fundação organizacional, relacional e criptográfica de identidade e controle de acesso do **VeloDesk**. Seu objetivo é garantir isolamento absoluto entre empresas contratantes (`tenants`), segregar o universo de **atendimento a clientes externos** do universo de **terminais corporativos internos**, formalizar a **carteira de clientes** por funcionário de atendimento e blindar o acesso à trilha de auditoria e monitoramento contra acessos indevidos ou *impersonation* silencioso.

Objetivos concretos deste módulo:
1. Definir o modelo de dados multi-tenant com entidades `tenants`, `client_companies`, `portfolio_assignments`, `users` e classificação obrigatória de terminais via `terminal_profile` (`CLIENT_ON_DEMAND` vs. `CORPORATE_MANAGED`).
2. Padronizar os **5 papéis humanos canônicos** (`PLATFORM_PROVIDER`, `COMPANY_ADMIN`, `INTERNAL_IT_SUPPORT`, `SUPPORT_AGENT`, `CORPORATE_AUDITOR`) e seus limites de visibilidade, eliminando o colapso de papéis hoje existente no código.
3. Garantir o **Invariante Negativo Absoluto para `SUPPORT_AGENT`**: funcionários que atendem clientes visualizam **exclusivamente** terminais `CLIENT_ON_DEMAND` (e seu status `ONLINE`/`OFFLINE`/`BUSY`) vinculados às `client_companies` de sua carteira, com **proibição total** de visualizar, consultar ou receber notificações de monitoramento/auditoria corporativa.
4. Substituir o *impersonation* silencioso do Provedor da Plataforma por um mecanismo formal de **Break-Glass Auditado** (`PROVIDER_BREAK_GLASS_ACCESS`), registrado na cadeia imutável `audit_events` do tenant.
5. Corrigir todas as falhas de isolamento e *schema drift* detectadas no backend Go atual (`server/internal/api/router.go`, `admin.go`, `middleware.go`, `hub/hub.go`, `database/schema.sql`, `database/models.go`).

---

## 3. Responsabilidades e Fronteiras (O que faz vs. O que NÃO faz)

### O que ESTE módulo FAZ
- Define e impõe **Row-Level Security (RLS)** forçado no PostgreSQL para todas as tabelas com escopo de tenant, incluindo novas tabelas `client_companies` e `portfolio_assignments` e proteção de `device_tags`.
- Define a matriz RBAC canônica e os middlewares/filtros de escopo por `tenant_id`, `client_company_id` e `terminal_profile`.
- Fecha os vazamentos de dados identificados em `/api/v1/admin/users`, `/api/v1/audit/*`, `/api/v1/devices`, `/api/v1/tickets`, `/api/v1/sessions` e `/ws/hub`.
- Governa a autenticação humana (Argon2id + JWT com `TenantID`, `UserID`, `Role`, `Scope`) e o fluxo de *grant* temporário de *break-glass* do `PLATFORM_PROVIDER`.
- Mantém a integridade da cadeia criptográfica `audit_events` (`server/internal/audit/audit.go`) para eventos de identidade, carteira, login e *break-glass*.

### O que este módulo NÃO FAZ
- **Não** realiza o enrollment criptográfico de máquinas nem substitui a identidade do binário `velodesk-agent` — responsabilidade do [Módulo 02](./02-autenticacao-terminais-enrollment.md).
- **Não** implementa o motor de consentimento local (`AuthorizationGate`), códigos temporários ou switch de permissão dentro do Windows — responsabilidade do [Módulo 03](./03-autorizacao-baixo-nivel-terminal.md).
- **Não** executa o roteamento SDP/ICE nem a máquina de estados de sessão WebRTC em `/ws` (embora forneça as regras de autorização e vínculo de carteira consumidas pelo [Módulo 04](./04-sinalizacao-webrtc-sessoes.md)).
- **Não** coleta nem processa eventos de processos, janelas abertas ou telemetria de atividade do colaborador — responsabilidade exclusiva do [Módulo 05](./05-auditoria-monitoramento-corporativo.md).
- **Não** constrói telas React/Tauri — apenas define os contratos RBAC e endpoints consumidos pelo [Módulo 06](./06-interface-portais-viewer.md).

---

## 4. Entidades, Estados e Contratos de Interface/Dados

### 4.1 Modelo de Entidades e Relacionamentos

```text
Plataforma (Provedor: PLATFORM_PROVIDER, tenant_id = NULL)
 └── Tenant (Empresa Contratante: tenants)
      ├── Users (users: COMPANY_ADMIN, INTERNAL_IT_SUPPORT, SUPPORT_AGENT, CORPORATE_AUDITOR)
      ├── ClientCompanies (client_companies: empresas-clientes finais atendidas pelo tenant)
      │    └── PortfolioAssignments (portfolio_assignments: N:N SUPPORT_AGENT <-> client_company)
      ├── Devices (devices)
      │    ├── terminal_profile = 'CLIENT_ON_DEMAND'  --> client_company_id NOT NULL
      │    └── terminal_profile = 'CORPORATE_MANAGED' --> client_company_id IS NULL, assigned_employee_user_id
      ├── Tickets & Sessions (com client_company_id e terminal_profile desnormalizados)
      └── AuditEvents (audit_events: cadeia SHA-256 + HMAC-SHA256 com RLS)
```

#### Especificação das Entidades SQL (Alvo)

1. **`tenants`** (já existente em `server/internal/database/schema.sql:6-16`):
   - `id UUID PRIMARY KEY`, `name`, `slug UNIQUE`, `logo_url`, `primary_color`, `max_devices`, `status` (`ACTIVE`/`BLOCKED`), `created_at`, `updated_at`.
   - Permanece sem RLS restritivo por tenant único para permitir lookup público de branding (`GET /api/v1/tenants/{slug}`) e gestão master pelo `PLATFORM_PROVIDER`.
2. **`client_companies`** *(Nova entidade obrigatória)*:
   - `id UUID PRIMARY KEY DEFAULT uuid_generate_v4()`
   - `tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE`
   - `name VARCHAR(255) NOT NULL`
   - `slug VARCHAR(100) NOT NULL`
   - `document_number VARCHAR(32) DEFAULT ''` (CNPJ/identificador corporativo opcional)
   - `default_consent_policy VARCHAR(32) NOT NULL DEFAULT 'SWITCH_AND_CODE' CHECK (default_consent_policy IN ('CODE_ONLY', 'SWITCH_ONLY', 'SWITCH_AND_CODE'))`
   - `status VARCHAR(32) NOT NULL DEFAULT 'ACTIVE'` (`ACTIVE` | `SUSPENDED`)
   - `created_at TIMESTAMPTZ DEFAULT NOW()`, `updated_at TIMESTAMPTZ DEFAULT NOW()`
   - `UNIQUE(tenant_id, name)`, `UNIQUE(tenant_id, slug)` + RLS forçado (`ENABLE` + `FORCE ROW LEVEL SECURITY` com política `AS RESTRICTIVE`).
3. **`portfolio_assignments`** *(Nova entidade obrigatória — Carteira de Clientes)*:
   - `id UUID PRIMARY KEY DEFAULT uuid_generate_v4()`
   - `tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE`
   - `user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE` (deve pertencer ao mesmo `tenant_id` e ter papel `SUPPORT_AGENT`)
   - `client_company_id UUID NOT NULL REFERENCES client_companies(id) ON DELETE CASCADE`
   - `assigned_by UUID REFERENCES users(id) ON DELETE SET NULL`
   - `status VARCHAR(32) NOT NULL DEFAULT 'ACTIVE'` (`ACTIVE` | `REVOKED`)
   - `created_at TIMESTAMPTZ DEFAULT NOW()`, `revoked_at TIMESTAMPTZ`
   - `UNIQUE(tenant_id, user_id, client_company_id)` + RLS forçado por `tenant_id`.
4. **`users`** (evolução de `schema.sql:19-30`):
   - Mantém `id`, `tenant_id` (nullable **apenas** para `PLATFORM_PROVIDER`), `name`, `email`, `password_hash` (Argon2id), `role`, `status`, `mfa_secret`.
   - Constraint de integridade: `(role = 'PLATFORM_PROVIDER' AND tenant_id IS NULL) OR (role <> 'PLATFORM_PROVIDER' AND tenant_id IS NOT NULL)`.
   - `UNIQUE(tenant_id, LOWER(email))` para usuários de tenant e unicidade global para `PLATFORM_PROVIDER`.
5. **Extensão de `devices` (`terminal_profile` e vínculo de carteira)**:
   - `terminal_profile VARCHAR(32) NOT NULL CHECK (terminal_profile IN ('CLIENT_ON_DEMAND', 'CORPORATE_MANAGED'))`
   - `client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT` (nulo apenas quando `terminal_profile = 'CORPORATE_MANAGED'`)
   - `assigned_employee_user_id UUID REFERENCES users(id) ON DELETE SET NULL` (aplicável a `CORPORATE_MANAGED`)
   - Regra estrutural (`CHECK` SQL):
     ```sql
     CHECK (
       (terminal_profile = 'CLIENT_ON_DEMAND' AND client_company_id IS NOT NULL)
       OR
       (terminal_profile = 'CORPORATE_MANAGED' AND client_company_id IS NULL)
     )
     ```
6. **`provider_break_glass_grants`** *(Nova entidade de governança LGPD)*:
   - `id UUID PRIMARY KEY DEFAULT uuid_generate_v4()`
   - `tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE`
   - `provider_user_id UUID NOT NULL REFERENCES users(id)`
   - `approved_by_user_id UUID NOT NULL REFERENCES users(id)` (`COMPANY_ADMIN` do tenant)
   - `scope VARCHAR(64) NOT NULL` (`SUPPORT_DIAGNOSTICS` | `AUDIT_INSPECTION` | `MONITORING_INSPECTION`)
   - `reason TEXT NOT NULL`
   - `expires_at TIMESTAMPTZ NOT NULL` (TTL **padrão de 60 minutos**, **máximo de 4 horas**)
   - `revoked_at TIMESTAMPTZ`, `created_at TIMESTAMPTZ DEFAULT NOW()`
7. **Desnormalização de Escopo em `tickets` e `sessions` & Correção de Drift (`models.go` vs. `schema.sql`):**
   - Em `server/internal/database/models.go:113` e `140`, `Ticket` define `AgentID string` e `SessionLog` define `TechName string`, porém as colunas `agent_id` e `tech_name` **não existem** nas tabelas `tickets` (`schema.sql:75-85`) e `sessions` (`schema.sql:99-109`), sendo descartadas silenciosamente em `postgres.go:482-498` e `590-625`.
   - Como `tickets.device_id` é anulável (`schema.sql:78`) e `sessions.agent_id` referencia apenas string `VARCHAR(64)` (`schema.sql:103`), a migração de M1 adiciona em **`tickets`** e **`sessions`** as colunas desnormalizadas **`terminal_profile VARCHAR(32) NOT NULL`** e **`client_company_id UUID REFERENCES client_companies(id) ON DELETE RESTRICT`** (preenchidas autoritativamente no servidor a partir do dispositivo/token), além de `tickets.agent_id VARCHAR(64) DEFAULT ''`, `sessions.tech_name VARCHAR(255) DEFAULT ''` e `device_tags.tenant_id UUID NOT NULL` com política RLS própria (`schema.sql:68-72`, hoje sem `tenant_id` nem RLS).

---

### 4.2 Papéis Canônicos, Aliases Legados e Normalização Estrita

| Papel Canônico | Aliases Legados Aceitos (Leitura/Migração) | Escopo de Visibilidade | Descrição Funcional |
| :--- | :--- | :--- | :--- |
| `PLATFORM_PROVIDER` | `SUPERADMIN`, `SUPER_ADMIN` (`models.go:11,16`) | Global (governança) | Provisiona/bloqueia `tenants`, configura `max_devices`, verifica saúde e `VerifyChain` criptográfico. **Sem** acesso silencioso a sessões/telemetria de tenants. |
| `COMPANY_ADMIN` | `ADMIN` (`models.go:12`) | Próprio `tenant_id` | Administra usuários, empresas-clientes, carteiras (`portfolio_assignments`), dispositivos, políticas, suporte interno e módulo de auditoria/monitoramento ("Somente Empresa para Funcionários"). |
| `INTERNAL_IT_SUPPORT` | *(Novo papel; nunca colapsado em `SUPPORT_AGENT`)* | Próprio `tenant_id` + `CORPORATE_MANAGED` | Realiza suporte remoto interno em estações `CORPORATE_MANAGED` conforme política da empresa. **Proibido** de acessar monitoramento/auditoria de atividades ou `CLIENT_ON_DEMAND` fora do escopo. |
| `SUPPORT_AGENT` | `TECHNICIAN`, `TECH_ATTENDED`, `TECH_UNATTENDED` (`models.go:13,17-21`) | Próprio `tenant_id` + `CLIENT_ON_DEMAND` da carteira | Visualiza **apenas** `CLIENT_ON_DEMAND` das `client_companies` atribuídas em sua carteira (incluindo status `ONLINE`/`OFFLINE`/`BUSY`), atende chamados dessa carteira e solicita conexão sob demanda (Fluxo 1). |
| `CORPORATE_AUDITOR` | `AUDITOR` (`models.go:19,22`) | Próprio `tenant_id` (somente leitura) | Consulta e exporta `audit_events` e `corporate_activity_events` e valida integridade criptográfica. **Não** inicia controle remoto nem altera configurações/carteiras. |

> **Regra de Papel Único (*Single-Role* / Segregação de Funções):**  
> Cada conta em `users` possui exatamente **um** papel canônico (`role` escalar). Os papéis `INTERNAL_IT_SUPPORT` e `SUPPORT_AGENT` são **mutuamente exclusivos por conta**: um colaborador que eventualmente desempenhe atendimento interno corporativo e atendimento a clientes externos deve utilizar **duas contas distintas** com credenciais separadas, impedindo qualquer vazamento de contexto entre `CORPORATE_MANAGED` e carteiras `CLIENT_ON_DEMAND`.
>
> **Correção Obrigatória em `server/internal/api/admin.go:274-284`:**  
> Atualmente, o `switch req.Role` em `HandleAdminUsers` converte qualquer role desconhecida — **incluindo `AUDITOR` (`CORPORATE_AUDITOR`)** — para `RoleTechnician` via cláusula `default`, além de colapsar `TECH_ATTENDED` e `TECH_UNATTENDED` em `RoleTechnician`. Na evolução de M1, o parser de papéis deve rejeitar com `400 Bad Request` qualquer papel não reconhecido e mapear explicitamente os 5 papéis canônicos sem rebaixamento silencioso.

---

### 4.3 Matriz RBAC Completa e Invariantes Negativos

| Operação / Recurso | `PLATFORM_PROVIDER` | `COMPANY_ADMIN` | `INTERNAL_IT_SUPPORT` | `SUPPORT_AGENT` | `CORPORATE_AUDITOR` |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **Tenants (`/api/v1/admin/tenants/*`)** | Sim (CRUD Global) | **403** | **403** | **403** | **403** |
| **Usuários Globais (`/api/v1/admin/users`)** | Sim (Somente Provedor) | **403** *(fecha escalação atual)* | **403** | **403** | **403** |
| **Usuários do Tenant (`/api/v1/tenants/users`)** | Via Break-Glass | Sim (próprio tenant) | **403** | **403** | **403** |
| **Empresas-Clientes & Carteiras (`/api/v1/client-companies`, `/api/v1/portfolios`)** | Via Break-Glass | Sim (próprio tenant) | **403** | Leitura da própria carteira apenas | Leitura (próprio tenant) |
| **Registrar/Editar Dispositivo (`POST /api/v1/devices`)** | Via Break-Glass | Sim (próprio tenant) | Conforme política TI | **403** *(apenas enrollment/admin)* | **403** |
| **Listar `CLIENT_ON_DEMAND` + Status (`ONLINE`/`OFFLINE`/`BUSY`)** | Metadados agregados ou Break-Glass | Sim (todo o tenant) | **403** | **Somente empresas-clientes da própria carteira** | Somente leitura |
| **Listar `CORPORATE_MANAGED`** | Metadados agregados ou Break-Glass | Sim (todo o tenant) | Sim (próprio tenant) | **PROIBIÇÃO TOTAL (403 / oculto)** | Sim (somente leitura) |
| **Iniciar Sessão Remota Fluxo 1 (`CLIENT_ON_DEMAND`)** | Emergência se break-glass explícito | Conforme política | **403** | **Somente carteira + consentimento local** | **403** |
| **Iniciar Sessão Remota Fluxo 2 (`CORPORATE_MANAGED`)** | Apenas Break-Glass autorizado | Sim (conforme política) | Sim (conforme política) | **PROIBIÇÃO TOTAL (403)** | **403** |
| **Chamados (`GET /api/v1/tickets/*`)** | Via Break-Glass | Sim (todo o tenant) | Apenas internos corporativos | **Somente carteira do operador** | Somente leitura |
| **Sessões e Transferências (`GET /api/v1/sessions/*`)** | Via Break-Glass | Sim (todo o tenant) | Apenas sessões internas próprias | **Somente `CLIENT_ON_DEMAND` da carteira** | Somente leitura |
| **Auditoria Forense (`GET /api/v1/audit/events`, `/verify`)** | Apenas `/verify` ou Break-Glass nominal | Sim (próprio tenant) | **PROIBIÇÃO TOTAL (403)** | **PROIBIÇÃO TOTAL (403)** | Sim (somente leitura) |
| **Monitoramento Corporativo (`/api/v1/monitoring/*`)** | Apenas via Break-Glass autorizado | Sim (próprio tenant) | **PROIBIÇÃO TOTAL (403)** | **PROIBIÇÃO TOTAL (403)** | Sim (somente leitura) |

---

### 4.4 Fechamento dos Vazamentos em Rotas REST e `/ws/hub`

1. **Fechamento de `/api/v1/admin/users` (`router.go:55` e `admin.go:201-322`):**
   - **Problema atual:** `router.go:55` protege `/api/v1/admin/users` com `adminRole` (que inclui `ADMIN`), permitindo que um administrador de um tenant liste **todos os usuários de todos os tenants** via `ListAllUsers()` (`admin.go:216`) e crie um novo `SUPERADMIN` com `TenantID = uuid.Nil` (`admin.go:275-277`).
   - **Contrato alvo:** Substituir `adminRole` por `superAdminRole` (`PLATFORM_PROVIDER`) na rota `/api/v1/admin/users`. Administradores de tenant (`COMPANY_ADMIN`) utilizam exclusivamente `/api/v1/tenants/users`, onde `tenant_id` é fixado pelo JWT e criação de `PLATFORM_PROVIDER` retorna `403 Forbidden`.
2. **Fechamento de `/api/v1/audit/events` e `/api/v1/audit/verify` (`router.go:92-93`):**
   - **Problema atual:** Ambas as rotas usam `techRoles` (`router.go:43`), liberando a trilha de auditoria para `TECHNICIAN`, `TECH_ATTENDED` e `TECH_UNATTENDED`.
   - **Contrato alvo:** Criar middleware `auditReadRoles := RequireRoles(RoleCompanyAdmin, RoleCorporateAuditor)` (e `RequireBreakGlassOrVerify` para `PLATFORM_PROVIDER`). Qualquer token `SUPPORT_AGENT` ou `INTERNAL_IT_SUPPORT` recebe `403 Forbidden` imediato.
3. **Escopo de Carteira em `devices`, `groups`, `tags`, `tickets`, `sessions` e `transfers`:**
   - `GET /api/v1/devices`: quando `claims.Role == SUPPORT_AGENT`, a query SQL junta `portfolio_assignments` (`status = 'ACTIVE'`, `user_id = claims.UserID`) e filtra `terminal_profile = 'CLIENT_ON_DEMAND'`.
   - `POST /api/v1/devices`: bloqueado (`403`) para `SUPPORT_AGENT`; criação de dispositivos ocorre via fluxo de enrollment autenticado (M2) ou `COMPANY_ADMIN`.
   - `GET /api/v1/groups` e `GET /api/v1/tags`: `device_groups` e `tags` passam a ser escopados por `terminal_profile` e/ou `client_company_id` (ou filtrados via existência de dispositivos autorizados no escopo do operador). Para `SUPPORT_AGENT`, a listagem retorna apenas grupos/tags associados a terminais `CLIENT_ON_DEMAND` de sua carteira, impedindo vazamento de nomes organizacionais internos como `"Diretoria"` ou `"Servidores"` pertencentes a `CORPORATE_MANAGED`.
   - `GET /api/v1/tickets`, `GET /api/v1/tickets/{id}`, `PUT /api/v1/tickets/{id}`, `GET/POST /api/v1/tickets/{id}/messages`: para `SUPPORT_AGENT`, filtra obrigatoriamente pelas colunas desnormalizadas `terminal_profile = 'CLIENT_ON_DEMAND'` e `client_company_id` da sua carteira. No caminho público `POST /api/v1/tickets` (`optionalAuth`), caso `device_id` ou `agent_id` sejam informados, o servidor valida obrigatoriamente que o dispositivo pertence ao `tenant_id` efetivo (e ao token/identidade do agente remetente quando autenticado) antes de herdar `terminal_profile` e `client_company_id`, evitando *cross-tenant device attachment*; consultas subsequentes em `GET /api/v1/tickets/{id}` e `/messages` sem JWT corporativo exigem `ticket_token` assinado (HMAC/JWT de escopo restrito ao `ticket_id` + `tenant_id`), impedindo enumeração anônima por UUID.
   - `GET /api/v1/sessions` e `GET /api/v1/sessions/{id}/transfers`: filtrados para `SUPPORT_AGENT` exclusivamente pelas colunas `terminal_profile = 'CLIENT_ON_DEMAND'` e `client_company_id` pertencente à sua carteira.
4. **Fechamento do `/ws/hub` (`router.go:96-147` e `hub/hub.go`):**
   - **Problema atual:** Se o cliente conectar sem token JWT usando apenas `?tenant=<slug>`, `router.go:108,118-122` registra o assinante com `subRole = "ANONYMOUS"` em `tenantSubs[subTenantID]`, fazendo com que receba **todos os broadcasts `BroadcastToTenant`** (`new_ticket`, `ticket_update`, `device_status`, `file_transfer_alert`) sem autenticação. Além disso, `BroadcastToTenant` (`hub/hub.go:133-162`) envia indistintamente para todos os inscritos do tenant sem filtrar papel ou carteira.
   - **Contrato alvo:**
     - Assinatura em canais de tenant (`tenantSubs`) exige **JWT válido**; conexões sem JWT só podem se inscrever em um `ticket_id` específico mediante `ticket_token` assinado válido (e nunca em `tenantSubs`).
     - `Subscriber` (`hub/hub.go:34-41`) passa a armazenar `UserID uuid.UUID`, `Role string` e `AllowedCompanyIDs map[uuid.UUID]bool` (carregados na conexão).
     - `BroadcastToTenant` passa a exigir metadados de roteamento (`TargetProfile`, `ClientCompanyID`, `Category`) e **filtra por papel e carteira** antes de escrever em `sub.Send`, garantindo que `SUPPORT_AGENT` jamais receba status de `CORPORATE_MANAGED`, chamados de outra carteira ou alertas de monitoramento/auditoria.
5. **Governança do `PLATFORM_PROVIDER` (Eliminação do Impersonation Silencioso):**
   - **Problema atual:** `middleware.go:81-99` (`GetEffectiveTenantID`) permite que `SUPERADMIN` passe `X-Tenant-ID`, `X-Tenant-Slug` ou `?tenant_id=` e atue em qualquer endpoint do tenant como se fosse usuário local, sem registro de acesso e sem consentimento (usado em `SuperAdminDashboard.tsx:444`).
   - **Contrato alvo:**
     - Por padrão, `PLATFORM_PROVIDER` pode apenas gerenciar `tenants` (`max_devices`, `status`, branding) e invocar `GET /api/v1/audit/verify` (resultado booleano de integridade matemática + contagem, sem retornar payloads nominais).
     - Qualquer acesso a rotas de dados operacionais, usuários, sessões, auditoria nominal ou monitoramento de um tenant pelo `PLATFORM_PROVIDER` exige que `GetEffectiveTenantID` + `BreakGlassMiddleware` verifiquem um registro ativo em `provider_break_glass_grants` (aprovado pelo `COMPANY_ADMIN`, dentro do TTL e com escopo compatível), emitindo obrigatoriamente o evento `PROVIDER_BREAK_GLASS_ACCESS` na tabela `audit_events` do tenant alvo.

---

## 5. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Minimização e Finalidade (LGPD Art. 6º, I e III):** Funcionários de atendimento (`SUPPORT_AGENT`) recebem exclusivamente dados necessários ao suporte dos clientes de sua carteira; telemetria corporativa interna e auditoria são estritamente invisíveis a eles em API, WebSocket e SQL.
2. **Isolamento Criptográfico/Relacional em Profundidade (LGPD Art. 46º):** Toda consulta transacional executa `SET LOCAL app.current_tenant_id = '<uuid>'` via `PostgresStore.WithTenantTx` (`postgres.go`), com `FORCE ROW LEVEL SECURITY` em `users`, `client_companies`, `portfolio_assignments`, `device_groups`, `tags`, `devices`, `device_tags`, `tickets`, `ticket_messages`, `sessions`, `file_transfers` e `audit_events`.
3. **Derivação Forte de Credenciais:** Senhas de usuários e administradores sempre derivadas com **Argon2id** (`64 MB`, `t=1`, `p=4`, `salt=16B`, `key=32B` conforme `server/internal/auth/passwords.go`).
4. **Rastreabilidade de Acesso Privilegiado e Atomicidade da Cadeia Forense (LGPD Art. 48º):** Todo login (`AUTH_LOGIN`), alteração de carteira (`PORTFOLIO_ASSIGNED` / `PORTFOLIO_REVOKED`), criação/bloqueio de usuário (`USER_CREATED` / `USER_BLOCKED`) e uso de *break-glass* (`PROVIDER_BREAK_GLASS_ACCESS`) é selado na cadeia `audit_events` com HMAC-SHA256 e carimbo Chrony NTP. Para prevenir condições de corrida em `sequence_number` (`UNIQUE(tenant_id, sequence_number)` em `schema.sql:135`), a leitura do último elo e a inserção do próximo (`GetLastAuditEvent` + `AppendAuditEvent` em `postgres.go:676-741`) **devem executar em uma única transação** (`WithTenantTx`) serializada por lock por tenant (`SELECT pg_advisory_xact_lock(hashtext(tenant_id::text))` ou linha de cabeça em `audit_chain_heads`).
5. **Rejeição *Fail-Closed*:** Ausência de `tenant_id` efetivo, ausência de vínculo ativo em `portfolio_assignments`, papel desconhecido ou ausência de *grant* de *break-glass* resultam em `401 Unauthorized` ou `403 Forbidden`, nunca em fallback permissivo.

---

## 6. Dependências no DAG (Estritamente Acíclicas)

- **Depende de:** Nenhum módulo anterior (Módulo raiz **M1**).
- **É pré-requisito para:**
  - [Módulo 02 (`02-autenticacao-terminais-enrollment.md`)](./02-autenticacao-terminais-enrollment.md): consome `tenants`, `client_companies` e `terminal_profile` para emitir credenciais e vincular novos dispositivos.
  - [Módulo 03 (`03-autorizacao-baixo-nivel-terminal.md`)](./03-autorizacao-baixo-nivel-terminal.md): consome `terminal_profile` e os papéis canônicos (`SUPPORT_AGENT`, `COMPANY_ADMIN`, `INTERNAL_IT_SUPPORT`) para impor as regras do `AuthorizationGate`.
  - [Módulo 04 (`04-sinalizacao-webrtc-sessoes.md`)](./04-sinalizacao-webrtc-sessoes.md): consome a matriz RBAC e `portfolio_assignments` para autorizar `connect_request` no `/ws`.
  - [Módulo 05 (`05-auditoria-monitoramento-corporativo.md`)](./05-auditoria-monitoramento-corporativo.md): herda a cadeia `audit_events`, o isolamento `CORPORATE_MANAGED` e o bloqueio de `SUPPORT_AGENT`.
  - [Módulo 06 (`06-interface-portais-viewer.md`)](./06-interface-portais-viewer.md): consome os papéis canônicos e endpoints para renderizar portais segregados.
  - [Módulo 07 (`07-infraestrutura-deploy-observabilidade.md`)](./07-infraestrutura-deploy-observabilidade.md): empacota migrações SQL, remoção de fallbacks de segredos e políticas operacionais.

---

## 7. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que Já Adere | Lacuna / Ponto de Evolução Identificado |
| :--- | :--- | :--- |
| `server/internal/database/schema.sql` | Possui RLS forçado (`ENABLE` + `FORCE` + `AS RESTRICTIVE`) em 9 tabelas (`users`, `device_groups`, `tags`, `devices`, `tickets`, `ticket_messages`, `sessions`, `file_transfers`, `audit_events`). | Faltam `client_companies`, `portfolio_assignments`, `provider_break_glass_grants` e coluna `terminal_profile` em `devices`; `device_tags` (linhas 68-72) não tem `tenant_id` nem RLS; faltam `tickets.agent_id` e `sessions.tech_name` usados em `models.go`. |
| `server/internal/database/models.go` | Define constantes de papéis (`RoleSuperAdmin`, `RoleAdmin`, `RoleTechnician`, `RoleAuditor` nas linhas 10-23) e structs com `TenantID`. | Faltam constantes canônicas (`PLATFORM_PROVIDER`, `COMPANY_ADMIN`, `INTERNAL_IT_SUPPORT`, `SUPPORT_AGENT`, `CORPORATE_AUDITOR`), `TerminalProfile`, `ClientCompany` e `PortfolioAssignment`; `Ticket.AgentID` (linha 113) e `SessionLog.TechName` (linha 140) sofrem drift com `schema.sql`. |
| `server/internal/database/postgres.go` | `WithTenantTx` executa `SET LOCAL app.current_tenant_id = $1`, garantindo isolamento transacional no pool SQL. | `UpsertDevice` (`postgres.go:411`) usa `ON CONFLICT (agent_id)` global; faltam queries de filtro por carteira (`portfolio_assignments`), escopo de `groups`/`tags` e suporte a `client_companies`; `GetLastAuditEvent` + `AppendAuditEvent` (`postgres.go:676-741`) operam em transações separadas sem lock atômico por tenant. |
| `server/internal/api/router.go` | Separa rotas por grupo e compõe `tenantMiddleware`, `authMiddleware` e `RequireRoles`. | Linha 55 usa `adminRole` em `/api/v1/admin/users` (expondo lista global a `ADMIN`); linhas 92-93 usam `techRoles` em `/api/v1/audit/events` e `/verify` (vazamento para técnicos); linhas 107-126 permitem inscrição `ANONYMOUS` no `/ws/hub` apenas com `?tenant=<slug>`. |
| `server/internal/api/admin.go` | Cria tenants, popula contadores e sanitiza `PasswordHash` na listagem de usuários. | Linha 216 chama `ListAllUsers()` sem bloquear `ADMIN` de tenant; linhas 274-284 colapsam `TECH_ATTENDED`/`TECH_UNATTENDED` e mapeiam `default` (inclusive `AUDITOR`) para `RoleTechnician`. |
| `server/internal/api/middleware.go` | Valida JWT, verifica divergência `claims.TenantID != tenant.ID` para usuários de tenant e aplica `RequireRoles`. | Linhas 81-99 permitem que `SUPERADMIN` injete `X-Tenant-ID`/`X-Tenant-Slug` silenciosamente sem consentimento nem `audit_events`; linha 39 usa CORS `*`. |
| `server/internal/api/devices.go`, `tickets.go`, `sessions.go` | Escopam consultas por `tenantID` efetivo via `GetEffectiveTenantID`. | Não aplicam filtro de `portfolio_assignments` nem `terminal_profile` para `SUPPORT_AGENT`; `POST /api/v1/devices` aberto para `techRoles`; rotas de ticket por ID aceitam `optionalAuth` sem `ticket_token`. |
| `server/internal/hub/hub.go` | Gerencia assinantes por tenant e por ticket com `sync.RWMutex` e `PumpSubscriber`. | `Subscriber` (linhas 34-41) não guarda `UserID` nem carteira; `BroadcastToTenant` (linhas 133-162) envia eventos para todos os inscritos do tenant sem filtrar papel/carteira. |
| `server/internal/audit/audit.go` | Implementa cadeia sequencial SHA-256 + HMAC-SHA256 (`GenesisHash`, `CreateAuditEvent`, `VerifyChain`). | Faltam os novos tipos de evento (`PORTFOLIO_ASSIGNED`, `PORTFOLIO_REVOKED`, `PROVIDER_BREAK_GLASS_ACCESS`, `USER_ROLE_CHANGED`) e separação explícita para `PLATFORM_PROVIDER` usar `/verify` sem vazar dados nominais sem *break-glass*. |

---

## 8. Critérios de Aceitação e Checklist de Validação (`.agents/rules/velodesk-standards.md`)

### Critérios de Aceitação Funcionais e de Segurança
1. `SUPPORT_AGENT` autenticado recebendo `403 Forbidden` em `/api/v1/audit/events`, `/api/v1/audit/verify`, `/api/v1/monitoring/*`, `/api/v1/admin/*` e `POST /api/v1/devices`.
2. `GET /api/v1/devices`, `GET /api/v1/tickets` e `GET /api/v1/sessions` retornando para `SUPPORT_AGENT` exclusivamente registros `CLIENT_ON_DEMAND` de `client_companies` atribuídas em `portfolio_assignments` com status `ACTIVE` — zero `CORPORATE_MANAGED` e zero clientes fora da carteira.
3. `INTERNAL_IT_SUPPORT` recebendo `403 Forbidden` em `/api/v1/audit/*`, `/api/v1/monitoring/*` e em dispositivos `CLIENT_ON_DEMAND`.
4. `COMPANY_ADMIN` recebendo `403 Forbidden` em `/api/v1/admin/users` e impossibilitado de listar usuários de outros tenants ou criar `PLATFORM_PROVIDER`.
5. `admin.go` preservando explicitamente `CORPORATE_AUDITOR` e `INTERNAL_IT_SUPPORT`, rejeitando roles inválidas com `400 Bad Request`.
6. `/ws/hub` rejeitando assinatura em `tenantSubs` sem JWT válido e filtrando broadcasts por papel e carteira em `hub.go`.
7. Acesso de `PLATFORM_PROVIDER` a rotas operacionais de um tenant bloqueado sem grant ativo em `provider_break_glass_grants` e gerando obrigatoriamente evento `PROVIDER_BREAK_GLASS_ACCESS` em `audit_events`.
8. Testes automatizados comprovando isolamento SQL/RLS entre Tenants A e B e entre Carteiras 1 e 2 dentro do mesmo Tenant.

### Checklist Obrigatório de Validação ao Implementar (`.agents/rules/velodesk-standards.md` §3)
```powershell
cd d:\Code\VeloDesk\server
gofmt -l -w .
go vet ./...
go test -v -race -cover ./...
```
**Marco Git:** Commit atômico seguindo Conventional Commits (ex.: `feat(server): implementar multi-tenancy com carteiras, RBAC estrito e break-glass`) e criação da tag `v2.1.0-phase1` somente após 100% de aprovação sem warnings.
