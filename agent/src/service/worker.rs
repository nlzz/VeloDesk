//! O que o serviço faz: mantém um motor aberto, com a conta do sistema, na sessão que está na tela.

use super::manager::SERVICE_NAME;
use super::process::{start_engine, Child};
use super::session;
use crate::engine::{AFTER_SHUTDOWN, LEAVE_FILE};
use crate::update;
use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::mpsc;
use std::sync::OnceLock;
use std::time::{Duration, Instant};
use windows_service::service::*;
use windows_service::service_control_handler::{self, ServiceControlHandlerResult};
use windows_service::{define_windows_service, service_dispatcher};

/// Um motor que cai em seguida não vira um pisca-pisca
const RESTART_INTERVAL: Duration = Duration::from_secs(5);
/// Depois do aviso de desligamento, quanto esperar se o Windows não desligar
const GOODBYE_STANDS: Duration = Duration::from_secs(300);
/// Tempo para o motor se despedir do servidor quando o serviço para
const FAREWELL: Duration = Duration::from_secs(3);

/// O que o serviço vê a cada volta
#[derive(Clone, Copy, Debug, Default)]
struct Seen {
    /// Sessão que está na tela do computador
    console: Option<u32>,
    /// Sessão do motor aberto
    engine: Option<u32>,
    last_start: Option<Instant>,
    /// Quando o motor avisou que o Windows ia desligar
    goodbye: Option<Instant>,
}

#[derive(Debug, PartialEq)]
enum Step {
    Open(u32),
    Close,
    Wait,
}

fn next(seen: &Seen, now: Instant) -> Step {
    let within = |since: Option<Instant>, limit| since.is_some_and(|at| now - at < limit);
    match (seen.engine, seen.console) {
        (Some(engine), console) if console != Some(engine) => Step::Close,
        (None, Some(console))
            if !within(seen.last_start, RESTART_INTERVAL)
                && !within(seen.goodbye, GOODBYE_STANDS) =>
        {
            Step::Open(console)
        }
        _ => Step::Wait,
    }
}

enum Event {
    /// O serviço vai parar, e este é o motivo que o painel mostra
    Stop(&'static str),
    /// O computador acordou ou alguém entrou: o desligamento avisado não vale mais
    SomeoneIsBack,
}

static DATA: OnceLock<PathBuf> = OnceLock::new();

define_windows_service!(ffi_service_main, service_main);

/// Atende o Windows até ele mandar parar. `data` é a pasta protegida da instalação.
pub fn run(data: PathBuf) -> anyhow::Result<()> {
    let _ = DATA.set(data);
    Ok(service_dispatcher::start(SERVICE_NAME, ffi_service_main)?)
}

fn service_main(_arguments: Vec<OsString>) {
    let data = DATA.get().expect("definida antes de atender o Windows");
    if let Err(e) = work(data) {
        log::error!("[Serviço] Terminou com erro: {e}");
    }
}

fn work(data: &Path) -> windows_service::Result<()> {
    let (events, inbox) = mpsc::channel();
    let handler = move |control| {
        let event = match control {
            ServiceControl::Stop => Event::Stop("closed"),
            ServiceControl::Preshutdown => Event::Stop("shutdown"),
            ServiceControl::PowerEvent(PowerEventParam::ResumeAutomatic) => Event::SomeoneIsBack,
            ServiceControl::SessionChange(change)
                if change.reason == SessionChangeReason::SessionLogon =>
            {
                Event::SomeoneIsBack
            }
            _ => return ServiceControlHandlerResult::NoError,
        };
        let _ = events.send(event);
        ServiceControlHandlerResult::NoError
    };
    let status = service_control_handler::register(SERVICE_NAME, handler)?;
    let report = |current_state, controls_accepted, wait_hint| {
        status.set_service_status(ServiceStatus {
            service_type: ServiceType::OWN_PROCESS,
            current_state,
            controls_accepted,
            exit_code: ServiceExitCode::Win32(0),
            checkpoint: 0,
            wait_hint,
            process_id: None,
        })
    };
    let accepted = ServiceControlAccept::STOP
        | ServiceControlAccept::PRESHUTDOWN
        | ServiceControlAccept::POWER_EVENT
        | ServiceControlAccept::SESSION_CHANGE;
    report(ServiceState::Running, accepted, Duration::ZERO)?;
    log::info!("[Serviço] Versão {} em execução", env!("CARGO_PKG_VERSION"));

    let mut engine: Option<Child> = None;
    let mut seen = Seen::default();
    let reason = loop {
        let now = Instant::now();
        if let Some(code) = engine.as_ref().and_then(Child::exit_code) {
            log::info!("[Serviço] O motor terminou com o código {code}");
            (engine, seen.engine) = (None, None);
            seen.goodbye = (code == AFTER_SHUTDOWN).then_some(now);
        }
        if let Some(version) = update::requested(data) {
            // Num processo à parte, do executável antigo: ele vai parar este serviço.
            let opened = std::env::current_exe()
                .and_then(|exe| Command::new(exe).args(["--swap", &version]).spawn());
            match opened {
                Ok(_) => log::info!("[Serviço] Trocando para a versão {version}"),
                Err(e) => log::error!("[Serviço] A troca de versão não abriu: {e}"),
            }
        }
        seen.console = session::console();
        match next(&seen, now) {
            Step::Open(session) => {
                seen.last_start = Some(now);
                let _ = std::fs::remove_file(data.join(LEAVE_FILE));
                match start_engine(session) {
                    Ok(child) => (engine, seen.engine) = (Some(child), Some(session)),
                    Err(e) => log::error!("[Serviço] O motor não abriu na sessão {session}: {e}"),
                }
            }
            Step::Close => {
                log::info!("[Serviço] Outra sessão na tela; fechando o motor");
                (engine, seen.engine) = (None, None);
            }
            Step::Wait => match inbox.recv_timeout(Duration::from_secs(1)) {
                Ok(Event::Stop(reason)) => break reason,
                Ok(Event::SomeoneIsBack) => seen.goodbye = None,
                Err(_) => {}
            },
        }
    };

    let none = ServiceControlAccept::empty();
    report(ServiceState::StopPending, none, FAREWELL * 2)?;
    if let Some(engine) = engine {
        if let Err(e) = std::fs::write(data.join(LEAVE_FILE), reason) {
            log::warn!("[Serviço] O motor não será avisado da parada: {e}");
        }
        engine.wait(FAREWELL);
    } // soltar o motor fecha o grupo, com a janela junto
    log::info!("[Serviço] Parado: {reason}");
    report(ServiceState::Stopped, none, Duration::ZERO)
}

#[cfg(test)]
mod tests {
    use super::*;

