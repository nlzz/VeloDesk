# Módulo 6 — Experiência Web/Tauri, Portais Segregados por Papel e Viewer Remoto

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Documento Principal:** [Arquitetura VeloDesk (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 5 — Portais Segregados e UX no Viewer Web/Tauri  
> **Tag Git Alvo:** `v2.5.0-phase5`  
> **Posição no DAG:**  
> - **Depende de:** [Módulo 1 — Identidade, Multi-Tenancy, RBAC e Carteira](./01-identidade-tenancy-carteira.md), [Módulo 2 — Identidade, Provisionamento e Autenticação de Terminais](./02-autenticacao-terminais-enrollment.md), [Módulo 3 — Motor de Autorização em Baixo Nível no Terminal](./03-autorizacao-baixo-nivel-terminal.md), [Módulo 4 — Sinalização WebRTC, Controle de Sessão e Roteamento Seguro](./04-sinalizacao-webrtc-sessoes.md), [Módulo 5 — Auditoria Forense e Monitoramento Corporativo](./05-auditoria-monitoramento-corporativo.md)  
> - **Dependentes diretos/indiretos:** [Módulo 7 — Infraestrutura, Deploy, Distribuição e Observabilidade](./07-infraestrutura-deploy-observabilidade.md)

---

## 1. Escopo e Objetivos

O **Módulo 6** define a segregação rigorosa de portais e fluxos de interface do usuário no frontend React/TypeScript (`viewer/src/`) e no container desktop Tauri v2 (`viewer/src-tauri/`), garantindo que cada persona visualize e opere **exclusivamente** os recursos permitidos pelo seu papel e escopo multi-tenant.

Seus objetivos são:
1. Substituir o dashboard único atual por **portais segregados por papel** (`PLATFORM_PROVIDER`, `COMPANY_ADMIN` / `CORPORATE_AUDITOR`, `INTERNAL_IT_SUPPORT` e `SUPPORT_AGENT`), eliminando o *impersonation* silencioso do Super-Admin (`SuperAdminDashboard.tsx:444`) e removendo `AuditView` para perfis não autorizados (`OfficeDashboard.tsx`, `TenantNavbar.tsx`).
2. Introduzir as telas de gestão de **Empresas-Clientes (`ClientAccount`)** e **Carteiras de Atendimento (`PortfolioAssignment`)** para a gerência da empresa contratante.
3. Adequar a UX do **Fluxo 1 (Atendimento Sob Demanda)** em `ConnectionModal.tsx` e `DevicesView.tsx` para suportar código temporário rotativo gerado localmente no PC do cliente, exibição de estado do switch local de permissão e feedback claro de recusas/cooldown.
4. Entregar o painel exclusivo **"Monitoramento Corporativo (Somente Empresa para Funcionários)"** para `COMPANY_ADMIN` e `CORPORATE_AUDITOR`, o fluxo real de download de instaladores diferenciados por perfil em `DeviceActionModals.tsx` e a evolução nativa do runtime Tauri (`viewer/src-tauri/`).

---

## 2. Responsabilidades e Fronteiras

### O que ESTE módulo faz
- **Roteamento e Guardas de Portal (`App.tsx`, `ProtectedRoute.tsx`):** segrega rotas e layout por papel canônico, impedindo montagem no DOM de componentes administrativos ou de monitoramento para papéis sem permissão.
- **Portal do Provedor (`PLATFORM_PROVIDER`):** gerencia Empresas Contratantes (`tenants`), limites (`max_devices`), saúde da plataforma, verificação criptográfica de integridade e fluxo explícito de solicitação de *break-glass* (substituindo o botão "Acessar" silencioso).
- **Portal da Gerência da Empresa (`COMPANY_ADMIN` e `CORPORATE_AUDITOR`):**
  - Gestão de usuários internos (distinguindo `COMPANY_ADMIN`, `CORPORATE_AUDITOR`, `INTERNAL_IT_SUPPORT` e `SUPPORT_AGENT`), Empresas-Clientes e Carteiras;
  - Painel **"Monitoramento Corporativo (Somente Empresa para Funcionários)"** + `AuditView` + aprovação de *break-glass* do provedor;
  - Gestão de dispositivos `CORPORATE_MANAGED` e `CLIENT_ON_DEMAND` + download de instaladores por perfil.
- **Portal de TI Interna (`INTERNAL_IT_SUPPORT`):** visualiza exclusivamente dispositivos `CORPORATE_MANAGED` e fila de chamados internos; **sem** aba de auditoria ou monitoramento corporativo e **sem** acesso a `CLIENT_ON_DEMAND` externos.
- **Portal de Atendimento (`SUPPORT_AGENT`):** visualiza **exclusivamente** terminais `CLIENT_ON_DEMAND` das empresas-clientes da sua carteira (incluindo status `ONLINE`/`OFFLINE`/`BUSY`), fila de chamados da carteira e fluxo de conexão sob demanda (Fluxo 1); **sem** abas de auditoria, monitoramento corporativo, administração ou terminais corporativos.
- **Viewer WebRTC & Ferramentas de Sessão:** evolui `RemoteSession.tsx`, `ConnectionModal.tsx`, `FileTransferModal.tsx` e `viewer/src/services/` (`signaling.ts`, `webrtc.ts`, `api.ts`) para refletir consentimento pré-sessão, chunking de 64 KB em `velodesk-control` e feedback de privacidade.
- **Evoluções Tauri (`viewer/src-tauri/`):** expande comandos nativos além de `get_system_info` (`commands.rs`) para suportar janela nativa dedicada do Viewer, captura de atalhos do sistema em tela cheia, política CSP explícita (`tauri.conf.json`) e cache seguro de sessão/preferências.

### O que este módulo NÃO faz
- **Não** confia na UI como barreira primária de segurança (toda restrição exibida na UI espelha bloqueios obrigatórios do backend Go nos Módulos 1, 4 e 5).
- **Não** gera binários Windows `.exe` nem injeta PE Overlay diretamente no navegador (consome os endpoints de distribuição do [Módulo 7](./07-infraestrutura-deploy-observabilidade.md)).
- **Não** implementa captura de tela local do cliente atendido (responsabilidade do `velodesk-agent` nos Módulos 3 e 5).

---

## 3. Entidades, Estados e Contratos de Interface/Dados

### 3.1 Segregação de Portais e Rotas (`viewer/src/App.tsx`)

| Rota / Portal | Papéis Permitidos | Componentes Principais | Restrições Explícitas |
| :--- | :--- | :--- | :--- |
| `/admin` (Portal do Provedor) | `PLATFORM_PROVIDER` (`SUPERADMIN` / `SUPER_ADMIN`) | `SuperAdminDashboard` (refatorado), gestão de Tenants, Saúde Global, *Break-Glass* Request/Audit | **Proibido** `api.setTenant(t); navigate('/dashboard')` silencioso (`SuperAdminDashboard.tsx:444`). Acesso a um tenant exige `break_glass_grant_id` ativo aprovado pelo `COMPANY_ADMIN` com banner de aviso permanente durante a sessão auditada. |
| `/company` ou `/dashboard` (Portal Gerencial) | `COMPANY_ADMIN`, `CORPORATE_AUDITOR` | `DevicesView` (Corporativos + Clientes), `ClientCompaniesView`, `PortfolioAssignmentsView`, `HelpdeskView`, `MonitoringView` ("Somente Empresa para Funcionários"), `AuditView`, `CompanySettingsView` | `CORPORATE_AUDITOR` atua estritamente em modo somente leitura (botões de conexão remota, criação e alteração de políticas ocultos/desabilitados). |
| `/it-support` (Portal TI Interna) | `INTERNAL_IT_SUPPORT` | `CorporateDevicesView` (somente `CORPORATE_MANAGED`), `HelpdeskView` (interno) | **Não** monta `AuditView`, `MonitoringView` nem `ClientCompaniesView`. |
| `/support` (Portal de Atendimento) | `SUPPORT_AGENT` (`TECHNICIAN` / legados) | `PortfolioDevicesView` (somente `CLIENT_ON_DEMAND` da carteira), `HelpdeskView` (da carteira), `ConnectionModal` (Fluxo 1) | **Não** monta `AuditView`, `MonitoringView`, `CorporateDevicesView` nem `DeviceActionModals` de criação livre de dispositivos sem permissão. |
| `/viewer` (Sessão Remota) | `SUPPORT_AGENT`, `INTERNAL_IT_SUPPORT`, `COMPANY_ADMIN` | `RemoteSession`, `InSessionChat`, `FileTransferModal` | Acesso direto sujeito à mesma máquina de consentimento pré-sessão (Fluxo 1 ou Fluxo 2). |

### 3.2 Remoção de `AuditView` para Perfis Não Autorizados (`OfficeDashboard.tsx` & `TenantNavbar.tsx`)

No estado atual:
- `TenantNavbar.tsx:89-100` renderiza o botão `Auditoria Forense` incondicionalmente para qualquer usuário logado.
- `OfficeDashboard.tsx:424` renderiza `{activeTab === 'audit' && <AuditView />}` sem checar `user.role`.

Na especificação alvo:
1. `TenantNavbar.tsx` recebe matriz de capacidades derivada do papel autenticado (`canViewAudit`, `canViewMonitoring`, `canManagePortfolios`, `canManageDevices`), **nunca** renderizando as abas `audit` e `monitoring` para `SUPPORT_AGENT` ou `INTERNAL_IT_SUPPORT`.
2. `OfficeDashboard.tsx` é decomposto ou protegido por guarda de aba: se `activeTab` inválida for solicitada por `SUPPORT_AGENT` ou `INTERNAL_IT_SUPPORT`, a renderização bloqueia o componente e redireciona para a aba permitida padrão.
3. No menu de criação de usuários (`SuperAdminDashboard.tsx:1010-1020` e portal de usuários do tenant), os papéis exibidos passam a distinguir explicitamente `COMPANY_ADMIN`, `CORPORATE_AUDITOR`, `INTERNAL_IT_SUPPORT`, `SUPPORT_AGENT` e `PLATFORM_PROVIDER`.

### 3.3 Gestão de Empresas-Clientes e Carteiras (`ClientAccounts` & `Portfolios`)

O Portal Gerencial (`COMPANY_ADMIN`) adiciona duas visões integradas às APIs do [Módulo 1](./01-identidade-tenancy-carteira.md):
- **Empresas-Clientes (`ClientCompaniesView`):** CRUD de contas atendidas (`name`, `document_number`, `slug`, `default_consent_policy`: `CODE_ONLY` / `SWITCH_ONLY` / `SWITCH_AND_CODE`, contagem de dispositivos `CLIENT_ON_DEMAND`).
- **Carteiras de Atendimento (`PortfolioAssignmentsView`):** associação visual N:N entre operadores `SUPPORT_AGENT` e `ClientAccount`s, com filtro rápido para auditar quais técnicos visualizam cada empresa-cliente.
- **Visão do `SUPPORT_AGENT` em `DevicesView.tsx`:** exibe coluna/agrupador **Empresa-Cliente**, filtro por Empresa-Cliente da própria carteira e status em tempo real (`ONLINE`, `OFFLINE`, `BUSY`) atualizado via `/ws/hub` filtrado.

### 3.4 UX do Fluxo 1 em `ConnectionModal.tsx` e `DevicesView.tsx`

No estado atual, `ConnectionModal.tsx:148-159` trata apenas uma *"Senha de Acesso (Opcional)"* e `DevicesView.tsx:180` chama `onConnect(row.original.agent_id)` diretamente sem código temporário nem indicação do switch local. Na especificação alvo:
1. **Coluna e Badge de Estado de Consentimento (`DevicesView.tsx`):**
   - Para dispositivos `CLIENT_ON_DEMAND`, exibe a política configurada (`CODE_ONLY`, `SWITCH_ONLY`, `SWITCH_AND_CODE`) e o estado reportado do switch local quando disponível (`BLOQUEADO / OFF` ou `PERMITIDO / ON`).
   - Se o switch estiver `OFF` em políticas `SWITCH_ONLY` ou `SWITCH_AND_CODE`, a UI informa claramente ao técnico que o cliente precisa ativar a permissão local antes da conexão.
2. **Fluxo Interativo em `ConnectionModal.tsx`:**
   - Substitui o campo genérico "Senha de Acesso (Opcional)" por campo explícito **"Código Temporário do Cliente (6–8 dígitos)"** (obrigatório quando a política exigir código) + identificador do terminal `CLIENT_ON_DEMAND`.
   - Exibe estado intermediário **"Aguardando autorização explícita no PC do cliente..."** (timeout visual de 30s durante `PENDING_CONSENT`).
   - Trata de forma clara os códigos de retorno estruturados de `connect_error` ([Módulo 4](./04-sinalizacao-webrtc-sessoes.md)):
     - `switch_off` $\rightarrow$ instrução para solicitar ao cliente ativar o Switch de Permissão no Tray;
     - `invalid_code` $\rightarrow$ aviso de código inválido/expirado;
     - `cooldown_active` $\rightarrow$ contagem regressiva bloqueada durante o cooldown anti-força bruta;
     - `consent_timeout` / `user_rejected` $\rightarrow$ retorno limpo sem travar a interface.

### 3.5 Painel Exclusivo "Monitoramento Corporativo (Somente Empresa para Funcionários)"

Acessível **exclusivamente** a `COMPANY_ADMIN` e `CORPORATE_AUDITOR` (e ao `PLATFORM_PROVIDER` apenas com *break-glass* ativo):
- **Visão de Estações Corporativas (`CORPORATE_MANAGED`):** lista máquinas internas vinculadas aos colaboradores, status da transparência no Tray e versão da `CorporatePolicy` aplicada.
- **Linha do Tempo de Atividade Corporativa (`corporate_activity_events`):**
  - Filtros por colaborador/estação, janela de data/hora, categoria (`PROCESS_START`/`EXIT`, `APP_FOCUS_CHANGED`, `WTS_LOCK`/`UNLOCK`/`LOGON`, `TELEMETRY_GAP`).
  - Exibição explícita de selo `[MASKED_SENSITIVE_CONTEXT]` nos eventos protegidos pelo `PrivacyMaskingController`, reforçando visualmente a ausência de captura de senhas/keystrokes.
- **Política & Retenção LGPD:** formulário (exclusivo `COMPANY_ADMIN`) para configurar *deny-list* de processos/janelas, prazo de retenção (`retention_days`), exportação controlada e inspeção do último `audit_checkpoints` + `VerifyChain`.

### 3.6 Fluxo Real de Download do Instalador (`DeviceActionModals.tsx`)

Hoje `DeviceActionModals.tsx:60` e `107` referenciam endpoints inexistentes (`/download/velodesk-agent-setup.exe?tenant=...` e `install.ps1`). Na evolução alvo:
1. O modal exige seleção explícita do **Perfil de Terminal**:
   - **Terminal de Cliente Final (`CLIENT_ON_DEMAND`):** disponível apenas para `COMPANY_ADMIN`, obrigando selecionar a **Empresa-Cliente** (`client_company_id`), a **Política de Consentimento Local** (`CODE_ONLY`, `SWITCH_ONLY`, `SWITCH_AND_CODE`) e o **Formato de Distribuição**:
     - **Instalador Completo (assinado com `uiAccess="true"` para UAC):** instala serviço `Session 0` e suporta elevação/telas UAC (`Winlogon`).
     - **Executável Portátil (desktop `Default` sem UAC):** execução imediata pelo cliente para suporte pontual sem privilégios administrativos.
   - **Terminal Corporativo Interno (`CORPORATE_MANAGED`):** disponível para `COMPANY_ADMIN` (e `INTERNAL_IT_SUPPORT` estritamente quando a política corporativa permitir — `INTERNAL_IT_SUPPORT` **nunca** pode gerar nem baixar instaladores `CLIENT_ON_DEMAND`), vinculando ao perfil gerenciado e token de enrollment controlado.
2. Dispara requisição autenticada ao serviço de geração/distribuição ([Módulo 7](./07-infraestrutura-deploy-observabilidade.md)) — `POST /api/v1/installers/generate` $\rightarrow$ download autenticado com hash SHA-256 exibido na UI para conferência.

### 3.7 Evoluções Tauri (`viewer/src-tauri/`)

Atualmente `viewer/src-tauri/src/lib.rs` e `commands.rs` expõem apenas `get_system_info`, e `tauri.conf.json:25` define `"csp": null`. As evoluções previstas são:
- **CSP Estrita (`tauri.conf.json`):** substituir `"csp": null` por política explícita restringindo `connect-src` ao servidor WSS/HTTPS configurado e `media-src` ao stream WebRTC.
- **Comandos IPC Nativos (`commands.rs`):**
  - `open_remote_session_window`: abre janela dedicada sem barra de endereço com captura de atalhos em modo tela cheia (evitando que `Alt+Tab` ou `Win+D` capturem apenas o navegador);
  - `set_fullscreen_keyboard_grab`: captura controlada de combinações de teclado durante foco no `VideoPlayer`;
  - `check_local_clipboard_permission` / `secure_token_store`: integração opcional com cofre de credenciais do SO para operadores desktop.

---

## 4. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Defesa em Profundidade (UI + API):** ocultar abas/rotas no React é medida de UX e minimização de exposição; toda chamada `api.ts` atingirá endpoints protegidos por RBAC estrito e RLS no backend Go.
2. **Zero Impersonation Silencioso:** remoção definitiva da troca direta de tenant em `SuperAdminDashboard.tsx:444`; qualquer acesso administrativo excepcional exibe faixa persistente *"Sessão Break-Glass Auditada — Expira em MM:SS"* e é gravado na cadeia forense do tenant.
3. **Prevenção de Vazamento em Storage Local:** remoção de dados operacionais sensíveis de `localStorage` ao encerrar sessão (`api.logout()`), mantendo isolamento limpo entre sessões e sem armazenar códigos temporários de clientes em histórico (`velodesk_recent_ids` armazena apenas IDs de carteira permitidos ou é desativado em terminais compartilhados).
4. **Transparência na Sessão Remota e Transferência de Arquivos:** `RemoteSession.tsx` e `FileTransferModal.tsx` exibem o estado da verificação SHA-256 + resultado AMSI retornado pelo agente (`Clean` vs. `Blocked by AMSI`), não permitindo reenvio silencioso de payload rejeitado.

---

## 5. Dependências no DAG (Estritamente Acíclicas)

```text
M1 ──► M2 ──► M3 ──► M4 ──► M5 ──► M6 (Portais Segregados & Viewer Web/Tauri) ──► M7 (Infra & Deploy)
```

- **Entradas consumidas:** matriz RBAC, Empresas-Clientes e Carteiras (M1), perfis de dispositivo e enrollment (M2), estados do `AuthorizationGate` e Fluxo 1/2 (M3), contratos WebSocket/WebRTC e chunking `velodesk-control` (M4), endpoints e modelos de monitoramento corporativo/auditoria LGPD (M5).
- **Saída fornecida a M7:** artefatos estáticos compilados (`viewer/dist` sincronizado via `scripts/copy-dist.js` para `dist/` e `server/web/`) e binário desktop empacotado do `velodesk-viewer`.

---

## 6. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que já adere | Lacunas / Pontos de Evolução Identificados |
| :--- | :--- | :--- |
| `viewer/src/App.tsx` & `components/auth/ProtectedRoute.tsx` | Roteamento protegido com validação via `api.getMe()` separando `/admin` (`SUPERADMIN`) de `/dashboard` e `/viewer`. | Não há portais distintos para `COMPANY_ADMIN`, `CORPORATE_AUDITOR`, `INTERNAL_IT_SUPPORT` e `SUPPORT_AGENT`; todos não-superadmins caem indistintamente no mesmo `OfficeDashboard`. |
| `viewer/src/components/admin/SuperAdminDashboard.tsx:443-452` & `:1010-1020` | CRUD de tenants com limites e listagem de usuários globais. | Linha 444 (`api.setTenant(t); navigate('/dashboard')`) realiza *impersonation* silencioso sem consentimento do tenant nem trilha de auditoria. Linhas 1016–1020 só oferecem `TECHNICIAN`, `ADMIN` e `SUPERADMIN`, omitindo `CORPORATE_AUDITOR` e `INTERNAL_IT_SUPPORT`. |
| `viewer/src/components/dashboard/OfficeDashboard.tsx` & `TenantNavbar.tsx` | Layout modular com abas `devices`, `helpdesk`, `audit`, `direct` e suporte a tema white-label (`primary_color`). | `TenantNavbar.tsx:89-100` e `OfficeDashboard.tsx:424` expõem `AuditView` para **qualquer** usuário autenticado (incluindo `TECHNICIAN`), violando R2/R4. Não existe `MonitoringView` nem gestão de carteiras/empresas-clientes. |
| `viewer/src/components/dashboard/DevicesView.tsx` & `ConnectionModal.tsx` | Tabela TanStack com busca, filtros por grupo/tag, status `ONLINE`/`OFFLINE` e modal de conexão direta. | `DevicesView` não distingue `CLIENT_ON_DEMAND` de `CORPORATE_MANAGED`, não mostra Empresa-Cliente nem estado do switch local; `ConnectionModal` pede "Senha de Acesso (Opcional)" em vez de código temporário local do Fluxo 1 e não trata estados `PENDING_CONSENT` / `cooldown_active` / `switch_off`. |
| `viewer/src/components/dashboard/DeviceActionModals.tsx:60,107` | UI pronta de onboarding de máquina com download e comando PowerShell. | Referencia `/download/velodesk-agent-setup.exe?tenant=${tenantSlug}` e `install.ps1` inexistentes no `server/`, sem seleção de `terminal_profile` nem de `client_company_id`. |
| `viewer/src/services/api.ts`, `signaling.ts`, `webrtc.ts` | Cliente tipado para API REST, sinalização WebSocket e WebRTC com `velodesk-input`/`velodesk-control`. | `api.ts` não possui métodos para `client_companies`, `portfolios`, `monitoring/*`, `break-glass` nem geração de instalador; `webrtc.ts:160` apenas loga mensagens de `velodesk-control`; `OfficeDashboard.tsx:286-304` envia apenas `file_start` sem chunking binário de 64 KB. |
| `viewer/src-tauri/src/lib.rs`, `commands.rs`, `tauri.conf.json` | Shell desktop Tauri v2 funcional apontando para `../dist`. | Expõe apenas `get_system_info` e possui `"csp": null` em `tauri.conf.json:25`. |

---

## 7. Critérios de Aceitação e Checklist de Validação

### Critérios de Aceitação do Módulo 6
1. **Zero Exposição de Auditoria/Monitoramento para Atendimento:** Ao logar como `SUPPORT_AGENT` ou `INTERNAL_IT_SUPPORT`, os componentes `AuditView` e `MonitoringView` não são renderizados nem acessíveis por rota direta.
2. **Isolamento por Carteira na UI:** `SUPPORT_AGENT` visualiza apenas máquinas `CLIENT_ON_DEMAND` e chamados das empresas-clientes de sua carteira, com status em tempo real coerente.
3. **Fim do Impersonation Silencioso:** Botão direto de acesso silencioso em `SuperAdminDashboard.tsx` removido e substituído por fluxo explícito de *break-glass* autorizado pelo tenant.
4. **Fluxo 1 Completo na UX:** `ConnectionModal` e `DevicesView` suportam código temporário rotativo local, exibição de estado do switch local, espera pré-consentimento e tratamento de `switch_off`/`invalid_code`/`cooldown_active`.
5. **Painel "Somente Empresa para Funcionários":** `COMPANY_ADMIN` e `CORPORATE_AUDITOR` visualizam eventos corporativos (`PROCESS_START`, `APP_FOCUS_CHANGED` com selo `[MASKED_SENSITIVE_CONTEXT]`, WTS e `TELEMETRY_GAP`) exclusivamente de estações `CORPORATE_MANAGED`.

### Checklist de Validação (`.agents/rules/velodesk-standards.md`)
- **Frontend (`viewer/`):**
  - `npm test` (Vitest — incluir testes de guarda de rota/portal por papel, bloqueio de montagem de `AuditView`/`MonitoringView` para `SUPPORT_AGENT` e `INTERNAL_IT_SUPPORT`, parsing de estados pré-consentimento e protocolo de input)
  - `npm run build` (TypeScript + Vite sem erros nem warnings bloqueantes)
- **Desktop Tauri (`viewer/src-tauri/`):**
  - `cargo check`, `cargo fmt --check`, `cargo clippy --all-targets --all-features -- -D warnings`, `cargo test`
- **Versionamento:** Tag Git alvo `v2.5.0-phase5`.
