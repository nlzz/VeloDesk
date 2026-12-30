# Decisões de arquitetura

> Data: 2026-12-30. Em caso de conflito, este documento prevalece sobre `ARQUITETURA_VELODESK.md` e `modulos/`.

## 1. Ordem de entrega: fatias que funcionam, não camadas

O roteiro M1 → M7 só entregaria um atendimento utilizável no fim, porque a tela é o M6 e o deploy é o M7. A ordem passa a ser:

| Fatia | Pronta quando |
| :--- | :--- |
| **1. Atendimento sob demanda** | Um técnico atende um cliente real pela internet: cadastro do terminal, `wss://`, código e permissão local, vídeo, teclado e mouse, moldura, banner e botão de encerrar visíveis. |
| **2. Agente instalado** | A mesma sessão continua durante um prompt UAC e após reiniciar o PC. |
| **3. Terminal corporativo** | A TI interna atende conforme a política da empresa; `SUPPORT_AGENT` é recusado também no agente. |
| **4. Monitoramento LGPD** | A gerência consulta a atividade dos terminais corporativos, com aviso permanente ao funcionário e expurgo por prazo. |

Cada fatia leva junto a sua tela e o seu deploy.

## 2. O que muda na especificação

| # | Decisão | Substitui | Motivo |
| :--- | :--- | :--- | :--- |
| 1 | **Um executável assinado para todos.** O token de cadastro vai no nome do arquivo (`velodesk-<token>.exe`) ou em `--enroll <token>`. Perfil, empresa e marca vêm do servidor, a partir do token. | PE Overlay V2, SHA-256, Ed25519, rotação de chaves e serviço injetor (M2, M7) | Conteúdo acrescentado após a assinatura faz o Windows [tratar o arquivo como não assinado](https://learn.microsoft.com/troubleshoot/windows-server/shell-experience/0x800700c1-not-valid-win32-application-applocker-hash-rule). Além disso, `overlay.rs` lê logo após a última seção, onde um binário assinado guarda o certificado. |
| 2 | **O agente usa só o `/ws`**, com `Authorization: Bearer <device_id>.<segredo>`. O cadastro acontece na mesma conexão. O servidor guarda o SHA-256 do segredo de 256 bits. | `POST /devices/enroll`, `POST /devices/token`, JWT de dispositivo e renovação (M2) | Dispensa cliente HTTP no agente e renovação de token; revogar passa a ter efeito na conexão seguinte. |
| 3 | **O segredo do terminal é protegido por ACL** (`SYSTEM` e Administradores). | DPAPI com `CRYPTPROTECT_LOCAL_MACHINE` (M2, M5) | Com essa opção, [qualquer usuário da máquina decifra](https://learn.microsoft.com/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata). Quem protege é a ACL. |
| 4 | **Um processo `SYSTEM` na sessão do console** mantém `/ws`, autorização e WebRTC, e troca de desktop sem reiniciar. O serviço só o supervisiona. | WebRTC em `Session 0`, vídeo H.264 por Named Pipe e `uiAccess="true"` (M3, M7) | O DXGI [captura o desktop seguro como `SYSTEM`](https://learn.microsoft.com/windows/win32/api/dxgi1_2/nf-dxgi1_2-idxgioutput1-duplicateoutput); na troca de desktop basta recriar a captura. **Provar com um protótipo no início da fatia 2.** |
| 5 | **A fatia 1 implementa só `SWITCH_AND_CODE`**, que já é o padrão do banco e a política mais restritiva. Até as outras existirem, o agente aplica esta. | Três políticas de uma vez (M3) | `CODE_ONLY` e `SWITCH_ONLY` são relaxamentos; entram quando um cliente pedir. |
| 6 | **Sem assinatura extra em mensagens do próprio servidor.** | `server_challenge_sig`, `CorporatePolicy` assinada, `batch_hmac` (M3, M4, M5) | A assinatura viria do mesmo servidor, pelo mesmo TLS. A política em disco é protegida por ACL. |
| 7 | **`audit_events` não é expurgada;** o prazo de retenção vale para `corporate_activity_events`. | `audit_checkpoints` e verificação parcial da cadeia (M5) | Sem expurgo não há elo a remendar. Rever se o jurídico definir prazo também para a auditoria. |
| 8 | **Um painel único com abas por papel.** O servidor continua sendo a barreira. | Quatro portais com rotas próprias (M6) | `roles.ts` já faz isso para a auditoria. |
| 9 | **Tauri congelado.** | Janela nativa, cofre e captura de atalhos (M6) | O viewer web atende às fatias 1 a 4. Retomar se um atalho indispensável não funcionar no navegador. |
| 10 | **Um só deploy: Docker na VPS.** Com ele no ar, remover `server.js`, `bin/`, `dist/`, o `Dockerfile` da raiz e o `server/web/` versionado. | Dois modos mantidos em paralelo | O Coturn já exige a VPS, e hoje cada mudança obriga a versionar um binário e duas cópias do frontend. |
| 11 | **Sem** contêiner Chrony, Prometheus, `golang-migrate` e lista de origens CORS. | M7 | Contêiner usa o relógio do host. `/health` e logs bastam para um nó. `schema.sql` já é idempotente. A autenticação é por Bearer, sem cookies, então CORS `*` não concede acesso. |

A porta TURN TLS (`5349`) só funciona com certificado configurado, o que ainda não existe. Não abra no firewall antes disso.

## 3. Banco e isolamento entre tenants

- `WithTenantTx` assume o papel `velodesk_app`, que não ignora o RLS, e define o tenant da transação. Sem tenant, nenhuma linha é visível.
- A conexão em si é a dona do schema e serve às consultas que cruzam tenants (login por e-mail, contagens). Ela precisa ser superusuário ou `BYPASSRLS`.
- Toda tabela nova com `tenant_id` precisa de RLS e de uma política em `schema.sql`. O `GRANT` já cobre as tabelas criadas antes dele no arquivo.
- `velodesk_app` não altera nem apaga `audit_events`.
- `TestPostgresTenantIsolation` prova isso em Postgres real. O `MemoryStore` não detecta falhas de SQL nem de RLS.

## 4. Segredos

Não há valor padrão para `JWT_SECRET`, `AUDIT_MASTER_KEY` e `TURN_SECRET`, e o servidor recusa os que já foram publicados neste repositório. `ADMIN_INITIAL_PASSWORD` só é exigida na criação do primeiro usuário.

## 5. O que fica como estava

RBAC de cinco papéis, carteira de clientes, break-glass, cadeia de auditoria, consentimento que nega por padrão, moldura, banner, botão de encerrar, preempção local, mascaramento de senhas e proibição de monitorar clientes. São requisitos do produto ou de segurança.
