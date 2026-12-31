//! Diagnóstico do Windows que o operador master leva ao Claude. Só lê, nunca altera.

use anyhow::{ensure, Context};
use std::path::PathBuf;
use std::process::Stdio;
use std::time::Duration;
use tokio::process::Command;
use windows::Win32::System::Threading::CREATE_NO_WINDOW;

const SCRIPT: &str = include_str!("diagnostics.ps1");
const TIMEOUT: Duration = Duration::from_secs(30);

/// Coleta sistema, discos, serviços parados, erros recentes e rede
pub async fn diagnose() -> anyhow::Result<String> {
    // Caminho completo: um "powershell.exe" na pasta do agente não pode ser executado no lugar.
    let windows = std::env::var_os("SystemRoot").map_or(r"C:\Windows".into(), PathBuf::from);
    let shell = windows.join(r"System32\WindowsPowerShell\v1.0\powershell.exe");
    let run = Command::new(shell)
        .args(["-NoProfile", "-NonInteractive", "-Command", SCRIPT])
        .stdin(Stdio::null())
        .creation_flags(CREATE_NO_WINDOW.0)
        .kill_on_drop(true)
        .output();
    let output = tokio::time::timeout(TIMEOUT, run)
        .await
        .context("o Windows demorou demais para responder")??;
    let report = String::from_utf8_lossy(&output.stdout).trim().to_string();
    ensure!(!report.is_empty(), "o PowerShell não devolveu nada");
    Ok(report)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn the_report_covers_what_support_asks_first() {
        let report = diagnose().await.unwrap();
        let sections: Vec<&str> = report.split("## ").skip(1).collect();
        let titles: Vec<&str> = sections.iter().filter_map(|s| s.lines().next()).collect();
        assert_eq!(
            titles,
            [
                "Sistema",
                "Discos",
                "Serviços automáticos parados",
                "Erros das últimas 24 horas",
                "Rede"
            ],
            "{report}"
        );
        for section in &sections {
            assert!(section.trim().lines().count() > 1, "vazia: {section}");
            assert!(!section.contains("Não foi possível ler"), "{section}");
        }
        assert!(sections[0].contains("Windows"), "{report}");
        assert!(sections[1].contains("GB livres de"), "{report}");
    }
}
