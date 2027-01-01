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

**Fatia 1, pronto:** cadastro por link, credencial do terminal, presença ao vivo, autorização de quem conecta (`internal/signaling/device.go`) e `wss://` no agente, com o TLS e os certificados do próprio Windows; `ws://` só para `127.0.0.1`; permissão local com código (`agent/src/privacy/consent.rs` e `window.rs`), registro de cada atendimento (`internal/signaling/session.go`) e a tela real no navegador, com mouse e teclado, sob moldura e aviso no topo com o nome do operador, o tempo e o botão de encerrar (`agent/src/privacy/banner.rs`). O servidor está no ar na VPS desde 2026-12-30. O primeiro atendimento pela internet foi em 2026-12-31, de teste: técnico num celular em outra rede, vídeo direto a até 4,9 Mbps, toque como mouse e encerramento pelo terminal. **Falta:** tela de carteiras, atender um segundo computador e uma sessão real pelo relay.

**Vídeo:** captura só por DXGI, conversão para NV12 e codificação H.264 da Microsoft na CPU, numa thread própria (`agent/src/webrtc_session/stream.rs`). Se a captura ou o codificador falhar, a sessão não abre; não existe mais imagem simulada. A captura só envia depois que o operador conecta e para junto com a sessão. **Limites aceitos:** só o monitor principal, sem o ponteiro do mouse remoto, taxa de bits fixa e, durante o UAC ou a tela bloqueada, imagem congelada até a fatia 2.

## 2. O que muda na especificação