    const SECOND: Duration = Duration::from_secs(1);

    fn running(session: u32, now: Instant) -> Seen {
        Seen {
            console: Some(session),
            engine: Some(session),
            last_start: Some(now),
            goodbye: None,
        }
    }

    #[test]
    fn the_engine_restarts_without_hurry() {
        let now = Instant::now();
        let first = Seen {
            console: Some(1),
            ..Seen::default()
        };
        assert_eq!(next(&first, now), Step::Open(1));
        let fell = Seen {
            engine: None,
            ..running(1, now)
        };
        assert_eq!(next(&fell, now + SECOND), Step::Wait);
        assert_eq!(next(&fell, now + 5 * SECOND), Step::Open(1));
    }

    #[test]
    fn a_new_desktop_is_not_a_reason_to_restart() {
        // O serviço só olha a sessão: a pergunta do Windows e a tela da senha são da mesma.
        let now = Instant::now();
        assert_eq!(next(&running(1, now), now + 3600 * SECOND), Step::Wait);
    }

    #[test]
    fn a_new_session_gets_a_new_engine() {
        let now = Instant::now();
        let mut seen = running(1, now);
        seen.console = Some(2);
        assert_eq!(next(&seen, now + 60 * SECOND), Step::Close);
        seen.engine = None;
        assert_eq!(next(&seen, now + 60 * SECOND), Step::Open(2));
        // Entre uma sessão e outra, o Windows não diz nenhuma.
        seen.console = None;
        assert_eq!(next(&seen, now + 60 * SECOND), Step::Wait);
    }

    #[test]
    fn after_shutdown_the_goodbye_stands() {
        let now = Instant::now();
        // Com a Inicialização Rápida, o serviço continua vivo depois de "Desligar".
        let mut seen = Seen {
            console: Some(2),
            engine: None,
            goodbye: Some(now),
            ..running(1, now)
        };
        assert_eq!(next(&seen, now + 299 * SECOND), Step::Wait);
        assert_eq!(next(&seen, now + 300 * SECOND), Step::Open(2));
        seen.goodbye = None; // acordou, ou alguém entrou
        assert_eq!(next(&seen, now + 6 * SECOND), Step::Open(2));
    }
}
