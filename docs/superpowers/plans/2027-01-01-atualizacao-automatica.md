# Entrega 2: versões, despedida e atualização automática

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** publicar uma versão uma vez e ver os computadores se atualizarem, sabendo no painel qual versão cada um tem e por que o que sumiu sumiu.

**Architecture:** o agente informa a versão ao registrar e se despede antes de cair; o servidor guarda as duas coisas no cadastro do computador. O servidor lê um par de arquivos publicado e assinado, oferece a versão e entrega o executável por um segundo WebSocket. Como o programa se instala e troca de versão (parte B) depende de uma prova, porque o dono pediu que o acesso já venha com administrador.

**Tech Stack:** Rust (tokio, tokio-tungstenite, windows 0.62, webrtc 0.21.1), Go 1.26 (gorilla/websocket, crypto/ed25519), React/TypeScript, Postgres.

**Spec:** `docs/superpowers/specs/2026-12-31-atualizacao-automatica-design.md` e as decisões 5, 15 e 18 de `docs/superpowers/specs/2026-12-31-presenca-e-funcoes-remotas-design.md`.

## Global Constraints

- Versão desta entrega: `1.1.0`, lida de `agent/Cargo.toml`. Nenhum número escrito à mão no código.
- Nenhuma dependência nova: `cargo --offline`, sem `go get`, sem `npm install`.
- Assinatura Ed25519 sobre `velodesk-agent\n<versão>\n<sha256>`; SHA-256 e assinatura em hexadecimal minúsculo.
- A chave particular só existe em `%USERPROFILE%\.velodesk\agente.key`. Nunca é impressa, nunca vai ao repositório nem à VPS. Testes criam a própria chave.
- `devices.agent_version`: até 32 caracteres, só números e pontos; o que não couber nisso vira vazio.
- Motivos de despedida: `shutdown`, `suspend`, `logoff`, `closed`. Outro valor é ignorado.
- Textos para o cliente e o técnico em português simples. Comentários em português, só o porquê.
- Agentes `1.0.0` continuam funcionando com o servidor novo, e o agente novo com o servidor atual.
- Sem commit, envio, publicação ou deploy sem ok do dono.

## Review Focus

- Suspensão cancelada ou muito curta: o computador volta a aparecer ligado em até 30 segundos (tarefa 3).
- Conexão antiga que se despede ou cai depois da nova: não apaga a presença nem volta a versão para trás (tarefa 4).
- Banco fora do ar: nenhum computador passa a se achar "não cadastrado" (tarefa 4).
- `.json` publicado quebrado, sem o executável, ou com versão igual à do computador: nenhuma oferta, nenhum erro para o computador (tarefa 5).
- Duas conexões por aviso do Windows repetido na suspensão: uma despedida só, sem travar a tela por 2 segundos duas vezes (tarefa 3).

---

## Parte A: vale com qualquer forma de instalar

### Task 1: o vídeo não depende do multicast

**Files:** Modify `agent/src/webrtc_session/mod.rs` (construção da `PeerConnection` e testes).

- [x] **Teste que falha neste PC:** `a_session_starts_without_multicast`, `#[tokio::test]`: cria `WebRtcSession::new` e exige `create_offer()` com `m=video` e **sem** `.local`. Sem monitor (`ScreenCapturer::new()` falha), sai sem testar.
- [x] Rodar e ver falhar com o erro 10065.
- [x] `.with_setting_engine(SettingEngine::default().with_multicast_dns_mode(MulticastDnsMode::Disabled))`.
- [x] Rodar e ver passar. De ponta a ponta fica na tarefa 8: atendimento no navegador com candidato `host`, sem retransmissão.

### Task 2: versão de verdade

**Files:** Modify `agent/Cargo.toml`, `agent/Cargo.lock`, `agent/src/main.rs`, `cli.rs`, `protocol/signaling.rs`, `agent/assets/velodesk.rc`, `velodesk.res.o`.

**Produces:** `velodesk-agent.exe --version` escreve só `1.1.0` e sai com 0.

- [x] **Testes:** `RegisterMessage::new("PC").version == Some(env!("CARGO_PKG_VERSION"))`; `parse_cli_args(["x", "--version"])` dá `CliCommand::PrintVersion`; `the_file_properties_show_the_same_version`: `velodesk.rc` contém `"<versão>"` e `FILEVERSION 1,1,0,0`, e `velodesk.res.o` contém a versão em UTF-16.
- [x] Ver falhar, implementar, recompilar o recurso com `windres`, ver passar.

### Task 3: o agente se despede e sabe esperar

**Files:** Modify `agent/src/privacy/consent.rs`, `privacy/window.rs`, `signaling/client.rs`, `protocol/signaling.rs`, `agent/Cargo.toml` (`Win32_System_Power`).

