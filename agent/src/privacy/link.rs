//! Canal entre o motor, que decide, e a janela, que mostra e pede: uma linha JSON por mensagem.

use super::consent::{Access, ConsentGate};
use super::view::{support_text, Request, View};
use serde::{Deserialize, Serialize};
use std::io::Write;
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};
use tokio::io::{AsyncBufReadExt, AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt, BufReader};
use tokio::time::MissedTickBehavior;

/// Nenhum pedido legítimo da janela chega perto disso
const MAX_LINE: usize = 4096;
const TICK: Duration = Duration::from_millis(250);
/// Com alguém podendo entrar, cinco segundos sem ouvir a janela: ela travou, e com ela o aviso e o
/// botão de encerrar. Conta batidas, e não horas, para o computador poder dormir no meio.
const SILENT_TICKS: u32 = 20;
/// Tempo para a janela ler o que recebe
const WRITE_WAIT: Duration = Duration::from_secs(5);
/// Um pouco mais do que o motor espera pela despedida
const LEAVE_WAIT: Duration = Duration::from_millis(2500);
/// Motivos de saída que o servidor conhece
const REASONS: [&str; 3] = ["shutdown", "logoff", "closed"];

/// O que o motor manda à janela
#[derive(Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
#[allow(clippy::large_enum_variant)] // existe uma por vez, só de passagem
pub enum ToWindow {
    View(View),
    /// A despedida saiu: a janela já pode fechar
    Left,
}

/// Atende a janela até o canal fechar ou ela parar de responder. Ao sair, ninguém mais tem acesso.
///
/// Instalado, devolve o motivo se foi o Windows que mandou a janela sair. Nesse caso, a pessoa sair
/// não é despedida: o computador continua ligado e conectado.
pub async fn serve<R, W>(
    gate: Arc<ConsentGate>,
    from: R,
    mut to: W,
    installed: bool,
) -> Option<&'static str>
where
    R: AsyncRead + Unpin,
    W: AsyncWrite + Unpin,
{
    let mut from = BufReader::new(from);
    let mut tick = tokio::time::interval(TICK);
    tick.set_missed_tick_behavior(MissedTickBehavior::Delay);
    let (mut line, mut shown, mut silent) = (Vec::new(), None, 0);
    let left = loop {
        let room = (MAX_LINE + 1 - line.len()) as u64;
        tokio::select! {
            // O que chegou pela metade fica em `line` para a próxima volta.
            read = async { (&mut from).take(room).read_until(b'\n', &mut line).await } => {
                if read.is_err() || line.last() != Some(&b'\n') {
                    break None; // fechou, ou passou do limite
                }
                silent = 0;
                let request = serde_json::from_slice(&line);
                line.clear();
                let leaving = match request {
                    Ok(request) => answer(&gate, request, installed).await,
                    Err(e) => {
                        log::warn!("[Motor] Pedido da janela ignorado: {e}");
                        None
                    }
                };
                if leaving.is_some() {
                    let sent = send(&mut to, &ToWindow::Left).await;
                    if installed {
                        break leaving;
                    }
                    if !sent {
                        break None;
                    }
                }
            }
            _ = tick.tick() => {
                let closed = gate.access(Instant::now()) == Access::Closed;
                silent = if closed { 0 } else { silent + 1 };
                if silent >= SILENT_TICKS {
                    log::error!("[Motor] A janela parou de responder");
                    break None;
                }
            }
        }
        let view = View::of(&gate, Instant::now());
        if shown.as_ref() != Some(&view) {
            if !send(&mut to, &ToWindow::View(view.clone())).await {
                break None;
            }
            shown = Some(view);
        }
    };
    // Sem quem mostre o aviso e o botão de encerrar, não há atendimento.
    gate.close();
    gate.set_window_in_use(false);
    left
}

async fn send<W: AsyncWrite + Unpin>(to: &mut W, message: &ToWindow) -> bool {
    let mut line = serde_json::to_vec(message).expect("só textos e números");
    line.push(b'\n');
    let write = async {
        to.write_all(&line).await?;
        to.flush().await
    };
    matches!(tokio::time::timeout(WRITE_WAIT, write).await, Ok(Ok(())))
}

/// Aplica as regras ao pedido. Devolve o motivo se a janela espera a despedida para fechar.
async fn answer(
    gate: &Arc<ConsentGate>,
    request: Request,
    installed: bool,
) -> Option<&'static str> {
    let now = Instant::now();
    match request {
        Request::Allow if gate.access(now) == Access::Closed => gate.allow(now),
        Request::Close => gate.close(),
        Request::UseHere => gate.use_here(),
        Request::InUse { value } => gate.set_window_in_use(value),
        Request::Support { text } => {
            if let Some(text) = support_text(&text) {
                gate.ask_support(text);
            }
        }
        Request::Leaving { reason } => {
            let reason = REASONS.into_iter().find(|known| *known == reason)?;
            match reason {
                "closed" if installed => return None, // instalado, fechar só esconde
                "logoff" if installed => {}
                _ => {
                    let gate = Arc::clone(gate);
                    let _ = tokio::task::spawn_blocking(move || gate.leave(reason)).await;
                }
            }
            return Some(reason);
        }
        Request::Allow | Request::Alive => {}
    }
    None
}

