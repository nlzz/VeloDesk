//! O motor: conexão com o servidor, permissão e atendimento. A janela fica em outro processo, com a
//! conta da pessoa: ela mostra e pede, o motor decide.

use crate::config::AgentConfig;
use crate::identity::Authentication;
use crate::privacy::{banner, link, ConsentGate};
use crate::service::{process, session};
use crate::signaling::SignalingClient;
use crate::update::Updater;
use anyhow::Context;
use std::ffi::c_void;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::Arc;
use std::time::Duration;
use tokio::fs::File;
use tokio::process::Command;
use windows::Win32::Foundation::HANDLE;
use windows::Win32::System::Power::{
    PowerRegisterSuspendResumeNotification, DEVICE_NOTIFY_SUBSCRIBE_PARAMETERS,
};
use windows::Win32::System::Threading::SetProcessShutdownParameters;
use windows::Win32::UI::WindowsAndMessaging::{
    DEVICE_NOTIFY_CALLBACK, PBT_APMRESUMEAUTOMATIC, PBT_APMSUSPEND,
};

/// Código de saída do motor quando o Windows avisou que vai desligar
pub const AFTER_SHUTDOWN: u32 = 3;
/// Recado do serviço ao motor, na pasta protegida: pare, por este motivo
pub const LEAVE_FILE: &str = "sair";
/// Intervalo para abrir de novo uma janela que caiu, ou ver se já há alguém na sessão
const WINDOW_RETRY: Duration = Duration::from_secs(3);

/// O que os dois modos têm em comum
fn start(
    config: AgentConfig,
    auth: Authentication,
    identity_path: PathBuf,
) -> (Arc<ConsentGate>, SignalingClient) {
    // SAFETY: só muda a ordem em que o Windows encerra este processo.
    // Quem avisa do desligamento é a janela: o motor precisa estar vivo para contar ao servidor.
    let _ = unsafe { SetProcessShutdownParameters(0x100, 0) };

    let gate = Arc::new(ConsentGate::new());
    watch_power(Arc::clone(&gate));
    banner::guard_secure_screen(Arc::clone(&gate));
    let client = SignalingClient::new(config, auth, identity_path, Arc::clone(&gate));
    (gate, client)
}

async fn leave(gate: Arc<ConsentGate>, reason: &'static str) {
    let _ = tokio::task::spawn_blocking(move || gate.leave(reason)).await;
}

/// Sem instalação: mantém o terminal conectado até a pessoa fechar o programa. Com `offer`, só
/// conecta depois de ela escolher usar sem instalar: assim nunca há dois programas com o mesmo
/// cadastro.
pub async fn run(
    config: AgentConfig,
    auth: Authentication,
    identity_path: PathBuf,
    offer: bool,
) -> anyhow::Result<()> {
    let (gate, mut client) = start(config, auth, identity_path);
    if offer {
        gate.offer_install();
    }
    let mut window = Command::new(std::env::current_exe()?)
        .arg("--window")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .kill_on_drop(true)
        .spawn()
        .context("A janela não abriu")?;
    let from = window.stdout.take().context("janela sem saída")?;
    let to = window.stdin.take().context("janela sem entrada")?;

    // Sem a janela o cliente não teria como permitir nem encerrar: sem ela, o agente termina.
    let window_closed = async {
        link::serve(Arc::clone(&gate), from, to, false).await;
        leave(gate, "closed").await; // se a janela já se despediu, volta na hora
    };
    tokio::select! {
        _ = client.run() => {}
        _ = window_closed => log::info!("[Motor] Janela fechada. Encerrando o agente."),
        _ = tokio::signal::ctrl_c() => log::info!("[Motor] Interrompido pelo teclado."),
    }
    Ok(())
}

/// Instalado: conectado com ou sem alguém no Windows, até o serviço mandar parar. Devolve o código
/// de saída, que diz ao serviço se é para abrir de novo.
pub async fn run_installed(
    config: AgentConfig,
    auth: Authentication,
    identity_path: PathBuf,
    data: &Path,
) -> u32 {
    let (gate, mut client) = start(config, auth, identity_path);
    if let Some(folder) = data.parent() {
        client.updater = Some(Updater::new(folder.into(), data.into(), Arc::clone(&gate)));
    }
    let stopped = async {
        let reason = asked_to_leave(data).await;
        log::info!("[Motor] O serviço está parando: {reason}");
        leave(Arc::clone(&gate), reason).await;
    };
    let code = tokio::select! {
        _ = client.run() => 1,
        _ = stopped => 0,
        _ = keep_window(&gate) => {
            log::info!("[Motor] O Windows vai desligar");
            AFTER_SHUTDOWN
        }
    };
    // O canal da janela acabou de fechar: dá tempo de ela tirar o ícone antes de o grupo fechar.
    tokio::time::sleep(Duration::from_millis(500)).await;
    code
}