**Produces:**
- Mensagem `{"type":"goodbye","reason":"suspend"}`, a última da conexão.
- `ConsentGate::leave(&self, reason: &'static str)`: chamado pela janela; espera até 2 s o envio e volta na hora se não há conexão. `ConsentGate::leaving: Notify`, `goodbye(&self) -> Option<&'static str>`, `gone(&self)`, `back: Notify`.

Regras:
- `WM_ENDSESSION` com `wParam` verdadeiro: `logoff` se `lParam` tem `ENDSESSION_LOGOFF`, senão `shutdown`. Falso: nada.
- `WM_POWERBROADCAST`: `PBT_APMSUSPEND` → `suspend`; `PBT_APMRESUMEAUTOMATIC` → `back.notify_one()`. Inscrever a janela com `RegisterSuspendResumeNotification(DEVICE_NOTIFY_WINDOW_HANDLE)`.
- Janela fechada: `closed`.
- Depois da despedida, o cliente só reconecta com `back` ou passados 30 s.
- 45 s sem receber nada: derruba e reconecta. Espera entre tentativas: sorteada entre metade e o valor cheio, com teto de 30 s.
- 401 com `Authentication::Credential`: texto "Este computador não está mais cadastrado. Peça um novo link ao seu técnico." e nova tentativa em 1 hora. 401 com `Enroll` e demais erros: como hoje.

- [x] **Testes em `consent.rs`:** `goodbye_waits_for_the_signaling` (outra thread chama `gone()`, e `leave` volta antes de 2 s); `without_a_connection_goodbye_does_not_wait` (volta em menos de 100 ms).
- [x] **Testes em `client.rs`:** `says_goodbye_and_waits_to_come_back` (o servidor local recebe `goodbye`/`suspend`; nenhuma conexão nova em 3 s; `back.notify_one()` reconecta); `silence_reconnects` (`tokio::time::pause`, 45 s); `a_removed_terminal_is_told_and_waits` (HTTP 401: texto novo, sem segunda tentativa em 60 s de relógio virtual; 503: `OFFLINE` e nova tentativa); `waits_are_spread_and_capped`.
- [x] **Teste em `window.rs`:** `windows_events_become_reasons`, sobre a função pura `reason_of(msg, wparam, lparam) -> Option<&'static str>`.
- [x] Ver falhar, implementar, ver passar.

### Task 4: o servidor guarda versão e despedida

**Files:** Modify `server/internal/database/{schema.sql,models.go,store.go,memory.go,postgres.go}` e testes, `server/internal/signaling/{message.go,hub.go,device.go}`, `server/internal/handler/websocket.go` e teste.

**Produces:**
- `Device.AgentVersion` (`agent_version`), `Device.Goodbye` (`goodbye`), colunas `VARCHAR(32)`/`VARCHAR(16)` `NOT NULL DEFAULT ''`, com `ADD COLUMN IF NOT EXISTS`.
- `Store.TouchDevice(ctx, device *Device) error`: grava nome, versão, despedida e último contato.
- `TypeGoodbye = "goodbye"`, `GoodbyeMessage{Type, Reason}`.
- 401 só para `auth.ErrInvalidToken`, `signaling.ErrDeviceCredential`, `database.ErrNotFound` e token de cadastro inválido; o resto é 503.

Regras: registrar apaga a despedida; `goodbye` de conexão que não é a atual do computador é ignorada; ao receber, o servidor fecha a conexão; conexão substituída não grava mais nada no cadastro ao cair.

- [x] **Testes:** `TestGoodbyeIsRememberedUntilTheTerminalReturns`, `TestOnlyTheCurrentConnectionSaysGoodbye`, `TestTheVersionShownIsTheCurrentOne` (registra 1.1.0, registra 1.1.1, cai a primeira: fica 1.1.1; `"1.1.0<b>"` vira vazio), `TestDatabaseFailureIsNotARefusal` (503 com o banco fora, 401 com credencial errada e com computador inexistente); em `postgres_test.go`, versão e despedida voltam na lista.
- [x] Ver falhar, implementar, ver passar, inclusive contra o Postgres local.

### Task 5: publicar, oferecer e entregar

**Files:** Create `server/internal/signaling/release.go`, `release_test.go`, `server/cmd/assinar-agente/main.go`, `main_test.go`. Modify `hub.go`, `message.go`, `handler/websocket.go`, `cmd/server/main.go`, `infra/README.md`.

**Produces:**
- `velodesk-agent.json`: `{"version","sha256","signature","only"?}`, ao lado de `cfg.AgentBinary`; o de teste, em `teste/`.
- `update_available` `{version, sha256, signature}`, ao registrar e a cada `ping`, quando a versão do agente é diferente da publicada para ele.
- `GET /ws/agent-update`, só com credencial de computador: blocos binários de 64 KB e fechamento normal.
- `assinar-agente -criar-chave` e `assinar-agente [-so IDS] <exe>`.

