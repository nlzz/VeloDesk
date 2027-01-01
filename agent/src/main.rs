//! Ponto de Entrada do Host Agent do VeloDesk (`velodesk-agent`).
//!
//! Inicializa subsistemas de captura DXGI, encoder H.264 MFT,
//! injeção de inputs, cliente de sinalização WebRTC, gestão do Windows Service
//! e suporte completo a UAC e Acesso Autônomo (Argon2id).

pub mod capture;
pub mod cli;
pub mod config;
pub mod encoder;
pub mod helpdesk;
pub mod identity;
pub mod input;
pub mod overlay;
pub mod privacy;
pub mod protocol;
pub mod service;
pub mod signaling;
pub mod webrtc_session;

use cli::{parse_cli_args, print_help, CliCommand};
use config::AgentConfig;
use helpdesk::{capture_desktop_screenshot, SystemTrayController, TrayCommand};
use identity::Authentication;
use overlay::read_overlay_from_file;
use privacy::{ConsentGate, PrivacyManager};
use service::{
    calculate_sha256, hash_password_argon2, install_service, load_service_config, run_service,
    save_service_config, start_service, status_service, stop_service, uninstall_service,
};
use signaling::SignalingClient;
use std::env;
use std::sync::Arc;

#[tokio::main]
async fn main() -> anyhow::Result<()> {
    // Inicializa o logger formatado
    env_logger::Builder::from_env(env_logger::Env::default().default_filter_or("info"))
        .format_timestamp_millis()
        .init();

    // Processa os argumentos da linha de comando
    let cli_opts = parse_cli_args(env::args())?;

    // Despacha comandos de gestão do Windows Service ou Help
    match cli_opts.command {
        CliCommand::PrintHelp => {
            print_help();
            return Ok(());
        }
        CliCommand::PrintVersion => {
            println!("{}", env!("CARGO_PKG_VERSION"));
            return Ok(());
        }
        CliCommand::InstallService => {
            println!("Instalando VeloDeskAgent como Windows Service (AutoStart)...");
            install_service()?;
            println!("Serviço instalado com sucesso!");
            return Ok(());
        }
        CliCommand::UninstallService => {
            println!("Desinstalando VeloDeskAgent do Windows Service Control Manager...");
            uninstall_service()?;
            println!("Serviço removido com sucesso.");
            return Ok(());
        }
        CliCommand::StartService => {
            println!("Iniciando serviço VeloDeskAgent...");
            start_service()?;
            println!("Serviço iniciado com sucesso.");
            return Ok(());
        }
        CliCommand::StopService => {
            println!("Enviando sinal de parada para VeloDeskAgent...");
            stop_service()?;
            println!("Serviço finalizado com sucesso.");
            return Ok(());
        }
        CliCommand::StatusService => {
            let status = status_service()?;
            println!("=== Status do Serviço VeloDesk ===");
            println!("{status}");
            return Ok(());
        }
        CliCommand::RunAsService => {
            log::info!("[Agent] Executando em modo Windows Service (Session 0)...");
            run_service()?;
            return Ok(());
        }
        CliCommand::SetPassword(new_password) => {
            println!("Derivando hash de chave permanente via Argon2id...");
            let argon2_hash = hash_password_argon2(&new_password)?;
            let sha256_hash = calculate_sha256(&new_password);

            let mut cfg = load_service_config(None).unwrap_or_default();
            cfg.password_hash_argon2 = argon2_hash;
            cfg.auth_token_sha256 = sha256_hash;
            cfg.unattended_enabled = true;

            let path = save_service_config(&cfg, None)?;
            println!("Senha permanente para acesso autônomo configurada com sucesso!");
            println!("Armazenamento seguro persistido em: {}", path.display());
            return Ok(());
        }
        CliCommand::RequestSupport => {
            println!("Capturando tela do usuário para abertura de chamado...");
            let screenshot = capture_desktop_screenshot()?;
            println!(
                "Print da tela capturado com sucesso (tamanho: {} bytes).",
                screenshot.len()
            );
            println!("Chamado pronto para envio à central de suporte.");
            return Ok(());
        }
        CliCommand::InspectOverlay => {
            let current_exe = env::current_exe()?;
            match read_overlay_from_file(&current_exe)? {
                Some(meta) => {
                    println!("=== Metadados PE Overlay Detectados ===");
                    println!("Tenant ID   : {}", meta.tenant_id);
                    println!("Tenant Slug : {}", meta.tenant_slug);
                    println!("Tenant Name : {}", meta.tenant_name);
                    println!("Server URL  : {}", meta.server_url);
                }
                None => {
                    println!("Nenhum metadado de Overlay detectado neste executável.");
                }
            }
            return Ok(());
        }
        CliCommand::RunAgent | CliCommand::RunTray => {
            // Continua para inicialização do agente interativo ou modo tray
        }
    }

    log::info!("============================================================");
    log::info!(
        "  VeloDesk Host Agent v{} (Rust)",
        env!("CARGO_PKG_VERSION")
    );
    log::info!("  Acesso e Suporte Remoto de Alta Performance");
    log::info!("  Captura: DXGI Desktop Duplication");
    log::info!("  Encoder: Windows Media Foundation (MFT) H.264");
    log::info!("  Transporte: WebRTC P2P (DTLS-SRTP) com Fallback Coturn");
    log::info!("  UAC & Secure Desktop: Suportado via Session Injection");
    log::info!("============================================================");

    let mut config = AgentConfig::from_env();

    // 1. Verifica metadados embutidos no binário via PE Overlay (White-Label)
    let mut tenant_name = "VeloDesk Enterprise".to_string();
    if let Ok(exe_path) = env::current_exe() {
        if let Ok(Some(overlay)) = read_overlay_from_file(&exe_path) {
            log::info!(
                "[Overlay] Metadados Enterprise detectados via PE Overlay: Tenant '{}' ({})",
                overlay.tenant_name,
                overlay.tenant_slug
            );
            config.server_url = overlay.server_url;
            tenant_name = overlay.tenant_name;
        }
    }

    // Sobrescreve com argumentos explícitos de CLI se fornecidos
    if let Some(srv) = cli_opts.server_url {
        config.server_url = srv;
    }
    if let Some(fps) = cli_opts.target_fps {
        config.target_fps = fps;
    }
    if let Some(br) = cli_opts.target_bitrate {
        config.target_bitrate = br;
    }

    if let Some(ref d) = cli_opts.desktop {
        log::info!("[Agent] Executando associado ao Desktop Win32: '{}'", d);
    }
    if cli_opts.is_interactive {
        log::info!("[Agent] Modo Interativo ativo (Console Session).");
    }

    // 2. Inicializa Salvaguardas Mandatórias LGPD & Quarentena AMSI
    let _privacy = PrivacyManager::new()?;

    // 3. Inicia System Tray se solicitado ou modo interativo
    let _tray_controller = if cli_opts.command == CliCommand::RunTray {
        let tray = SystemTrayController::new(&tenant_name);
        tray.start(|cmd| match cmd {
            TrayCommand::RequestSupport => {
                log::info!("[Tray] Usuário solicitou suporte via bandeja.");
            }
            TrayCommand::CheckStatus => {
                log::info!("[Tray] Verificação de status do agente.");
            }
            TrayCommand::EndSession => {
                log::warn!("[Tray] Encerramento imediato de sessão solicitado pelo cliente.");
            }
            TrayCommand::Exit => {
                log::info!("[Tray] Finalização do Tray.");
            }
        });
        Some(tray)
    } else {
        None
    };

    log::info!("[Agent] Hostname: {}", config.hostname);
    log::info!("[Agent] Servidor de Sinalização: {}", config.server_url);
    log::info!(
        "[Agent] Meta de Vídeo: {} FPS @ {} kbps",
        config.target_fps,
        config.target_bitrate / 1000
    );

    anyhow::ensure!(
        identity::is_safe_channel(&config.server_url),
        "Endereço recusado: {}. Use wss://; ws:// só vale para esta máquina.",
        config.server_url
    );
    let identity_path = identity::default_path()?;
    let token = cli_opts
        .enrollment_token
        .or_else(|| identity::token_from_exe_name(&env::current_exe().ok()?));
    let Some(auth) = Authentication::choose(identity::load(&identity_path)?, token) else {
        anyhow::bail!("Terminal não cadastrado. Peça ao seu técnico o link de cadastro ou use --enroll <TOKEN>.");
    };

    let gate = Arc::new(ConsentGate::new());
    let mut client = SignalingClient::new(config, auth, identity_path, Arc::clone(&gate));

    // Sem a janela o cliente não teria como permitir nem encerrar: fechá-la encerra o agente.
    let (window_closed_tx, window_closed) = tokio::sync::oneshot::channel();
    std::thread::spawn(move || window_closed_tx.send(privacy::window::run(gate)));

    tokio::select! {
        _ = client.run() => {},
        result = window_closed => {
            result??;
            log::info!("[Agent] Janela fechada pelo cliente. Encerrando agente...");
        }
        _ = tokio::signal::ctrl_c() => {
            log::info!("[Agent] Sinal de interrupção (Ctrl+C) recebido. Encerrando agente...");
        }
    }

    log::info!("[Agent] VeloDesk Host Agent finalizado com sucesso.");
    Ok(())
}
