//! Agente do VeloDesk. Um executável só, com vários papéis: o programa que a pessoa abre, a janela,
//! o serviço e o motor ([`cli::CliCommand`]).

// Aberto com dois cliques, um programa de console pisca uma janela preta.
#![cfg_attr(not(test), windows_subsystem = "windows")]

pub mod capture;
pub mod cli;
pub mod config;
pub mod encoder;
pub mod engine;
pub mod helpdesk;
pub mod identity;
pub mod input;
pub mod install;
pub mod privacy;
pub mod protocol;
pub mod service;
pub mod signaling;
pub mod update;
pub mod webrtc_session;

use anyhow::Context;
use cli::{parse_cli_args, print_help, CliCommand, CliOptions};
use config::AgentConfig;
use helpdesk::capture_desktop_screenshot;
use identity::Authentication;
use privacy::PrivacyManager;
use std::fs::File;
use std::io::Write;
use std::path::{Path, PathBuf};
use tokio::runtime::Runtime;
use windows::Win32::System::Console::{AttachConsole, ATTACH_PARENT_PROCESS};
use windows::Win32::System::LibraryLoader::{
    SetDefaultDllDirectories, LOAD_LIBRARY_SEARCH_SYSTEM32,
};
use windows::Win32::UI::WindowsAndMessaging::{SetProcessDPIAware, MB_ICONWARNING};

/// Diz ao Windows, antes de o programa começar, para buscar DLLs só na pasta do sistema. Sem isto
/// ele olha primeiro a pasta do executável, que numa instalação é a de Downloads da pessoa.
#[repr(C, align(8))]
pub struct LoadConfig {
    size: u32,
    before: [u8; 74],
    dependent_load_flags: u16,
    after: [u8; 240],
}

/// O nome é o que o ligador procura. Com o tamanho antigo, de 112 bytes, o Windows a ignora.
#[used]
#[no_mangle]
pub static _load_config_used: LoadConfig = LoadConfig {
    size: size_of::<LoadConfig>() as u32,
    before: [0; 74],
    dependent_load_flags: LOAD_LIBRARY_SEARCH_SYSTEM32.0 as u16,
    after: [0; 240],
};
const _: () = assert!(size_of::<LoadConfig>() == 320);

/// Tamanho em que o registro da instalação recomeça
const LOG_LIMIT: u64 = 1_000_000;

fn main() -> anyhow::Result<()> {
    // O mesmo para as DLLs carregadas daqui em diante.
    // SAFETY: vale para o processo inteiro.
    let _ = unsafe { SetDefaultDllDirectories(LOAD_LIBRARY_SEARCH_SYSTEM32) };
    // Chamado com opções num terminal, responde nele.
    let first = std::env::args().nth(1);
    if first.is_some_and(|first| !first.starts_with("--window")) {
        // SAFETY: sem terminal, só devolve erro.
        let _ = unsafe { AttachConsole(ATTACH_PARENT_PROCESS) };
    }
    // Sem declarar, cada Windows decide: a janela sai borrada em um PC e o mouse erra em outro.
    // SAFETY: vale para o processo inteiro e vem antes de qualquer janela.
    let _ = unsafe { SetProcessDPIAware() };

    let options = parse_cli_args(std::env::args())?;
    let mut logger =
        env_logger::Builder::from_env(env_logger::Env::default().default_filter_or("info"));
    logger.format_timestamp_millis();
    if let CliCommand::RunService
    | CliCommand::RunEngine
    | CliCommand::Install
    | CliCommand::Swap { .. } = options.command
    {
        let log = InstalledLog(install::data()?.join("velodesk.log"));
        logger.target(env_logger::Target::Pipe(Box::new(log)));
    }
    logger.init();

    match options.command {
        CliCommand::PrintHelp => print_help(),
        CliCommand::PrintVersion => println!("{}", env!("CARGO_PKG_VERSION")),
        CliCommand::RunWindow { installed } => privacy::window::run(installed)?,
        CliCommand::RequestSupport => {
            let screenshot = capture_desktop_screenshot()?;
            println!("Tela capturada: {} bytes.", screenshot.len());
        }
        CliCommand::Install => {
            let person = options.identity.as_deref().map(Path::new);
            install::install(token(&options), person)
                .inspect_err(|e| log::error!("[Instalação] {e:#}"))?;
        }
        CliCommand::Uninstall => install::uninstall()?,
        CliCommand::Swap { version } => update::run_swap(&version)
            .inspect_err(|e| log::error!("[Versão] A troca não começou: {e:#}"))?,
        CliCommand::RunService => service::worker::run(install::data()?)?,
        CliCommand::RunEngine => {
            let code = run_engine().unwrap_or_else(|e| {
                log::error!("[Motor] {e:#}");
                1
            });
            std::process::exit(code as i32); // sem esperar leituras pendentes do canal
        }
        CliCommand::RunAgent => {
            // Instalado, qualquer link só mostra a janela que já existe.
            let installed = service::manager::installed();
            if privacy::window::show_existing() {
            } else if !installed {
                if privacy::window::only_loose() {
                    run_agent(options)?;
                }
            } else if !privacy::window::wait_installed() {
                let text = "O VeloDesk está instalado, mas não abriu nesta tela. Reinicie o computador e tente de novo.";
                install::message(text, MB_ICONWARNING);
            }
        }
    }
    Ok(())
}

