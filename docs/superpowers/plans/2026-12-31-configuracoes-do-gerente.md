# Página de Configurações do gerente Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Dar ao gerente uma página para cuidar de empresas-clientes, equipe e liberação do master, com bloqueio e troca de senha que valem na hora.

**Architecture:** Uma função só, `signaling.Hub.AuthenticateUser`, valida o login lendo o usuário do banco; o REST e o `/ws` passam por ela. As rotas de equipe gravam primeiro e depois chamam `Hub.CutUser`. O painel ganha a aba `settings`, com três seções, e a tela de troca de senha. Toda mudança de acesso passa por um método só da `Store`, `ChangeUserAccess`, que trava as linhas envolvidas.

**Tech Stack:** Go 1.26 (net/http, gorilla/websocket, golang-jwt v5), Postgres com RLS, React 18 + Tailwind + Vitest.

**Spec:** `docs/superpowers/specs/2026-12-31-configuracoes-do-gerente-design.md`

## Global Constraints

- Textos de tela e mensagens de erro em português do Brasil, com acentos.
- Senha provisória: 72 horas. Senha nova: mínimo de 15 caracteres, contados em runas.
- Nenhuma dependência nova. Nada de `.env`, IP da VPS ou domínio no repositório.
- Toda mudança de equipe, empresa ou senha vai para a auditoria do tenant.
- Coluna nova entra em `schema.sql` como `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`, e nas duas implementações de `Store`.
- Commits locais na ramificação `configuracoes-do-gerente`; nenhum push.

## Review Focus

1. Pedido de acesso em voo enquanto o bloqueio é gravado, e dois gerentes se bloqueando ao mesmo tempo (Tasks 2 e 4).
2. Sessão com senha provisória usada direto na API ou no `/ws`, sem passar pela tela (Task 3).
3. Master com liberação ativa tentando criar, promover ou redefinir alguém da equipe (Task 4).
4. Empresa suspensa com computador já conectado, que reconecta: o botão não pode voltar (Task 6).
5. Banco com e-mails repetidos entre empresas no momento da migração: conferir antes do deploy (Task 5).

---

### Task 1: Remover o canal sem uso

**Files:**
- Delete: `server/internal/hub/`, `server/internal/auth/ticket_token.go`, `server/internal/auth/ticket_token_test.go`
- Modify: `server/internal/api/{router,tickets,portfolio,middleware}.go`, `server/cmd/server/main.go`, `README.md`
- Test: `server/internal/api/{api_test,rbac_m1_test}.go`, `server/internal/handler/websocket_test.go`

**Interfaces:**
- Produces: `SetupRouter(mux, store, cfg, auditMgr, sigHub)`; `NewPortfolioHandler(store, auditMgr)`; `NewTicketHandler(store, auditMgr)`.