| # | Decisão | Substitui | Motivo |
| :--- | :--- | :--- | :--- |
| 1 | **Um executável assinado para todos.** O painel gera o link `/download/velodesk-<token>.exe`, válido por 7 dias; o agente lê o token do próprio nome ou de `--enroll <token>`. Perfil e empresa vêm do servidor, a partir do token. O endereço do servidor é embutido na compilação (`VELODESK_SERVER_URL`). | PE Overlay V2, SHA-256, Ed25519, rotação de chaves e serviço injetor (M2, M7) | Conteúdo acrescentado após a assinatura faz o Windows [tratar o arquivo como não assinado](https://learn.microsoft.com/troubleshoot/windows-server/shell-experience/0x800700c1-not-valid-win32-application-applocker-hash-rule). Além disso, `overlay.rs` lê logo após a última seção, onde um binário assinado guarda o certificado. |
| 2 | **O agente usa só o `/ws`**, com `Authorization: Bearer <device_id>.<segredo>`. O cadastro acontece na mesma conexão. O servidor guarda o SHA-256 do segredo de 256 bits. | `POST /devices/enroll`, `POST /devices/token`, JWT de dispositivo e renovação (M2) | Dispensa cliente HTTP no agente e renovação de token; revogar passa a ter efeito na conexão seguinte. |
| 3 | **O segredo do terminal é protegido por ACL.** Sob demanda, fica no perfil do usuário (`%LOCALAPPDATA%\VeloDesk\device.json`); no serviço instalado (fatia 2), em `%ProgramData%`, só para `SYSTEM` e Administradores. | DPAPI com `CRYPTPROTECT_LOCAL_MACHINE` (M2, M5) | Com essa opção, [qualquer usuário da máquina decifra](https://learn.microsoft.com/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata). Quem protege é a ACL. |
| 4 | **Um processo `SYSTEM` na sessão do console** mantém `/ws`, autorização e WebRTC, e troca de desktop sem reiniciar. O serviço só o supervisiona. | WebRTC em `Session 0`, vídeo H.264 por Named Pipe e `uiAccess="true"` (M3, M7) | O DXGI [captura o desktop seguro como `SYSTEM`](https://learn.microsoft.com/windows/win32/api/dxgi1_2/nf-dxgi1_2-idxgioutput1-duplicateoutput); na troca de desktop basta recriar a captura. **Provar com um protótipo no início da fatia 2.** |
| 5 | **A fatia 1 implementa só `SWITCH_AND_CODE`**, que já é o padrão do banco e a política mais restritiva. Até as outras existirem, o agente aplica esta. | Três políticas de uma vez (M3) | `CODE_ONLY` e `SWITCH_ONLY` são relaxamentos; entram quando um cliente pedir. "Permitir acesso" é o switch: gera um código de 6 dígitos para um atendimento, que vence em 5 minutos. Cinco erros fecham a permissão até um novo clique, o que dispensa o cooldown. |
| 6 | **Sem assinatura extra em mensagens do próprio servidor.** | `server_challenge_sig`, `CorporatePolicy` assinada, `batch_hmac` (M3, M4, M5) | A assinatura viria do mesmo servidor, pelo mesmo TLS. A política em disco é protegida por ACL. |
| 7 | **`audit_events` não é expurgada;** o prazo de retenção vale para `corporate_activity_events`. | `audit_checkpoints` e verificação parcial da cadeia (M5) | Sem expurgo não há elo a remendar. Rever se o jurídico definir prazo também para a auditoria. |
| 8 | **Um painel único com abas por papel.** O servidor continua sendo a barreira. | Quatro portais com rotas próprias (M6) | `roles.ts` já faz isso para a auditoria. |
| 9 | **Tauri congelado.** | Janela nativa, cofre e captura de atalhos (M6) | O viewer web atende às fatias 1 a 4. Retomar se um atalho indispensável não funcionar no navegador. |
| 10 | **Um só deploy: Docker na VPS.** Com ele no ar, remover `server.js`, `bin/`, `dist/`, o `Dockerfile` da raiz e o `server/web/` versionado. | Dois modos mantidos em paralelo | O Coturn já exige a VPS, e hoje cada mudança obriga a versionar um binário e duas cópias do frontend. |
| 11 | **Sem** contêiner Chrony, Prometheus, `golang-migrate` e lista de origens CORS. | M7 | Contêiner usa o relógio do host. `/health` e logs bastam para um nó. `schema.sql` já é idempotente. A autenticação é por Bearer, sem cookies, então CORS `*` não concede acesso. |
| 12 | **Captura só por DXGI.** | Windows Graphics Capture como padrão, com DXGI de reserva | O WGC do projeto nunca capturou nada, e o DXGI já é o caminho escolhido para o desktop seguro (decisão 4). |
| 13 | **Canal de mouse e teclado ordenado e com reenvio**, aberto só pelo agente. Cada clique leva a própria posição, e o agente solta o que ficou pressionado quando o operador perde o foco, a rede ou a sessão. | `velodesk-input` com `ordered: false` e `maxRetransmits: 0`, criado dos dois lados | Um clique perdido ou um Ctrl preso no computador do cliente custam mais que o atraso de um reenvio. |
| 14 | **Moldura e aviso são desenhados pela janela do cliente**, a partir do mesmo estado que autoriza o acesso, e se reafirmam no topo a cada 250 ms. A moldura só o cliente vê: ela não sai na imagem do técnico. | `CaptureBorderController` e `SessionBannerController`, com estado próprio (M3) | Dois estados podem divergir: a tela seria transmitida sem aviso. Sem as janelas, o agente não abre. |
| 15 | **"Levar para o Claude" copia a tela e um diagnóstico só de leitura** (`agent/src/helpdesk/diagnostics.ps1`) para o usuário master colar na conversa dele. O cliente é avisado antes da coleta, a auditoria registra (`ASSISTANT_SHARED`) antes de pedir ao terminal, e senhas saem do texto (`viewer/src/utils/assistant.ts`). | Assistente dentro do painel, com chave de API no servidor | Sem conta de API, chave nem dependência nova. Se um dia valer a pena responder no painel, a coleta e a limpeza são as mesmas. |
| 16 | **Deploy como serviço Compose do EasyPanel** (`infra/README.md`), com o domínio e o HTTPS pelo Traefik que já existe na VPS. O Coturn não retransmite para redes internas, e o login aceita 10 erros por endereço a cada 15 minutos (`internal/api/login_limit.go`). | Compose avulso com porta em `127.0.0.1` e proxy próprio (M7) | Um proxy só na VPS. Na rede do host, um Coturn sem bloqueio daria acesso ao banco e aos outros projetos. |
| 17 | **30 quadros por segundo e duas threads no codificador** (`agent/src/config.rs`, `agent/src/encoder/mft.rs`). `--fps` ainda muda a taxa. | 60 quadros por segundo com codificação na placa de vídeo (`macro.md`) | A codificação é na CPU. Em 1080p, 60 quadros com as threads que o Windows escolhe ocupavam cerca de 80% de um núcleo; assim, 35%. |
| 18 | **A janela do cliente é uma página embutida no executável**, no WebView2 do Windows (`agent/src/privacy/webview.rs` e `window.html`). Ela só mostra o estado e devolve cliques: sem rede, sem navegação, e quem decide continua sendo o `ConsentGate`. Sem o WebView2, ou se a página cair, voltam os controles simples do Windows, sem perder o código nem o atendimento. | Interface toda desenhada em Win32; Tauri ou Electron | Aparência profissional com um só executável. O componente ocupa cerca de 160 MB de memória e manda à Microsoft um diagnóstico dele mesmo, que o aplicativo não pode desligar; a checagem de reputação e o relatório de falhas estão desligados. |
| 19 | **O cliente chama o suporte pela janela, no canal já autenticado do terminal** (`internal/signaling/support.go`). O pedido entra na fila, um por terminal, e não abre acesso. O painel fica sabendo na hora, pelo aviso da decisão 22. O gerente desliga o botão por empresa-cliente, ou para os computadores internos, em Configurações; ele nasce ligado, some na hora e o servidor recusa o pedido. | `POST /api/v1/tickets` sem login, que agora exige login | Qualquer pessoa que soubesse o nome da empresa podia encher a fila com pedidos falsos. |
| 20 | **O login é conferido no banco a cada requisição e a cada pedido de acesso** (`Hub.AuthenticateUser`), e um número, `token_version`, sobe quando a pessoa é bloqueada, muda de papel ou troca a senha. O que ela tiver aberto cai na hora, inclusive o atendimento. Com o banco fora do ar a resposta é 503, e o painel não desloga ninguém. | Token válido por 24 horas, sem consulta; `/ws/hub` e `ticket_token`, que ninguém usava, saíram | Bloquear alguém tem de valer agora, não amanhã. |
| 21 | **O gerente cuida da própria empresa em Configurações**: empresas-clientes, equipe e liberação do master. O servidor gera a senha provisória (72 horas, mostrada uma vez), ninguém muda o próprio acesso, e cada mudança é registrada antes de valer; o bloqueio corta primeiro. O master cria só outro master ou o primeiro gerente, e redefine a senha de um gerente só quando não há outro em condições de ajudar. Um e-mail é uma pessoa no sistema inteiro. | Cadastro de toda a equipe no Painel Master, com a senha digitada por quem cadastra | Quem contrata e demite é o gerente. Detalhes em `docs/superpowers/specs/2026-12-31-configuracoes-do-gerente-design.md`. |
| 22 | **O servidor avisa o painel de que algo mudou, sem dizer o quê** (`Hub.Changed`, `viewer/src/services/live.ts`): computador que liga ou cai, atendimento que começa ou acaba, chamado novo. No máximo um aviso por segundo por empresa; o painel busca a lista de novo, e a busca confere login, papel e carteira. Consulta a cada 15 segundos como reserva. Conexão em silêncio por 45 segundos cai. Sem despedida do agente, o painel diz "Sem contato", nunca "Desligado". | Mandar a mudança pela conexão; só consultar de 5 em 5 segundos | Quem perdeu o acesso não aprende nada pelo aviso, e não há uma segunda regra de permissão para manter. |
| 23 | **Saíram do painel o envio de arquivos, o chat, o Ctrl+Alt+Del e o Win+L**, que não faziam nada no computador do cliente. O servidor não aceita mais do navegador o registro de um envio, e os antigos aparecem na auditoria como "Envio não comprovado". | Manter os botões até a função existir | O painel gravava "concluído" sem ter enviado. O envio volta quando o agente conferir o arquivo e informar ele mesmo. |

Não existe TURN com TLS ainda: redes que só liberam a porta `443` não conectam.

## 3. Banco e isolamento entre tenants

- `WithTenantTx` assume o papel `velodesk_app`, que não ignora o RLS, e define o tenant da transação. Sem tenant, nenhuma linha é visível.
- A conexão em si é a dona do schema e serve às consultas que cruzam tenants (login por e-mail, contagens). Ela precisa ser superusuário ou `BYPASSRLS`.
- Toda tabela nova com `tenant_id` precisa de RLS e de uma política em `schema.sql`. O `GRANT` já cobre as tabelas criadas antes dele no arquivo.
- `velodesk_app` não altera nem apaga `audit_events`.
- Terminais só entram no banco pelo cadastro no `/ws`. Não existe rota para criar ou alterar o perfil de um terminal, porque é o perfil que decide quem pode controlá-lo.
- Sessões também: só a aprovação do terminal cria uma. Se não der para registrá-la, ela não abre. As rotas HTTP para criar e fechar sessões não existem mais.
- O usuário master só vê e acessa os terminais de uma empresa enquanto durar a liberação `SUPPORT_DIAGNOSTICS`, dada pelo administrador dela no painel (até 4 horas). O código do cliente continua obrigatório. Revogar vale na hora, inclusive para uma sessão já aberta; vencer o prazo só impede novos acessos.
- A senha fixa (`--set-password`) não abre sessões. O acesso não assistido volta na fatia 3, com a política corporativa.
- O token de cadastro é assinado, não gravado: vale até expirar. Suspender a empresa-cliente bloqueia os links dela.
- `TestPostgresTenantIsolation` prova isso em Postgres real. O `MemoryStore` não detecta falhas de SQL nem de RLS.

## 4. Segredos

Não há valor padrão para `JWT_SECRET`, `AUDIT_MASTER_KEY` e `TURN_SECRET`, e o servidor recusa os que já foram publicados neste repositório. `ADMIN_INITIAL_PASSWORD` só é exigida na criação do primeiro usuário.

## 5. O que fica como estava

RBAC de cinco papéis, carteira de clientes, break-glass, cadeia de auditoria, consentimento que nega por padrão, moldura, banner, botão de encerrar, preempção local, mascaramento de senhas e proibição de monitorar clientes. São requisitos do produto ou de segurança.
