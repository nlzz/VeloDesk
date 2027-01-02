# Entrega 2, parte B: instalar com administrador e trocar de versão

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** o VeloDesk instalado uma vez, com uma pergunta do Windows, e daí em diante com poder de administrador e se atualizando sozinho. No atendimento, quem responde às perguntas que restarem é o técnico, não quem usa o computador.

**Architecture:** um serviço do Windows mantém aberto, na tela em uso, um processo com a conta do sistema (o **motor**: conexão, permissão, vídeo, mouse e teclado). O motor abre a **janela** num processo com a conta da pessoa, que só mostra o estado e faz pedidos. Uma versão nova entra por uma troca do caminho do serviço, vigiada pela versão antiga, que volta atrás se a nova não conectar em 2 minutos.

**Tech Stack:** Rust (tokio, windows 0.62, windows-service 0.8, webview2-com, ring), Go (servidor), React/TypeScript.

**Spec:** decisões 5 e 18 de `docs/superpowers/specs/2026-12-31-presenca-e-funcoes-remotas-design.md`; decisões 6 a 8, 10 e 15 a 24 de `docs/superpowers/specs/2026-12-31-atualizacao-automatica-design.md`. A parte A, já pronta, está em `2027-01-01-atualizacao-automatica.md`. Este plano foi revisto por quatro revisores em 2027-01-01, e as correções já estão nele.

## Quando o Windows ainda pergunta

O dono do produto não quer perguntas do Windows (UAC) para quem usa o computador. **O UAC continua ligado.** O motor roda com a conta do sistema (`NT AUTHORITY\SYSTEM`).