- [ ] **Step 1:** Em `rbac_m1_test.go`, trocar o critério 6 por `/ws/hub` com o token do gerente esperando 404, e afirmar que a criação de chamado não devolve `ticket_token` e que `GET /tickets/{id}` sem login responde 401 mesmo com `X-Ticket-Token`.
- [ ] **Step 2:** Run: `go test ./internal/api/ -run RBAC`. Expected: FAIL nos dois pontos novos.
- [ ] **Step 3:** Remover a rota, o pacote `hub`, o `ticket_token` e `OptionalAuthMiddleware`. `/api/v1/tickets/` passa por `tenantMiddleware(authMiddleware(operationalRoles(bgSupport(...))))`.
- [ ] **Step 4:** Run: `go vet ./... ; go test ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `refactor(server)!: remover /ws/hub e ticket_token, sem uso`.

### Task 2: Login conferido no banco e corte imediato

**Files:**
- Create: `server/internal/signaling/user.go`, `server/internal/signaling/user_test.go`
- Modify: `auth/jwt.go`, `database/{schema.sql,models,store,postgres,postgres_m1,memory,memory_m1}.go`, `api/{middleware,router,auth}.go`, `handler/websocket.go`, `signaling/{hub,session,client}.go`
- Test: os testes que emitem token para usuário inexistente passam a criar o usuário.

**Interfaces:**
- Produces:
  - `database.User.TokenVersion int`, `database.User.ProvisionalUntil *time.Time` (JSON `provisional_until,omitempty`).
  - `auth.JWTClaims.Version int` (`json:"ver"`), `auth.JWTClaims.MustChangePassword bool` (`json:"-"`); `auth.GenerateToken(secret string, user auth.TokenUser, ttl)` não muda de forma: ganha `version int` antes de `ttl`.
  - `func (h *Hub) AuthenticateUser(ctx context.Context, token string) (*auth.JWTClaims, error)`; erro `auth.ErrInvalidToken` para login inválido, qualquer outro erro é falha do servidor.
  - `func (h *Hub) CutUser(userID uuid.UUID)`: sob `h.mu`, tira o viewer e as sessões dele dos mapas; depois avisa os dois lados com `disconnect` e motivo `access_revoked` e fecha o registro com `ended_by: access_revoked`.
  - `api.AuthMiddleware(authenticate func(context.Context, string) (*auth.JWTClaims, error))`.
  - `Store.ChangeUserAccess(ctx, database.AccessChange) error`, no lugar de `UpdateUserStatus`. `AccessChange{TenantID, TargetID, ActorID uuid.UUID; ActorVersion int; Status, Role, PasswordHash string; ProvisionalUntil *time.Time}`: campo vazio não muda; sempre sobe `token_version`; com `ActorID`, trava autor e alvo com `FOR UPDATE` em ordem de id e exige o autor ativo, na versão informada e, se não for o próprio alvo, gerente (senão `ErrStaleActor`); papel diferente de `SUPPORT_AGENT` revoga os vínculos na mesma transação; `TenantID` nulo só alcança o master.
  - `CreateUser` grava `provisional_until`.

- [ ] **Step 1:** Testes em `user_test.go`: `TestAuthenticateUserFollowsTheDatabase` (bloqueado, versão antiga, empresa bloqueada, usuário inexistente e provisória vencida dão `ErrInvalidToken`; papel e nome vêm da linha, não do token; falha do banco não é `ErrInvalidToken`) e `TestCutUserEndsTheRunningSession` (sessão aprovada: o terminal recebe `disconnect`, a auditoria grava `ended_by: access_revoked`, a sessão some, e um novo `connect_request` da mesma conexão é recusado).
- [ ] **Step 2:** Run: `go test ./internal/signaling/ -run 'AuthenticateUser|CutUser'`. Expected: FAIL.
- [ ] **Step 3:** Implementar. Em `handleConnectRequest`, registrar o viewer sob o lock **antes** de reler o usuário, e só criar a sessão se `h.viewers[c.ID] == c`, no mesmo lock: ou a leitura já vê o bloqueio, ou `CutUser` já tirou a conexão. Revogar a liberação `SUPPORT_DIAGNOSTICS` chama `CutUser` do master. `AuthMiddleware` responde 503 quando o erro não é `ErrInvalidToken`.
- [ ] **Step 4:** Run: `go vet ./... ; go test ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat(server)!: conferir o login no banco e cortar o acesso na hora`.

### Task 3: Senha provisória e troca de senha

**Files:**
- Create: `server/internal/api/password.go`, `server/internal/api/password_test.go`
- Modify: `api/{auth,middleware,router}.go`, `handler/websocket.go`, `audit/events.go`, `database/*`

**Interfaces:**
- Consumes: `User.ProvisionalUntil`, `JWTClaims.MustChangePassword`, `Hub.CutUser`.
- Produces:
  - `func newProvisionalPassword() (password, hash string, until time.Time, err error)`: 16 letras de `crypto/rand.Text()` em blocos de 4 com hífen, que fazem parte da senha.
  - `POST /api/v1/auth/password` `{current_password,new_password}` → `{token}`.
  - `must_change_password` em `user`, no login e em `/auth/me`.
  - Eventos `USER_PASSWORD_CHANGED`, `USER_PASSWORD_RESET`.

- [ ] **Step 1:** `password_test.go`: com a provisória, `/auth/me` responde 200 com `must_change_password: true` e `/devices` responde 403; troca recusa senha atual errada (400), nova com 14 caracteres (400) e nova igual à atual (400); aceita 15 letras acentuadas; depois da troca o token antigo dá 401 e o devolvido funciona em `/devices`; provisória vencida não entra e a mensagem é "Senha provisória vencida. Peça outra a um gerente ou ao suporte da plataforma."; dez senhas atuais erradas dão 429 na troca, sem travar o login do endereço; redefinição gravada durante a troca vence (409).
- [ ] **Step 2:** Run: `go test ./internal/api/ -run Password`. Expected: FAIL.
- [ ] **Step 3:** Implementar. O bloqueio da provisória fica em `AuthMiddleware` (403, `code: "password_change_required"`) com exceção de `/api/v1/auth/me` e `/api/v1/auth/password`; o `/ws` recusa. A troca usa o limitador do login com o id do usuário como chave, e chama `CutUser`.
- [ ] **Step 4:** Run: `go vet ./... ; go test ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat(server): senha provisória e troca da própria senha`.

### Task 4: Equipe

**Files:**
- Create: `server/internal/api/team.go`, `server/internal/api/team_test.go`
- Modify: `server/internal/api/tenants.go` (sai `HandleTenantUsers`), `router.go`, `database/*`, `audit/events.go`

**Interfaces:**
- Consumes: `newProvisionalPassword`, `Store.ChangeUserAccess`, `Hub.CutUser`.
- Produces:
  - Os eventos de equipe levam `actor_user_id`, `actor_name`, `user_id`, `user_name`.
  - `POST` e `DELETE /api/v1/portfolios` só para o gerente.
  - `/api/v1/tenants/users`: `GET` lista; `POST {name,email,role}` → 201 com `provisional_password`; `PUT {user_id,status}` ou `{user_id,role}` → 200; `PUT {user_id,reset_password:true}` → 200 com `provisional_password`.
  - Evento `USER_UNBLOCKED`.

- [ ] **Step 1:** `team_test.go`: gerente cria e o novo entra com a provisória; master com liberação lista (200) e não escreve (403); ninguém altera a si mesmo (403); bloquear invalida o token do técnico no pedido seguinte; desbloquear não revive o token antigo; trocar técnico para auditor apaga a carteira; usuário de outra empresa dá 404; papel de master dá 403; criar, bloquear, desbloquear, papel e senha aparecem na auditoria com os nomes e sem a senha; auditoria fora do ar dá 503 e nada muda, menos o bloqueio, que acontece e avisa; master com liberação recebe 403 ao vincular técnico; `GET /portfolios` só traz vínculos ativos. Em `database`, `TestMutualBlockKeepsOneManager` com chamadas paralelas.
- [ ] **Step 2:** Run: `go test ./internal/api/ -run Team`. Expected: FAIL.
- [ ] **Step 3:** Implementar.
- [ ] **Step 4:** Run: `go vet ./... ; go test ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `feat(server): o gerente cuida da própria equipe`.

### Task 5: Limites do master, e-mail único e comando de recuperação

**Files:**
- Modify: `api/admin.go`, `api/router.go`, `cmd/server/main.go`, `database/{schema.sql,postgres,memory}.go`
- Test: `server/internal/api/admin_test.go` (novo), `server/cmd/server/main_test.go` (novo), `database/postgres_test.go`

**Interfaces:**
- Produces:
  - `POST /api/v1/admin/users` `{tenant_id,name,email,role}` → `provisional_password`; só `PLATFORM_PROVIDER`, ou `COMPANY_ADMIN` em empresa sem gerente ativo que já tenha feito o primeiro acesso (senão 409).
  - `PUT /api/v1/admin/users` `{user_id}` → `provisional_password`; só gerente ativo, em empresa sem outro gerente ativo que já tenha feito o primeiro acesso (senão 409); auditoria antes.
  - `POST /api/v1/admin/tenants` com `admin_email` → `admin_password` provisória na resposta; e-mail já usado dá 400 sem criar a empresa.
  - `func resetMasterPassword(ctx, store database.Store, email string) (string, error)`; comando `velodesk-server reset-master-password <e-mail>`.
  - Índice `idx_users_email_unique ON users (LOWER(email))`, no lugar dos três atuais.

- [ ] **Step 1:** Testes dos quatro contratos acima, de login com e-mail em maiúsculas nos dois caminhos, e, no Postgres, de e-mail repetido entre empresas recusado.
- [ ] **Step 2:** Run: `go test ./internal/api/ ./cmd/server/ -run 'Admin|Master'`. Expected: FAIL.
- [ ] **Step 3:** Implementar.
- [ ] **Step 4:** Run: `go vet ./... ; go test ./...` e a suíte `TestPostgres` num Postgres real. Expected: PASS.
- [ ] **Step 5:** Commit `feat(server)!: limitar o que o master cria e recuperar acessos`.

### Task 6: Suspender de verdade

**Files:**
- Modify: `signaling/{hub,support}.go`, `api/{portfolio,enrollment,tickets,router}.go`
- Test: `signaling/hub_test.go`, `api/support_test.go`, `api/enrollment_test.go`

**Interfaces:**
- Produces: `func (h *Hub) PushSupportPolicy(ctx, tenantID, companyID uuid.UUID)`: reenvia a cada terminal conectado da empresa o valor de `supportEnabled`.

- [ ] **Step 1:** Testes: com a empresa suspensa, técnico vinculado e gerente recebem "O atendimento a esta empresa está suspenso. Fale com o gerente.", e técnico sem vínculo recebe a resposta genérica; a sessão em andamento continua; o botão some do terminal conectado e continua sem aparecer ao reconectar; religar o botão com a empresa suspensa não o mostra; reativar devolve a escolha anterior; link novo e chamado novo dão 409; status fora de `ACTIVE`/`SUSPENDED` dá 400; nome repetido dá 409 e nome em branco dá 400.
- [ ] **Step 2:** Run: `go test ./internal/signaling/ ./internal/api/ -run Suspend`. Expected: FAIL.
- [ ] **Step 3:** Implementar. A conferência fica em `handleConnectRequest`, depois de `deviceForUser`, para não afetar o atendimento em andamento.
- [ ] **Step 4:** Run: `go vet ./... ; go test ./...`. Expected: PASS.
- [ ] **Step 5:** Commit `fix(server): suspender uma empresa passa a impedir novos atendimentos`.

### Task 7: Painel: sessão encerrada e senha

**Files:**
- Create: `viewer/src/components/auth/ChangePassword.tsx`, `viewer/src/components/ProvisionalPassword.tsx`, `viewer/src/test/session.test.ts`
- Modify: `viewer/src/services/api.ts`, `components/auth/{ProtectedRoute,LoginPage}.tsx`, `components/dashboard/{TenantNavbar,OfficeDashboard}.tsx`, `components/admin/SuperAdminDashboard.tsx`, `utils/roles.ts`

**Interfaces:**
- Produces:
  - `api.onSessionEnd: (() => void) | null`, chamado num 401 com token guardado, exceto em `/auth/login`.
  - `api.changePassword(current, next)`; `UserInfo.must_change_password?: boolean`.
  - `<ChangePassword forced? onDone onClose?>`; `<ProvisionalPassword name password onClose>`.
  - `roleLabel(role): string` em `utils/roles.ts`: Gerente, Técnico, TI interna, Auditor, Master.

- [ ] **Step 1:** `session.test.ts`: 401 em `/devices` limpa o token e chama `onSessionEnd` uma vez; 401 de um token que já foi trocado não limpa o novo; 401 no login não chama; 503 e falha de rede não limpam o token; `roleLabel` dos cinco papéis.
- [ ] **Step 2:** Run: `npx vitest run src/test/session.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Implementar. `ProtectedRoute` mostra `ChangePassword forced` no lugar da página. O nome no menu abre a troca. O Painel Master perde os campos de senha e ganha "Redefinir senha" do gerente. `ProtectedRoute` e `OfficeDashboard` só saem no 401; nos outros erros, "Tentar de novo". O login explica o fim da sessão e o que fazer sem a senha. A senha provisória aparece num `<dialog>` que fecha só pelo botão, com "Copiar mensagem" (endereço, e-mail, senha e validade).
- [ ] **Step 4:** Run: `npx tsc --noEmit ; npx vitest run`. Expected: PASS.
- [ ] **Step 5:** Commit `feat(viewer): trocar a senha e avisar quando a sessão termina`.

### Task 8: Painel: Configurações

**Files:**
- Create: `viewer/src/components/settings/{SettingsView,CompaniesSection,TeamSection,GrantSection}.tsx`, `viewer/src/utils/settings.ts`, `viewer/src/test/settings.test.ts`
- Delete: `viewer/src/components/dashboard/{SupportButtonModal,GrantModal}.tsx`
- Modify: `TenantNavbar.tsx`, `OfficeDashboard.tsx`, `HelpdeskView.tsx`, `DevicesView.tsx`, `EnrollmentModal.tsx`, `services/api.ts`

**Interfaces:**
- Consumes: as rotas das Tasks 4 e 6, `ProvisionalPassword`, `roleLabel`.
- Produces: `activeTechnicians(companyId, users, assignments): UserInfo[]` e `readyManagers(users): UserInfo[]` em `utils/settings.ts`.

- [ ] **Step 1:** `settings.test.ts`: técnico bloqueado não conta; quem deixou de ser técnico não conta; empresa sem ninguém devolve lista vazia; gerente com provisória pendente não conta em `readyManagers`.
- [ ] **Step 2:** Run: `npx vitest run src/test/settings.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Implementar. Três seções: "Empresas e computadores", "Equipe", "Suporte master" (só para o gerente). Aba visível para gerente e master. O master vê a equipe sem botões de escrita. Criado o técnico, abre a escolha das empresas dele. Um diálogo só confirma bloquear, trocar papel, redefinir senha e suspender. A lista trava por linha e diz "27 de 30" se "Marcar todas" falhar no meio. Menu rolável em 360 px. Aviso quando só um gerente já fez o primeiro acesso. Técnico sem empresa lê o texto próprio em Dispositivos.
- [ ] **Step 4:** Run: `npx tsc --noEmit ; npx vitest run`. Expected: PASS.
- [ ] **Step 5:** Commit `feat(viewer): página de Configurações do gerente`.

### Task 9: Conferir no sistema de verdade e registrar

**Files:**
- Modify: `docs/DECISOES.md`, `infra/README.md`, `dist/`, `server/web/`, `bin/velodesk-server-linux`

- [ ] **Step 1:** `npm run build` na raiz e o binário Linux. Expected: sem erro; `dist/` e `server/web/` com os mesmos nomes de arquivo.
- [ ] **Step 2:** Servidor e agente locais: criar técnico, primeiro acesso com troca de senha, marcar empresa, iniciar atendimento, bloquear durante ele, suspender, reativar, trocar papel, redefinir senha, liberar o master. Expected: cada passo com o efeito da spec, visto na tela e na auditoria.
- [ ] **Step 3:** Registrar as decisões 20 e 21 em `docs/DECISOES.md`, o comando de recuperação em `infra/README.md`, e o roteiro do deploy: conferir e-mails repetidos, backup, o que se perde ao voltar à versão anterior (bloqueios e provisórias) e um atendimento real com o segundo técnico.
- [ ] **Step 4:** Commit `docs: registrar a página de Configurações` e `build: atualizar os pacotes`.
