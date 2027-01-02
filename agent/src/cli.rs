//! Opções da linha de comando.

/// O que o programa vai ser desta vez
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub enum CliCommand {
    /// Aberto pela pessoa, com dois cliques ou pelo link
    #[default]
    RunAgent,
    /// A janela do cliente, aberta pelo motor e ligada a ele pela entrada e pela saída padrão
    RunWindow {
        installed: bool,
    },
    /// Instala neste computador; precisa de administrador
    Install,
    /// Retira a instalação; sem administrador, confirma com a pessoa e pede a permissão
    Uninstall,
    /// O serviço, aberto pelo Windows
    RunService,
    /// O motor instalado, aberto pelo serviço
    RunEngine,
    /// Troca a versão instalada e volta atrás se a nova não funcionar; aberto pelo serviço
    Swap {
        version: String,
    },
    /// Captura a tela e diz se deu certo
    RequestSupport,
    PrintHelp,
    /// Só o número da versão, lido pela ferramenta que assina
    PrintVersion,
}

/// Opções extraídas da linha de comando
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct CliOptions {
    pub command: CliCommand,
    /// Endereço do servidor; só vale sem instalação
    pub server_url: Option<String>,
    /// Token de cadastro (normalmente vem no nome do executável)
    pub enrollment_token: Option<String>,
    /// Cadastro de quem já usava sem instalar, para a instalação aproveitar
    pub identity: Option<String>,
    pub target_fps: Option<u32>,
    pub target_bitrate: Option<u32>,
}

/// Lê os argumentos, o primeiro sendo o nome do executável. Opção desconhecida é ignorada.
pub fn parse_cli_args<I, T>(args: I) -> anyhow::Result<CliOptions>
where
    I: IntoIterator<Item = T>,
    T: AsRef<str>,
{
    let mut options = CliOptions::default();
    let mut args = args.into_iter().skip(1).map(|arg| arg.as_ref().to_string());
    while let Some(arg) = args.next() {
        let mut value = || {
            args.next()
                .ok_or_else(|| anyhow::anyhow!("A opção {arg} precisa de um valor."))
        };
        match arg.as_str() {
            "--window" => options.command = CliCommand::RunWindow { installed: false },
            "--window-installed" => options.command = CliCommand::RunWindow { installed: true },
            "--install" => options.command = CliCommand::Install,
            "--uninstall" => options.command = CliCommand::Uninstall,
            "--identity" => options.identity = Some(value()?),
            "--service" => options.command = CliCommand::RunService,
            "--engine" => options.command = CliCommand::RunEngine,
            "--swap" => options.command = CliCommand::Swap { version: value()? },
            "--request-support" => options.command = CliCommand::RequestSupport,
            "--help" | "-h" => options.command = CliCommand::PrintHelp,
            "--version" => options.command = CliCommand::PrintVersion,
            "--server" | "-s" => options.server_url = Some(value()?),
            "--enroll" => options.enrollment_token = Some(value()?),
            "--fps" => options.target_fps = Some(value()?.parse()?),
            "--bitrate" => options.target_bitrate = Some(value()?.parse()?),
            _ => {}
        }
    }
    Ok(options)
}

/// Opções que uma pessoa pode querer usar
pub fn print_help() {
    println!(
        "VeloDesk {}

Uso: velodesk-agent [opções]

  --install           Instala com o link deste arquivo; precisa de administrador
  --uninstall         Retira o VeloDesk deste computador
  --server, -s <URL>  Endereço do servidor; só vale sem instalação
  --enroll <TOKEN>    Cadastra este computador com o token do painel
  --fps <NUM>         Quadros por segundo (padrão: 30)
  --bitrate <NUM>     Bits por segundo do vídeo (padrão: 4000000)
  --version           Escreve só o número da versão
  --help, -h          Mostra esta ajuda",
        env!("CARGO_PKG_VERSION")
    );
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn options_are_read_in_any_order() {
        let command = |arg| parse_cli_args(["velodesk-agent", arg]).unwrap().command;
        assert_eq!(command("--service"), CliCommand::RunService);
        assert_eq!(command("--engine"), CliCommand::RunEngine);
        assert_eq!(
            command("--window-installed"),
            CliCommand::RunWindow { installed: true }
        );
        assert_eq!(command("--uninstall"), CliCommand::Uninstall);
        assert_eq!(command("--help"), CliCommand::PrintHelp);
        assert_eq!(command("--version"), CliCommand::PrintVersion);
        // Saiu por segurança: registrava como serviço o arquivo de qualquer pasta.
        assert_eq!(command("--install-service"), CliCommand::RunAgent);

        let install = ["velodesk-agent", "--install", "--identity", "C:\\a b\\x"];
        let install = parse_cli_args(install).unwrap();
        assert_eq!(install.command, CliCommand::Install);
        assert_eq!(install.identity.as_deref(), Some("C:\\a b\\x"));

        let opts = parse_cli_args([
            "velodesk-agent",
            "--server",
            "wss://signaling.velodesk.com/ws",
            "--enroll",
            "abc234",
            "--fps",
            "120",
            "--bitrate",
            "6000000",
        ])
        .unwrap();
        assert_eq!(
            opts,
            CliOptions {
                command: CliCommand::RunAgent,
                server_url: Some("wss://signaling.velodesk.com/ws".into()),
                enrollment_token: Some("abc234".into()),
                target_fps: Some(120),
                target_bitrate: Some(6_000_000),
                ..CliOptions::default()
            }
        );
        assert!(parse_cli_args(["velodesk-agent", "--fps", "muitos"]).is_err());
        assert!(parse_cli_args(["velodesk-agent", "--enroll"]).is_err());
    }

    #[test]
    fn the_file_properties_show_the_same_version() {
        let version = env!("CARGO_PKG_VERSION");
        let source = include_str!("../assets/velodesk.rc");
        let numbers = format!("{},0", version.replace('.', ","));
        assert!(source.contains(&format!("FILEVERSION {numbers}")));
        assert!(source.contains(&format!("PRODUCTVERSION {numbers}")));
        assert_eq!(source.matches(&format!("\"{version}\"")).count(), 2);
        let wide: Vec<u8> = version.encode_utf16().flat_map(u16::to_le_bytes).collect();
        let compiled = include_bytes!("../assets/velodesk.res.o");
        assert!(
            compiled.windows(wide.len()).any(|part| part == wide),
            "recompile velodesk.rc com o windres"
        );
    }
}