| Situação | Pergunta aparece? | Quem responde |
| :--- | :--- | :--- |
| Abrir o arquivo do link, até haver certificado | Sim: "O Windows protegeu o computador" ([SmartScreen](https://learn.microsoft.com/windows/apps/package-and-deploy/smartscreen-reputation)) | Quem instala |
| Instalar pelo link | **Uma vez.** Numa conta comum, pede a senha de um administrador | Quem instala |
| Instalar pelo domínio (AD), em muitos | Não: o [script de inicialização já roda com a conta do sistema](https://learn.microsoft.com/previous-versions/windows/it-pro/windows-server-2012-r2-and-2012/dn789196(v=ws.11)) | Ninguém |
| Abrir o VeloDesk ou o link de novo, atualizar, diagnóstico | Não | Ninguém |
| Aviso do firewall | Não: a instalação cria a regra antes ([sem regra, ele pergunta](https://learn.microsoft.com/windows/security/operating-system-security/network-security/windows-firewall/rules)) | Ninguém |
| O técnico abre algo que exige administrador, e a pessoa **é** administradora | Sim | O técnico, com um clique |
| O mesmo, e a pessoa **não é** administradora (comum em domínio) | Sim, e pede usuário e senha de administrador | Quem tem a senha, no próprio computador. **Pelo painel, não:** o desenho proíbe |
| O mesmo, com a [Proteção do administrador](https://learn.microsoft.com/windows/security/application-security/application-control/administrator-protection/) do Windows 11 ligada | Sim, e pede a confirmação da própria pessoa | A pessoa |
| Retirar o programa | Uma vez | Quem retira |
| "Usar sem instalar" | Tudo como hoje: firewall e UAC ficam com a pessoa, e a imagem para na pergunta | A pessoa |

As três linhas do atendimento só somem com o menu **"Abrir como administrador"**, proposto como próxima entrega (no fim deste plano). Nenhuma resposta ao UAC fica na auditoria: o Windows não a conta a nós.

## Global Constraints

- Nenhum pacote novo a baixar: `cargo --offline`. `ring` passa a dependência direta; já está em `Cargo.lock`.
- UAC, firewall e demais proteções do Windows não são desligados nem afrouxados. A única exceção é uma regra de entrada UDP, só para o executável do VeloDesk, apagada na retirada.
- A janela nunca decide: pede, e o motor aplica as regras. O que ele não conhece, ignora.
- Nada que o motor, o serviço ou o instalador leiam pode vir de pasta que um usuário comum altera, com uma exceção conferida: o cadastro da pessoa (tarefa 14). `%ProgramData%` não serve, porque qualquer usuário cria a pasta `VeloDesk` lá antes de nós.
- Instalado, o endereço do servidor vem só da compilação. `--server` vale apenas sem instalar.
- Não muda: código da pessoa em cada atendimento, moldura, aviso no topo, "Encerrar acesso" e auditoria.
- Arquivo que decide algo é gravado com outro nome, levado ao disco (`File::sync_all`) e só então renomeado. Vale também para `device.json`, que hoje é gravado por cima.
- Versão `1.1.0`, lida de `agent/Cargo.toml`. Textos para o cliente em português simples.
- **O agente `1.0.0` que roda neste PC não é tocado.** Janelas da 1.1.0 usam nomes de classe novos. Toda execução sem instalar usa um `LOCALAPPDATA` temporário, porque as duas versões gravam o mesmo `device.json`. Instalado, a janela usa `%LOCALAPPDATA%\VeloDesk\instalado\`, e a retirada apaga só essa pasta.
- Sem commit, envio, publicação ou deploy sem ok do dono. Nada que peça administrador neste PC sem ok do dono e sem ele na frente.

## Review Focus

- A janela cai, é morta **ou congela** no meio de um atendimento: o atendimento acaba e a janela volta (tarefas 10 e 13).
- O script do domínio roda de novo a cada vez que o computador liga, e com links renovados: não reinstala, não troca o cadastro, não mexe na versão (tarefa 14).
- A pessoa clica em "Permitir acesso" no instante da troca de versão: ou o código vale, ou a troca espera; nunca um código que morre, nem um botão desligado para sempre (tarefa 17).
- A versão nova não abre, trava, fecha sozinha ou não conecta: a antiga volta **de verdade** e não tenta a mesma por 6 horas (tarefa 17).
- Troca de usuário, sair do Windows, tela de login e desligar: o painel diz a verdade, e ninguém entra sem código (tarefa 13).

## Arquivos

| Arquivo | Responsabilidade |
| :--- | :--- |
| `agent/src/privacy/view.rs` (novo) | `View`, o estado que a janela mostra, e `Request`, o que ela pode pedir |
| `agent/src/privacy/link.rs` (novo) | O canal entre motor e janela: uma linha JSON por mensagem |
| `agent/src/privacy/tray.rs` (novo) | Ícone ao lado do relógio |
| `agent/src/engine.rs` (novo) | O motor: liga permissão, servidor e janela; sai de `main.rs` |
| `agent/src/install.rs` (novo) | Instalar, alinhar atalho/firewall/Aplicativos, retirar |
| `agent/src/update.rs` (novo) | Conferir, baixar e trocar |
| `agent/src/service/{process,worker,desktop,manager}.rs` | Reescritos: abrir processos por conta, vigiar o motor, seguir a tela em uso, serviço |
| **Saem** | `overlay.rs`, `helpdesk/tray.rs`, `service/unattended.rs`, `service/session.rs` (menos a consulta da sessão), `argon2`; opções `--install-service`, `--uninstall-service`, `--start`, `--stop`, `--status`, `--set-password`, `--tray`, `--desktop`, `--interactive`, `--overlay-info`, com os testes delas |

Três saem por segurança, agora que há um processo com poder total:
- `unattended.rs` fazia o serviço ler o endereço do servidor de `%ProgramData%\VeloDesk\service.json`, que um usuário comum pode criar antes de nós. A senha permanente que ele guardava nunca abriu atendimento nenhum.
- `overlay.rs` deixava um acréscimo no fim do executável trocar esse endereço. A decisão 1 já o tinha substituído.
- `--install-service` registrava como serviço o arquivo de qualquer pasta, até de Downloads. Para consultar e parar, o Windows tem `services.msc`.

---

### Task 9: a auditoria diz de onde veio o acesso

Hoje `SESSION_STARTED` grava quem entrou, em qual computador e com qual consentimento, mas **não o endereço**, e a tela de auditoria não mostra os detalhes de evento nenhum.

**Files:** Create `server/internal/auth/client_ip.go`, `viewer/src/utils/audit.ts`, `viewer/src/test/audit.test.ts`. Modify `server/internal/api/{login_limit,auth}.go`, `server/internal/handler/websocket.go`, `server/internal/signaling/{device,session}.go` e testes, `viewer/src/components/dashboard/AuditView.tsx`.

**Produces:** `auth.ClientIP(r *http.Request) string` (a função que já existe em `login_limit.go`, movida); `signaling.Identity.IP string`; `"ip"` nos detalhes de `SESSION_STARTED`; `auditSummary(event: AuditEvent): string`.

- [x] **Teste Go:** `TestTheSessionRecordSaysWhereTheTechnicianWas`: técnico conecta com `X-Forwarded-For: 10.9.9.9, 203.0.113.7`; o evento tem `details["ip"] == "203.0.113.7"`, o endereço escrito pelo nosso proxy.
- [x] **Teste TS:** `auditSummary` de `SESSION_STARTED` dá `Carlos entrou no computador 242-467-747, de 203.0.113.7`; sem `ip` (registros antigos), `Carlos entrou no computador 242-467-747`; tipo desconhecido, texto vazio.
- [x] Ver falhar, implementar, ver passar. Coluna "O que aconteceu" na tabela de eventos.

### Task 10: a janela num processo próprio

Vale para os dois modos, instalado ou não, e por isso se testa sem administrador.

**Files:** Create `privacy/view.rs`, `privacy/link.rs`, `engine.rs`. Modify `privacy/{window,webview,consent,mod}.rs`, `main.rs`, `cli.rs`. Delete `overlay.rs`.

**Produces:**
```rust
pub struct View { access, code, operator, time, support, reason, id, connection: String, shared, can_ask: bool } // os campos que `page_state` já monta
impl View { pub fn of(gate: &ConsentGate, now: Instant) -> Self }

#[serde(tag = "do", rename_all = "lowercase")]
pub enum Request { Allow, Close, Support { text: String }, Leaving { reason: String }, InUse { value: bool }, Alive }

pub enum ToWindow { View(View), Left }

/// Atende a janela até o canal fechar ou ela parar de responder.
pub async fn serve(gate: Arc<ConsentGate>, from: impl AsyncRead, to: impl AsyncWrite);
```
`--window` abre a janela, lendo da entrada padrão e escrevendo na saída padrão. Sem canal, sai na hora.

Regras:
- O motor compara a `View` a cada 250 ms e só envia quando muda.
- **Sinal de vida:** com código na tela ou atendimento ativo, o relógio que redesenha a moldura manda `Alive` a cada segundo. Cinco segundos sem nada valem como canal fechado. Uma janela congelada deixaria o técnico dentro sem aviso e sem botão de encerrar.
- Canal fechado: `gate.close()`, e o processo da janela é encerrado.
- Linha com mais de 4096 bytes fecha o canal. Pedido desconhecido é ignorado. `Support` passa por `support_text` **no motor**. `Leaving` só aceita `shutdown`, `logoff` e `closed`.
- A janela lê o canal numa thread comum e termina com `std::process::exit`: a leitura da entrada padrão pelo tokio não pode ser cancelada e prenderia o processo. No motor, `serve` roda em tarefa própria e chama `gate.leave`, que bloqueia, por `spawn_blocking`.
- Suspender e acordar passam a ser ouvidos pelo motor, com `PowerRegisterSuspendResumeNotification`, que não precisa de janela. Desligar e sair continuam chegando à janela, que pede `Leaving` e espera `Left` por até 2 s.
- Sem instalação, fechar a janela encerra o motor, como hoje.

- [x] **Testes em `view.rs`:** os de `page_state` e `texts` em `window.rs`, agora sobre `View`.
- [x] **Testes em `link.rs`** (`tokio::io::duplex`, tempo pausado): `the_window_asks_and_the_engine_decides` (`Allow` gera código e a `View` seguinte o traz); `a_long_or_strange_line_does_nothing_dangerous`; `losing_the_window_ends_the_session` (atendimento ativo, canal fecha: `Access::Closed` e `ended_by_client` avisado); `a_frozen_window_ends_the_session` (canal aberto e mudo por 5 s); `goodbye_is_confirmed` (`Leaving{shutdown}` → `Left`; motivo inventado, nada).
- [x] Ver falhar, implementar, ver passar.
- [x] De ponta a ponta com o servidor local: atendimento no navegador, moldura, encerrar pelos dois lados, matar só o processo da janela, e conferir que nenhum processo sobra depois de fechar.

### Task 11: ícone ao lado do relógio e janela que se esconde

**Files:** Create `privacy/tray.rs`. Modify `privacy/window.rs`, `main.rs`, `cli.rs`, `helpdesk/mod.rs`. Delete `helpdesk/tray.rs`.

Regras:
- Fechar a janela cancela o código ou encerra o atendimento, como hoje, e a esconde. Na primeira vez, um balão avisa: "O VeloDesk continua ao lado do relógio. Se não aparecer, clique na setinha."
- Menu do ícone: **Abrir**; **Sair** só quando não está instalado. Instalado, quem retira é Configurações > Aplicativos.
- O ícone é identificado por janela e número, nunca por GUID: com GUID, o Windows o [prende ao caminho do executável](https://learn.microsoft.com/windows/win32/shell/samples-notificationicon), que muda a cada versão. Ele volta se o Explorer reiniciar (`TaskbarCreated`).
- Escondida, a janela fecha a página embutida e para o relógio de 250 ms. Reabrir recria os dois.
- `InUse{true}` com a janela visível e na frente.
- Classe da janela: `VeloDeskInstalado` ou `VeloDeskAvulso`. Abrir o programa de novo encontra a janela pelo nome, manda mostrar e sai.
- `#![windows_subsystem = "windows"]`; com opções na linha de comando, `AttachConsole(ATTACH_PARENT_PROCESS)`.

- [x] **Testes:** `the_menu_only_offers_to_quit_when_not_installed`; `--version` ainda escreve o número com a saída redirecionada (`std::process::Command` sobre o executável de teste).
- [x] Ver falhar, implementar, ver passar. Medir memória e processador escondido, antes e depois.

### Task 12: captura, mouse e teclado seguem a tela em uso

**Files:** Modify `service/desktop.rs` (reescrito), `capture/mod.rs`, `input/injector.rs`, `privacy/banner.rs`, `engine.rs`.

**Produces:** `desktop::follow_input() -> windows::core::Result<bool>`: `OpenInputDesktop(GENERIC_ALL)` e `SetThreadDesktop` na thread atual, que guarda a tela aberta e fecha a anterior; devolve se é a tela normal (`Default`).

Regras:
- Chamada em `Source::open` (a captura já reabre a cada troca de tela) e antes de cada `SendInput`. Sem permissão para a tela nova, tudo segue como hoje: imagem parada até voltar.
- **A tela segura também avisa.** Na pergunta do Windows e na tela da senha, a moldura e o aviso da pessoa não aparecem. Com atendimento ativo ali, o motor mostra o mesmo `Banner`, com "Encerrar acesso", numa thread própria presa àquela tela. **Sem o aviso na tela, mouse e teclado não são aplicados nela.**
- Depois de reabrir, a primeira imagem vale mesmo sem novidade na tela, senão o técnico fica vendo a anterior. Imagem toda preta é descartada por até 1 s (fato da prova).

- [x] **Testes:** `after_reopening_the_first_image_counts_unless_it_is_black`, sobre a função pura `accept(reopened_at: Option<Instant>, has_news: bool, black: bool, now: Instant) -> bool`; `no_input_on_a_secure_screen_without_the_banner`, sobre `may_type(default_desktop: bool, banner_visible: bool) -> bool`.
- [x] Ver falhar, implementar, ver passar. A tela segura de verdade fica para a tarefa 18.

### Task 13: o serviço cuida do motor

**Files:** Modify `service/{process,worker,session,manager,mod}.rs`, `engine.rs`, `main.rs`, `cli.rs`, `Cargo.toml`, `Cargo.lock`. Delete `service/unattended.rs`.

**Produces:** `--engine` (motor instalado); `process::start_engine(session: u32) -> Result<Child>` (conta do sistema); `process::start_window(session: u32) -> Result<(Child, File, File)>` (conta da pessoa); `worker::next(seen: &Seen, now: Instant) -> Step`, a função pura que decide abrir, esperar ou fechar o motor.

Regras:
- O serviço confere a cada segundo: sessão do console em uso e motor vivo. Mudou a sessão ou caiu o motor: abre de novo, com 5 s de intervalo mínimo. **Trocar de tela não reinicia nada.**
- **Um grupo novo para cada motor.** O Windows [prende o grupo à sessão do primeiro processo](https://learn.microsoft.com/windows/win32/api/jobapi2/nf-jobapi2-createjobobjectw): um só para todos falharia no primeiro "Sair". Motor que não entra no grupo é encerrado, e a tentativa se repete.
- O motor abre a janela quando há alguém na sessão (`WTSQueryUserToken`) e a reabre se cair ou congelar. Na tela de login não há janela, e sem janela ninguém gera código.
- A janela recebe só os dois canais (`PROC_THREAD_ATTRIBUTE_HANDLE_LIST`) e o ambiente da pessoa (`CreateEnvironmentBlock`).
- **Desligar fica "Desligado".** Os serviços sobrevivem à pessoa, e com a Inicialização Rápida sobrevivem até ao desligamento. Um motor que reconectasse apagaria a despedida. Por isso, depois de `Leaving{shutdown}` o motor sai com o código 3, e o serviço só o reabre quando o computador acorda, alguém entra ou passam 5 minutos. Depois de qualquer `Leaving`, a janela não é reaberta naquela sessão, a não ser que um minuto depois a pessoa ainda esteja nela: ela desistiu de sair.
- Instalado, `logoff` não é despedida: o computador continua ligado e conectado.
- **Serviço e motor não conversam por canal:** o Windows [não deixa herdar entre sessões](https://learn.microsoft.com/windows/win32/api/processthreadsapi/nf-processthreadsapi-createprocessasuserw). Ao parar, o serviço grava o motivo em `dados\sair`; o motor, que olha uma vez por segundo, se despede e sai. Em 3 s, o serviço fecha o grupo de qualquer jeito.
- Registro em `dados\velodesk.log`, recomeçado ao passar de 1 MB. Sem tokens, credenciais, códigos nem nomes.

- [x] **Testes de `next`:** `the_engine_restarts_without_hurry`; `a_new_desktop_is_not_a_reason_to_restart`; `a_new_session_gets_a_new_engine`; `after_shutdown_the_goodbye_stands` (código 3: nada por 5 minutos; acordou ou alguém entrou, abre).
- [x] **Teste de `start_window`**, com a própria conta: `a_window_gets_its_two_pipes_and_nothing_else` (`findstr "^"` devolve o que recebeu, e um terceiro identificador herdável não chega).
- [x] Ver falhar, implementar, ver passar.

### Task 14: instalar

**Files:** Create `install.rs`. Modify `identity.rs`, `service/manager.rs`, `main.rs`, `cli.rs`.

**Produces:** `--install [--identity <device.json da pessoa>]`; `install::plan(found: Found, token: Option<&str>) -> Plan`, com `Found { Nothing, Waiting, Enrolled }` e `Plan { Install, ReplaceToken, Nothing }`; `install::align(exe: &Path)`; `install::installed() -> bool` (o serviço existe; qualquer conta pode perguntar).

O que fica no computador:
- `%ProgramFiles%\VeloDesk\velodesk-<versão>.exe`, gravado byte a byte, sem a marca "veio da internet". A pasta vem do Windows (`FOLDERID_ProgramFiles`), e não de variável de ambiente.
- `%ProgramFiles%\VeloDesk\dados\`, criada já com acesso só para a conta do sistema e administradores (`D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)`): cadastro, registro e recados entre processos. Substitui o `%ProgramData%` da decisão 3.
- Regra de firewall, atalho no Menu Iniciar e entrada em Aplicativos instalados, todos refeitos por `align`.
- Serviço `VeloDeskAgent`, automático, que o Windows reabre se cair (5 s). É criado **por último**: uma instalação interrompida não conta como instalada, e repetir a completa.

Regras:
- **Instalado, `--install` não troca a versão nem o cadastro.** Quem troca a versão é só a atualização, que sabe voltar atrás. Cada link renovado tem outro token, e trocar o cadastro duplicaria a empresa inteira no painel até estourar o limite. A única exceção é `Waiting`: um cadastro que nunca foi aceito, por exemplo com o link vencido, recebe o token novo, e o serviço reinicia.
- `--install` já com administrador ou com a conta do sistema não mostra nada: é o caminho do domínio.
- O cadastro sem credencial é gravado com `credential` vazia, e `Authentication::choose` o lê como `Enroll`.
- **Quem já usava sem instalar continua o mesmo computador no painel.** Quem digita a senha de administrador pode ser outra conta, então a janela passa o caminho do `device.json` da pessoa. O instalador só aproveita um JSON válido com o mesmo token do link; a credencial nunca vai na linha de comando. Dando certo, a janela apaga o arquivo antigo, se ele for do mesmo link.
- **Nada plantado em Downloads entra junto.** O executável diz ao Windows para buscar as DLLs só na pasta do sistema: um `_load_config_used` de 320 bytes com `DependentLoadFlags = 0x800`, em `main.rs`, e `SetDefaultDllDirectories(LOAD_LIBRARY_SEARCH_SYSTEM32)` no início. **Provado em 2027-01-01** com o ligador atual: a DLL de mentira ao lado do programa é carregada sem isso e ignorada com isso. Com 112 bytes não funciona.
- O primeiro ato de `--install` é abrir o próprio arquivo sem permitir escrita, exclusão nem troca de nome, e copiar desse mesmo identificador.
- `--install`, `--swap` e `--uninstall` seguram `dados\trava` até o fim. Quem a encontra ocupada espera até 3 minutos e reavalia do zero.

- [x] **Testes em `install.rs`:** `repeating_the_installation_changes_nothing`; `a_renewed_domain_link_keeps_the_enrollment`; `an_unused_expired_link_is_replaced`; `the_credential_of_the_person_comes_along` (mesmo token, sim; outro token ou JSON quebrado, não); `the_data_folder_is_private` (cria numa pasta temporária e lê de volta o acesso); `a_second_installer_waits_its_turn`.
- [x] **Teste em `identity.rs`:** `an_enrollment_without_credential_enrolls`.
- [x] **Teste do executável:** `a_planted_dll_is_not_loaded` (cópia dele numa pasta temporária, com uma `dwmapi.dll` de mentira ao lado, respondendo a `--version`).
- [x] Ver falhar, implementar, ver passar.

### Task 15: a primeira tela, o aviso e a retirada

**Files:** Modify `install.rs`, `privacy/{view,window}.rs`, `window.html`, `signaling/client.rs`, `protocol/signaling.rs`, `engine.rs`, `cli.rs`, `server/internal/signaling/{message,hub}.go` e teste, `viewer/src/components/dashboard/EnrollmentModal.tsx`.

**Produces:** `--uninstall`; `Request::{Install, UseHere, Remove}`; `support_company` na resposta ao registro e `company` na `View`.

Regras:
- **Só o arquivo do link se instala.** A primeira tela diz o que vai acontecer e tem **Instalar** e **Usar sem instalar**. O motor só conecta depois de "Usar sem instalar": assim nunca há dois programas com o mesmo cadastro. Instalou, este sai e a janela instalada aparece. "Não" volta à tela, com a explicação.
- Quem pede a permissão ao Windows é a janela, que está na frente; senão a pergunta fica piscando na barra.
- Com o VeloDesk instalado, abrir qualquer link só mostra a janela que já existe, sem pergunta. Mudar de empresa é retirar e instalar.
- **Cada pessoa do Windows fica sabendo.** Na primeira vez que ela entra, a janela abre e diz: "O VeloDesk fica neste computador e abre com o Windows. A `<empresa>` vê se ele está ligado agora e quando foi o último contato, mas só entra com o seu código. Para retirar: Configurações do Windows > Aplicativos." A marca é `%LOCALAPPDATA%\VeloDesk\instalado\avisado`.
- Cadastro recusado (401) num computador instalado: a janela mostra **Retirar o VeloDesk**. Com 503, não.
- `--uninstall` sem administrador confirma com a pessoa e pede a permissão (o Windows não faz isso sozinho com programa de 64 bits). O resultado aparece numa mensagem. O motor se despede antes (`closed`). Saem serviço, regra, atalho, entrada, pastas e `%LOCALAPPDATA%\VeloDesk\instalado` de quem retirou. O executável em uso é movido para a pasta temporária do Windows e some na próxima vez que o computador ligar.
- No painel, o texto do link passa a ser: "A pessoa abre o arquivo, clica em Instalar e responde Sim ao Windows."

- [x] **Testes:** `the_link_file_asks_before_connecting`; `the_first_window_of_each_person_says_what_was_installed` (com o nome da empresa, e não repete); `only_a_refused_enrollment_offers_removal` (401 sim, 503 não).
- [x] **Teste Go:** a resposta ao registro traz o nome da empresa de suporte.
- [x] Ver falhar, implementar, ver passar.

### Task 16: conferir e baixar a oferta

**Files:** Create `update.rs`. Modify `signaling/client.rs`, `protocol/signaling.rs`, `Cargo.toml`, `server/cmd/assinar-agente/main.go` e teste, `infra/README.md`.

**Produces:** `update::acceptable(offer: &Offer, current: Version, refused: Option<&Refusal>, now: SystemTime) -> bool`, com `Refusal { version, sha256, until }`; `update::download(config, auth, offer, folder) -> Result<PathBuf>`; `UPDATE_KEY`, pública, embutida na compilação como `DEFAULT_SERVER_URL` (`VELODESK_UPDATE_KEY`). Sem chave, nenhuma oferta é aceita.

Regras:
- Só o programa instalado aceita ofertas. Só versão `N.N.N` **maior**, com assinatura válida sobre `velodesk-agent\n<versão>\n<sha256>`, e que não esteja recusada.
- Um download por vez, até 100 MB, em `velodesk-<versão>.exe.parte`. Só vira `.exe` depois de o SHA-256 conferir e de a conexão fechar normalmente. Sobra de `.parte` é apagada quando o motor abre.
- **Download que falha não se repete a cada 15 segundos.** Arquivo trocado ou grande demais: recusa de 6 h para aquele par de versão e SHA-256. Conexão cortada: 15 minutos.
- **A ferramenta se recusa a assinar um executável que não contenha a chave pública correspondente.** Uma versão publicada sem ela conectaria, passaria na prova da troca e nunca mais se atualizaria, em todos os computadores.

- [x] **Testes em `update.rs`:** recusa versão igual, menor, mal escrita (`1.1`, `1.1.1/../x`), assinatura de outra chave, assinatura de outra versão e recusada há 5 h; aceita recusada há 7 h; aceita um par assinado pela ferramenta em Go, com chave de teste. Download contra servidor local: bytes trocados, conexão cortada e arquivo grande demais não deixam `.exe`, e a oferta seguinte não abre outro download.
- [x] **Teste Go:** `TestAProgramWithoutTheKeyIsNotSigned` (sem chave e com outra chave).
- [x] Ver falhar, implementar, ver passar. No README, o primeiro comando passa a usar o par assinado e a variável da chave, e sai a frase de que a 1.1.0 ignora a oferta.

### Task 17: trocar de versão e saber voltar

**Files:** Modify `update.rs`, `engine.rs`, `privacy/{consent,view,window}.rs`, `window.html`, `signaling/client.rs`, `service/{worker,manager}.rs`, `main.rs`, `cli.rs`.

**Produces:** `ConsentGate::begin_update(&self, now: Instant) -> bool`; `--swap <versão>`; `update::swap(machine: &mut dyn Machine, old: Version, new: Version) -> Outcome`.

Passos:
1. Com a versão nova conferida, o motor chama `begin_update` a cada 15 s. Ela só diz sim sem atendimento, sem código na tela, sem pedido de suporte sendo enviado e com a janela fora de uso. No mesmo instante "Permitir acesso" se desliga, com "Atualizando, só um instante". **Esse estado vence sozinho em 3 minutos.**
2. O motor grava `dados\troca`. O serviço vê, apaga e abre `--swap`, **do executável antigo**, fora do grupo do motor.
3. `--swap` para o serviço, aponta o caminho dele para a versão nova, roda `align` e o inicia.
4. O motor novo grava a própria versão em `dados\conectou` ao ser registrado pelo servidor. Apareceu em até 2 minutos: pronto.
5. Não apareceu, ou um passo falhou: aponta de volta, **para a nova**, roda `align` na antiga, inicia, insiste até ela estar em execução e grava `dados\recusada`. Apontar antes de parar faz a reabertura automática já trazer a antiga. Se a falha foi antes de parar, não há o que desfazer.

Parar e iniciar só contam quando o Windows informa `Stopped` e `Running`; hoje as duas funções devolvem sucesso mesmo sem isso. Serviço que não para em 10 s é encerrado pelo número do processo que o Windows informa. Se o serviço não existe mais (retirado no meio), `--swap` termina sem refazer nada.

O caminho do serviço é um valor só, gravado pelo Windows de uma vez: uma queda de energia deixa a versão antiga ou a nova, nunca nenhuma. A antiga fica no disco até a troca seguinte.

- [x] **Testes:** `updating_waits_for_the_person` (código na tela, atendimento, pedido sendo enviado, janela em uso); `no_code_is_born_during_an_update`; `a_stuck_update_gives_the_button_back` (3 minutos); `a_bad_version_gives_the_place_back`, com uma máquina de mentira que **recusa iniciar um serviço em execução**: não inicia, inicia e não conecta, conecta dizendo outra versão, falha ao apontar, falha antes de parar, a nova não obedece à parada; em todos, a antiga termina apontada e em execução.
- [x] Ver falhar, implementar, ver passar.

### Task 18: conferir tudo, com administrador e com o dono na frente

- [x] `cargo test`, `clippy -D warnings`, `fmt`, `go vet`, `go test`, `tsc`, `vitest`, Postgres local.
- [x] Revisão de segurança do que roda com a conta do sistema, antes de instalar em qualquer lugar. Duas rodadas feitas, com nove defeitos corrigidos e um aceito como limite.
- [ ] **Neste PC, com ok do dono** (não há máquina virtual que sirva), contra o servidor local e com chave de teste. Duas perguntas do Windows ao todo: instalar e retirar.
    - Guardar o SHA-256 do `device.json` do `1.0.0` e compará-lo no fim.
    - Instalar pelo link, abrir o link de novo (nenhuma pergunta), repetir `--install`, ver o computador no painel com `1.1.0`. **Feito em 2027-01-01**, menos repetir `--install`.
    - Atendimento: janela de administrador, pergunta do Windows respondida pelo técnico, tela bloqueada, **aviso visível nas duas**, **mouse e teclado na tela da senha e imagem depois do desbloqueio**, que a prova deixou em aberto.
    - `1.1.0` → `1.1.1` → `1.1.2`, com o ícone voltando a cada vez; uma versão que não conecta volta sozinha em 2 minutos. **Feito em 2027-01-01:** cerca de 2 s fora do ar em cada troca; a defeituosa saiu em 123 s e não entrou de novo; o ícone foi conferido no Windows depois da última troca.
    - Sair do Windows, tela de login, entrar de novo, reiniciar, e **Desligar com a Inicialização Rápida ligada**: o painel diz "Desligado ou reiniciando" e continua dizendo.
    - Retirar, **pelo botão da janela** e por Aplicativos, e conferir que nada sobrou.
- [x] `docs/DECISOES.md` (1, 3, 4, 18, 24 e 25, e uma nova sobre a instalação), `npm run build`, binário Linux.
- [x] `infra/README.md`, instalação pelo domínio: o arquivo fica na pasta de scripts da própria política (NETLOGON), onde só administradores do domínio gravam, **nunca em compartilhamento comum**, porque roda com a conta do sistema. Sai da política quando todos estiverem instalados.

## Limites aceitos

- **Um programa malicioso já rodando na conta da pessoa pode clicar em "Permitir acesso" e ler o código.** Sozinho, não ganha nada: precisa também de alguém com login de técnico daquela empresa. Com o motor na conta do sistema, essa dupla chegaria a administrador. Evitar custaria um segundo clique de confirmação por atendimento; a auditoria registra quem entrou e de onde.
- Queda de energia nos 2 minutos da troca, **e** versão nova com defeito: ninguém volta atrás sozinho. O remédio é o teste num computador antes de todos.
- Entre o "Sim" e a cópia, um programa malicioso da pessoa ainda poderia trocar o arquivo. Fecha com a conferência da assinatura, junto do certificado (entrega 3).
- Só a tela do próprio computador, não a de quem entra por Área de Trabalho Remota.
- Desligado com ninguém no Windows, o aviso ao painel é por melhor esforço: pode ficar "Sem contato".
- O painel mostra a versão, mas ainda não distingue instalado de "usar sem instalar".
- Ctrl+Alt+Del não é enviado. Empresas que o exigem no login não serão acessíveis nessa tela.
- Um instalador de outro programa que peça ao Windows para fechar o VeloDesk (Restart Manager) é tratado como desligamento: o painel diz "Desligado" por até 5 minutos, e o VeloDesk volta sozinho. Distinguir os dois casos pede prova com um desligamento real, e errar custaria a despedida verdadeira.
- Na retirada, a pasta da página de outras pessoas do mesmo Windows pode sobrar. Ela não tem credencial.
- O link de cadastro vale 7 dias, também para o script do domínio. Os computadores já instalados não dependem dele.

## Fora desta entrega

- **Próxima, proposta: "Abrir como administrador".** Um menu no atendimento (Prompt, Gerenciador de Tarefas, Serviços, um arquivo). O motor abre com administrador, sem pergunta nenhuma, registra na auditoria e fecha junto com o atendimento. É o que faz os computadores de domínio, em que a pessoa não é administradora, terem de fato acesso com administrador. Chega sozinha, pela atualização que esta entrega constrói.
- Certificado de assinatura, remover computador, Wake-on-LAN, tela preta e bloqueio: entregas 3, 3A e 3B.