- [x] **Testes em `release_test.go`:** oferta para versão diferente; nenhuma para igual, sem `.json`, `.json` quebrado ou executável ausente; `teste/` só para os IDs de `only`, os demais recebem a principal.
- [x] **Teste em `websocket_test.go`:** `TestOnlyAnEnrolledTerminalDownloadsTheUpdate`: bytes idênticos, último bloco incompleto, 401 para usuário do painel e token de cadastro, 404 sem publicação.
- [x] **Testes da ferramenta:** a assinatura confere com a chave pública impressa; a versão vem do executável; não sobrescreve uma chave existente; recusa versão que não seja `N.N.N`.
- [x] Ver falhar, implementar, ver passar. Roteiro novo na seção 6 do `infra/README.md`.

### Task 6: painel

**Files:** Modify `viewer/src/services/api.ts`, `utils/devices.ts`, `components/dashboard/DevicesView.tsx`, `test/devices.test.ts`.

- [x] **Teste:** `deviceState` com `OFFLINE` e `goodbye`: "Desligado ou reiniciando · há 3 min", "Suspenso · …", "Saiu do Windows · …", "Programa fechado · …", com `look: 'off'`; sem `goodbye` ou com valor desconhecido, "Sem contato · …" com `look: 'lost'`.
- [x] Implementar. "VeloDesk 1.1.0" ao lado do ID, só quando há versão. Círculo vazio cheio de linha para `off`, tracejado para `lost`.

### Task 7: a prova do administrador (descartável, fora do repositório)

Um executável de teste na pasta temporária, que o dono abre uma vez e responde "Sim". Serviço próprio (`VeloDeskProva`), que se remove sozinho.

- [x] O serviço abre um processo com a conta do sistema na tela em uso; ele mostra uma janela com a página embutida.
- [x] Uma pergunta do Windows é provocada por um programa comum. O processo a fotografa, responde **"Não"** pelo teclado e confirma que a imagem normal voltou.
- [x] Resultado em texto: janela, página, captura na tela segura, teclado na tela segura, retorno.
- [x] Compilar e deixar pronto: `agent/target/prova/VeloDesk-prova.exe`. Inclui, se a pessoa quiser, a captura da tela bloqueada.
- [x] **Primeira rodada, com ok do dono (2027-01-01, Windows 11 LTSC).** Com a conta do sistema na tela da pessoa:
    - **Funcionou:** captura da tela normal e da pergunta do Windows; clique numa janela de administrador; responder à pergunta pelo teclado (51 ms); imagem normal depois da pergunta, sem reiniciar; captura com a tela bloqueada. Serviço e pasta removidos no fim.
    - **A página não abre na conta do sistema.** É regra da Microsoft ([WebView2 e a conta do sistema](https://learn.microsoft.com/troubleshoot/microsoft-edge/development/webview2-fails-as-system-user)), não defeito nosso: a janela vai para um processo com a conta da pessoa.
    - **Mouse na pergunta do Windows: sem conclusão.** O ponteiro não estava no ponto pedido, e a prova não anotou por quê.
    - **Volta depois do desbloqueio: não vale.** A prova fotografou às 12:22:15, e o desbloqueio foi às 12:22:36. Ela confiou no nome da tela, mas a cortina do bloqueio tem o mesmo nome da tela normal. Quem responde se está bloqueada é a sessão do Windows (`WTSSessionInfoEx`).
- [x] **Segunda rodada, com ok do dono (2027-01-01):**
    - **Funcionou:** página com a conta da pessoa, aberta pelo serviço; clique do mouse no X da pergunta do Windows; captura da cortina do bloqueio e da tela da senha. Serviço e pastas removidos no fim.
    - **Conclusão: a prova passou.** A instalação é como serviço, com dois processos.
    - **Falta ver na instalação de verdade:** a imagem depois do desbloqueio. O desbloqueio foi às 12:39:19, 2 segundos depois do limite da prova. A volta depois da pergunta do Windows, que é a mesma troca de tela, funcionou nas duas rodadas. Mouse e teclado na tela da senha também não foram testados.

### Task 8: conferir tudo

- [x] `cargo test`, `cargo clippy -- -D warnings`, `go vet ./...`, `go test ./...`, `tsc`, `vitest`, testes contra o Postgres local.
- [x] De ponta a ponta com servidor e agente locais: registrar, ver a versão, atender com vídeo direto no navegador, fechar e ver "Programa fechado", voltar.
- [x] Mutações nas regras novas do servidor; autorrevisão; `npm run build`, binário Linux, `docs/DECISOES.md`.

---

## Parte B: instalar e trocar de versão

A prova passou (Task 7). Falta detalhar num complemento a este plano: instalação em `%ProgramFiles%\VeloDesk` com um "Sim", serviço que vigia dois processos (a janela com a conta da pessoa; captura, mouse e teclado com a conta do sistema), identidade em `%ProgramData%` só para o sistema e administradores, ícone, janela que esconde em vez de fechar, conferir e baixar a oferta, e o serviço trocando a versão e voltando à anterior se a nova não conectar em 2 minutos. A entrega só termina com `1.1.0` → `1.1.1` → `1.1.2` de ponta a ponta.