/// O motor, visto do processo da janela
#[derive(Default)]
pub struct Engine {
    state: Mutex<(View, bool)>,
    left: Condvar,
}

impl Engine {
    /// Passa a ouvir o motor pela entrada padrão. `changed` é chamado a cada estado novo, e `ended`
    /// quando o motor termina, os dois em outra thread. Sem o motor, este processo não tem o que
    /// fazer e termina.
    pub fn connect(
        changed: impl Fn() + Send + 'static,
        ended: impl FnOnce() + Send + 'static,
    ) -> Arc<Self> {
        let engine = Arc::new(Self::default());
        let listening = Arc::clone(&engine);
        std::thread::spawn(move || {
            for line in std::io::stdin().lines().map_while(Result::ok) {
                match serde_json::from_str(&line) {
                    Ok(ToWindow::View(view)) => listening.lock().0 = view,
                    Ok(ToWindow::Left) => {
                        listening.lock().1 = true;
                        listening.left.notify_all();
                    }
                    Err(e) => log::warn!("[Janela] Mensagem do motor ignorada: {e}"),
                }
                changed();
            }
            ended();
            std::process::exit(0);
        });
        engine
    }

    fn lock(&self) -> MutexGuard<'_, (View, bool)> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn view(&self) -> View {
        self.lock().0.clone()
    }

    pub fn ask(&self, request: &Request) {
        let mut line = serde_json::to_vec(request).expect("só textos");
        line.push(b'\n');
        let mut out = std::io::stdout().lock();
        if let Err(e) = out.write_all(&line).and_then(|()| out.flush()) {
            log::warn!("[Janela] Pedido não entregue ao motor: {e}");
        }
    }

    /// Este computador vai sumir por `reason`. Só volta depois do aviso ao servidor, ou do prazo.
    pub fn leave(&self, reason: &str) {
        self.lock().1 = false;
        self.ask(&Request::Leaving {
            reason: reason.into(),
        });
        let _ = self
            .left
            .wait_timeout_while(self.lock(), LEAVE_WAIT, |state| !state.1);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::privacy::consent::Support;
    use crate::privacy::view::Stage;
    use tokio::io::{DuplexStream, Lines, ReadHalf, WriteHalf};
    use tokio::task::JoinHandle;

    /// A janela, do ponto de vista do motor
    struct Window {
        gate: Arc<ConsentGate>,
        lines: Lines<BufReader<ReadHalf<DuplexStream>>>,
        to_engine: WriteHalf<DuplexStream>,
        engine: JoinHandle<Option<&'static str>>,
    }

    impl Window {
        fn open() -> Self {
            Self::open_as(false)
        }

        fn open_as(installed: bool) -> Self {
            let (ours, theirs) = tokio::io::duplex(64 * 1024);
            let (from, to_engine) = tokio::io::split(ours);
            let (engine_from, engine_to) = tokio::io::split(theirs);
            let gate = Arc::new(ConsentGate::new());
            let serving = serve(Arc::clone(&gate), engine_from, engine_to, installed);
            let engine = tokio::spawn(serving);
            Self {
                gate,
                lines: BufReader::new(from).lines(),
                to_engine,
                engine,
            }
        }

        async fn say(&mut self, line: &str) {
            let line = format!("{line}\n");
            let _ = self.to_engine.write_all(line.as_bytes()).await;
        }

        async fn hear(&mut self) -> Option<ToWindow> {
            let line = self.lines.next_line().await.ok()??;
            Some(serde_json::from_str(&line).unwrap())
        }

        /// A próxima tela que passar no teste
        async fn until(&mut self, wanted: impl Fn(&View) -> bool) -> View {
            loop {
                match self.hear().await.expect("o motor fechou o canal") {
                    ToWindow::View(view) if wanted(&view) => return view,
                    _ => {}
                }
            }
        }

        async fn start_session(&mut self) {
            self.say(r#"{"do":"allow"}"#).await;
            let code = self.until(|v| v.access == Stage::Waiting).await.code;
            self.gate.approve("Ana", &code, Instant::now()).unwrap();
            self.until(|v| v.access == Stage::Active).await;
        }

        async fn ended_by_client(&self) -> bool {
            let notified = self.gate.ended_by_client.notified();
            tokio::time::timeout(Duration::from_millis(10), notified)
                .await
                .is_ok()
        }
    }

    #[tokio::test(start_paused = true)]
    async fn the_window_asks_and_the_engine_decides() {
        let mut window = Window::open();
        let first = window.until(|_| true).await;
        assert_eq!(first.access, Stage::Closed);

        window.say(r#"{"do":"allow"}"#).await;
        let waiting = window.until(|v| v.access == Stage::Waiting).await;
        assert_eq!(waiting.code.len(), 6);
        // Repetir o pedido não troca o código que a pessoa já está lendo ao telefone.
        window.say(r#"{"do":"allow"}"#).await;
        window
            .say(r#"{"do":"support","text":" sem\ninternet "}"#)
            .await;
        let asking = window.until(|v| v.support == "sending").await;
        assert_eq!(asking.code, waiting.code);
        assert_eq!(
            window.gate.support(),
            Support::Sending("sem internet".into())
        );

        window.say(r#"{"do":"close"}"#).await;
        window.until(|v| v.access == Stage::Closed).await;
        assert!(!window.ended_by_client().await);

        // Uma troca de versão não tira a janela da frente da pessoa.
        window.gate.support_answered(None);
        window.say(r#"{"do":"inuse","value":true}"#).await;
        window.say(r#"{"do":"support","text":"outro"}"#).await;
        window.until(|v| v.support == "sending").await;
        window.gate.support_answered(None);
        assert!(!window.gate.begin_update(Instant::now()));
        window.say(r#"{"do":"inuse","value":false}"#).await;
        window.say(r#"{"do":"support","text":"mais um"}"#).await;
        window.until(|v| v.support == "sending").await;
        window.gate.support_answered(None);
        assert!(window.gate.begin_update(Instant::now()));
        window.until(|v| v.updating).await;
    }

    #[tokio::test(start_paused = true)]
    async fn a_long_or_strange_line_does_nothing_dangerous() {
        let mut window = Window::open();
        for strange in ["", "null", "{", r#"{"do":"run"}"#, r#"{"do":"support"}"#] {
            window.say(strange).await;
        }
        window.say(r#"{"do":"allow"}"#).await;
        window.until(|v| v.access == Stage::Waiting).await;

        window.say(&"x".repeat(MAX_LINE + 1)).await;
        window.engine.await.unwrap();
        assert_eq!(window.gate.access(Instant::now()), Access::Closed);
    }

    #[tokio::test(start_paused = true)]
    async fn losing_the_window_ends_the_session() {
        let mut window = Window::open();
        window.start_session().await;
        window.to_engine.shutdown().await.unwrap();
        (&mut window.engine).await.unwrap();
        assert_eq!(window.gate.access(Instant::now()), Access::Closed);
        assert!(window.ended_by_client().await);
    }

    #[tokio::test(start_paused = true)]
    async fn a_frozen_window_ends_the_session() {
        let mut window = Window::open();
        window.until(|_| true).await;
        // Sem ninguém podendo entrar, o silêncio é normal: escondida, a janela não faz nada.
        tokio::time::sleep(Duration::from_secs(60)).await;
        window.start_session().await;
        for _ in 0..30 {
            tokio::time::sleep(Duration::from_secs(1)).await;
            window.say(r#"{"do":"alive"}"#).await;
        }
        assert!(!window.engine.is_finished());

        let silent = tokio::time::Instant::now();
        (&mut window.engine).await.unwrap();
        let waited = silent.elapsed().as_secs_f32();
        assert!((4.5..6.0).contains(&waited), "esperou {waited} s");
        assert_eq!(window.gate.access(Instant::now()), Access::Closed);
        assert!(window.ended_by_client().await);
    }

    #[tokio::test(start_paused = true)]
    async fn a_window_that_stops_reading_does_not_hold_the_session() {
        let (ours, theirs) = tokio::io::duplex(64);
        let (engine_from, engine_to) = tokio::io::split(theirs);
        let gate = Arc::new(ConsentGate::new());
        let engine = tokio::spawn(serve(Arc::clone(&gate), engine_from, engine_to, false));
        // O canal enche na primeira tela e ninguém a lê.
        tokio::time::timeout(Duration::from_secs(30), engine)
            .await
            .expect("o motor ficou preso escrevendo")
            .unwrap();
        drop(ours);
    }

    #[tokio::test]
    async fn goodbye_is_confirmed() {
        let mut window = Window::open();
        window.gate.set_online("111-222-333".into());
        let gate = Arc::clone(&window.gate);
        // A sinalização, que envia a despedida.
        let signaling = tokio::spawn(async move {
            gate.leaving.notified().await;
            let reason = gate.goodbye();
            gate.gone();
            reason
        });
        window.say(r#"{"do":"leaving","reason":"outro"}"#).await;
        window.say(r#"{"do":"leaving","reason":"shutdown"}"#).await;
        while window.hear().await.expect("o motor fechou o canal") != ToWindow::Left {}
        assert_eq!(signaling.await.unwrap(), Some("shutdown"));
    }

    #[tokio::test]
    async fn an_installed_computer_stays_connected_when_the_person_leaves() {
        let mut window = Window::open_as(true);
        window.gate.set_online("111-222-333".into());
        window.say(r#"{"do":"leaving","reason":"closed"}"#).await;
        window.say(r#"{"do":"leaving","reason":"logoff"}"#).await;
        while window.hear().await.expect("o motor fechou o canal") != ToWindow::Left {}
        assert_eq!((&mut window.engine).await.unwrap(), Some("logoff"));
        assert_eq!(window.gate.agent_id(), "111-222-333");
        let goodbye = window.gate.leaving.notified();
        let asked = tokio::time::timeout(Duration::from_millis(50), goodbye).await;
        assert!(asked.is_err(), "ninguém pediu para avisar o servidor");
    }
}
