//! Configuração do Agente VeloDesk
//!
//! Gerencia parâmetros operacionais como endereço do servidor de sinalização,
//! credenciais, resolução, taxa de quadros (FPS) e taxa de bits alvo.

use std::env;

/// Servidor embutido na compilação (`VELODESK_SERVER_URL`), para um único executável assinado servir a todos
pub const DEFAULT_SERVER_URL: &str = match option_env!("VELODESK_SERVER_URL") {
    Some(url) => url,
    None => "ws://127.0.0.1:8080/ws",
};

/// Configuração operacional do agente VeloDesk
#[derive(Debug, Clone)]
pub struct AgentConfig {
    /// URL do servidor de sinalização (WebSocket, ex: ws://127.0.0.1:8080/ws)
    pub server_url: String,
    /// Nome de host da máquina remota
    pub hostname: String,
    /// Taxa de quadros por segundo alvo (padrão: 30)
    pub target_fps: u32,
    /// Taxa de bits alvo para o encoder H.264 em bps (padrão: 4_000_000 = 4 Mbps)
    pub target_bitrate: u32,
    /// Intervalo de heartbeat em segundos
    pub heartbeat_interval_secs: u64,
}

impl Default for AgentConfig {
    fn default() -> Self {
        Self {
            server_url: DEFAULT_SERVER_URL.to_string(),
            hostname: get_system_hostname(),
            target_fps: 30,
            target_bitrate: 4_000_000,
            heartbeat_interval_secs: 15,
        }
    }
}

impl AgentConfig {
    /// Carrega configuração a partir de argumentos de linha de comando ou variáveis de ambiente
    pub fn from_env() -> Self {
        let mut cfg = Self::default();

        if let Ok(val) = env::var("VELODESK_SERVER_URL") {
            if !val.trim().is_empty() {
                cfg.server_url = val;
            }
        }

        if let Ok(val) = env::var("VELODESK_FPS") {
            if let Ok(fps) = val.parse::<u32>() {
                if fps > 0 && fps <= 144 {
                    cfg.target_fps = fps;
                }
            }
        }

        if let Ok(val) = env::var("VELODESK_BITRATE") {
            if let Ok(br) = val.parse::<u32>() {
                if br >= 500_000 {
                    cfg.target_bitrate = br;
                }
            }
        }

        cfg
    }
}

/// Obtém o hostname do sistema ou um valor fallback
fn get_system_hostname() -> String {
    env::var("COMPUTERNAME")
        .or_else(|_| env::var("HOSTNAME"))
        .unwrap_or_else(|_| "VeloDesk-Host".to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_default_config() {
        let cfg = AgentConfig::default();
        assert_eq!(cfg.target_fps, 30);
        assert_eq!(cfg.target_bitrate, 4_000_000);
        assert_eq!(cfg.heartbeat_interval_secs, 15);
    }
}