/// Token do link: no nome do executável, ou na linha de comando
fn token(options: &CliOptions) -> Option<String> {
    options
        .enrollment_token
        .clone()
        .or_else(|| identity::token_from_exe_name(&std::env::current_exe().ok()?))
}

/// Registro do que roda sem tela. Nele não entram tokens, códigos nem nomes de pessoas.
struct InstalledLog(PathBuf);

impl Write for InstalledLog {
    fn write(&mut self, line: &[u8]) -> std::io::Result<usize> {
        // O serviço e o motor escrevem no mesmo arquivo: abrir a cada linha deixa os dois recomeçarem.
        let mut file = File::options().create(true).append(true).open(&self.0)?;
        if file.metadata()?.len() > LOG_LIMIT {
            file = File::create(&self.0)?;
        }
        file.write(line)
    }

    fn flush(&mut self) -> std::io::Result<()> {
        Ok(())
    }
}

/// O motor instalado. O endereço do servidor vem só da compilação.
fn run_engine() -> anyhow::Result<u32> {
    let data = install::data()?;
    let identity_path = data.join("device.json");
    let auth = Authentication::choose(identity::load(&identity_path)?, None)
        .context("computador não cadastrado")?;
    let config = AgentConfig::default();
    log::info!("[Motor] Versão {}", env!("CARGO_PKG_VERSION"));
    Ok(Runtime::new()?.block_on(engine::run_installed(config, auth, identity_path, &data)))
}

/// O programa aberto pela pessoa, sem instalação
fn run_agent(options: CliOptions) -> anyhow::Result<()> {
    let token = token(&options);
    // Só o arquivo do link se instala; com o token nas opções, quem abriu já sabe o que quer.
    let offer = token.is_some() && options.enrollment_token.is_none();
    let mut config = AgentConfig::from_env();
    if let Some(url) = options.server_url {
        config.server_url = url;
    }
    if let Some(fps) = options.target_fps {
        config.target_fps = fps;
    }
    if let Some(bitrate) = options.target_bitrate {
        config.target_bitrate = bitrate;
    }
    log::info!(
        "VeloDesk {} em {}, servidor {}",
        env!("CARGO_PKG_VERSION"),
        config.hostname,
        config.server_url
    );
    anyhow::ensure!(
        identity::is_safe_channel(&config.server_url),
        "Endereço recusado: {}. Use wss://; ws:// só vale para esta máquina.",
        config.server_url
    );
    let _privacy = PrivacyManager::new()?;

    let identity_path = identity::default_path()?;
    let Some(auth) = Authentication::choose(identity::load(&identity_path)?, token) else {
        anyhow::bail!("Terminal não cadastrado. Peça ao seu técnico o link de cadastro ou use --enroll <TOKEN>.");
    };

    let runtime = Runtime::new()?;
    runtime.block_on(engine::run(config, auth, identity_path, offer))?;
    // Uma leitura pendente do canal prenderia o fim do processo.
    runtime.shutdown_background();
    Ok(())
}