/// Espera o recado do serviço. Os dois estão em sessões diferentes, e o Windows não deixa um canal
/// passar de uma para outra.
async fn asked_to_leave(data: &Path) -> &'static str {
    loop {
        match std::fs::read_to_string(data.join(LEAVE_FILE)).as_deref() {
            Ok("shutdown") => return "shutdown",
            Ok("closed") => return "closed",
            _ => tokio::time::sleep(Duration::from_millis(500)).await,
        }
    }
}

/// Mantém a janela aberta para quem estiver na sessão. Só volta quando o Windows vai desligar.
async fn keep_window(gate: &Arc<ConsentGate>) {
    let session = session::own();
    loop {
        match process::start_window(session) {
            Ok(Some((window, to, from))) => {
                let (from, to) = (File::from_std(from), File::from_std(to));
                let left = link::serve(Arc::clone(gate), from, to, true).await;
                match left {
                    Some("shutdown") => return,
                    // A pessoa está saindo do Windows: abrir outra janela só atrapalharia.
                    Some(_) => person_left(|| process::someone_in(session)).await,
                    None => log::warn!("[Motor] A janela caiu; abrindo de novo"),
                }
                window.kill();
            }
            Ok(None) => {} // tela de login: sem janela, ninguém gera código
            Err(e) => log::error!("[Motor] A janela não abriu: {e}"),
        }
        tokio::time::sleep(WINDOW_RETRY).await;
    }
}

/// Espera a pessoa terminar de sair do Windows. Se em um minuto ela não saiu, desistiu de sair.
async fn person_left(someone: impl Fn() -> bool) {
    for _ in 0..20 {
        if !someone() {
            return;
        }
        tokio::time::sleep(WINDOW_RETRY).await;
    }
}

/// O computador vai dormir ou acordou. Não precisa de janela, e sem a inscrição os notebooks
/// modernos dormem sem avisar.
fn watch_power(gate: Arc<ConsentGate>) {
    unsafe extern "system" fn changed(gate: *const c_void, event: u32, _: *const c_void) -> u32 {
        // SAFETY: a referência entregue na inscrição nunca é devolvida.
        let gate = unsafe { &*gate.cast::<ConsentGate>() };
        match event {
            PBT_APMSUSPEND => gate.leave("suspend"),
            PBT_APMRESUMEAUTOMATIC => gate.back.notify_one(),
            _ => {}
        }
        0
    }
    let parameters = DEVICE_NOTIFY_SUBSCRIBE_PARAMETERS {
        Callback: Some(changed),
        Context: Arc::into_raw(gate).cast_mut().cast(),
    };
    let (recipient, mut registration) =
        (HANDLE((&raw const parameters) as _), std::ptr::null_mut());
    // SAFETY: o Windows copia os parâmetros; a inscrição dura a vida do processo.
    let result = unsafe {
        PowerRegisterSuspendResumeNotification(DEVICE_NOTIFY_CALLBACK, recipient, &mut registration)
    };
    if let Err(e) = result.ok() {
        log::warn!("[Motor] A suspensão do Windows não será avisada: {e}");
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::Cell;
    use tokio::time::{timeout, Instant};

    #[tokio::test(start_paused = true)]
    async fn a_cancelled_sign_out_gives_the_window_back() {
        let start = Instant::now();
        let left = Cell::new(3);
        person_left(|| left.replace(left.get() - 1) > 0).await;
        assert_eq!(start.elapsed(), 3 * WINDOW_RETRY, "saiu de verdade");

        // Outro programa segurou a saída, e a pessoa desistiu.
        let stayed = timeout(Duration::from_secs(90), person_left(|| true)).await;
        assert!(stayed.is_ok(), "a pessoa ficou sem janela");
    }
}
