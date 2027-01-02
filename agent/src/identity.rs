//! Identidade do terminal: token de cadastro recebido no link e credencial emitida pelo servidor.

use anyhow::Context;
use serde::{Deserialize, Serialize};
use std::fs::File;
use std::io::{ErrorKind, Write};
use std::path::{Path, PathBuf};
use tokio_tungstenite::tungstenite::http::Uri;

/// Tamanho fixo do token de cadastro (base32, ver `server/internal/auth/enrollment.go`)
const TOKEN_LEN: usize = 84;

/// Identidade persistida após o cadastro
#[derive(Clone, Serialize, Deserialize, PartialEq, Eq, Debug)]
pub struct DeviceIdentity {
    /// Token de cadastro que originou a credencial
    pub enrollment_token: String,
    /// Credencial `<device_id>.<segredo>` apresentada em toda conexão; vazia até o primeiro cadastro
    pub credential: String,
}

/// Como o terminal se apresenta ao abrir o `/ws`
#[derive(Clone, PartialEq, Eq, Debug)]
pub enum Authentication {
    /// Primeiro acesso, com o token de cadastro
    Enroll(String),
    /// Terminal já cadastrado
    Credential(String),
}

impl Authentication {
    /// Decide entre a identidade salva e o token recebido; um token novo refaz o cadastro.
    pub fn choose(stored: Option<DeviceIdentity>, token: Option<String>) -> Option<Self> {
        match (stored, token) {
            (Some(id), Some(token)) if token != id.enrollment_token => Some(Self::Enroll(token)),
            (Some(id), _) if id.credential.is_empty() => Some(Self::Enroll(id.enrollment_token)),
            (Some(id), _) => Some(Self::Credential(id.credential)),
            (None, token) => token.map(Self::Enroll),
        }
    }

    /// Valor do cabeçalho `Authorization`
    pub fn header(&self) -> String {
        match self {
            Self::Enroll(token) => format!("Enroll {token}"),
            Self::Credential(credential) => format!("Bearer {credential}"),
        }
    }
}

/// Extrai o token de `velodesk-<token>.exe`, tolerando sufixos do navegador como ` (1)`.
pub fn token_from_exe_name(exe: &Path) -> Option<String> {
    let name = exe.file_stem()?.to_str()?.to_ascii_lowercase();
    let token: String = name
        .strip_prefix("velodesk-")?
        .chars()
        .take_while(char::is_ascii_alphanumeric)
        .collect();
    (token.len() == TOKEN_LEN).then_some(token)
}

/// A identidade só pode trafegar com TLS ou dentro desta máquina
pub fn is_safe_channel(server_url: &str) -> bool {
    let Ok(uri) = server_url.parse::<Uri>() else {
        return false;
    };
    match uri.scheme_str() {
        Some("wss") => true,
        Some("ws") => matches!(uri.host(), Some("127.0.0.1" | "localhost" | "[::1]")),
        _ => false,
    }
}

/// Pasta no perfil do usuário, legível só por ele, `SYSTEM` e administradores
pub fn person_folder() -> anyhow::Result<PathBuf> {
    let base = std::env::var_os("LOCALAPPDATA").context("LOCALAPPDATA não definida")?;
    Ok(PathBuf::from(base).join("VeloDesk"))
}

/// Identidade de quem usa sem instalar
pub fn default_path() -> anyhow::Result<PathBuf> {
    Ok(person_folder()?.join("device.json"))
}

/// Lê a identidade salva; `None` se o terminal ainda não foi cadastrado
pub fn load(path: &Path) -> anyhow::Result<Option<DeviceIdentity>> {
    match std::fs::read(path) {
        Ok(raw) => serde_json::from_slice(&raw)
            .map(Some)
            .with_context(|| format!("{} está corrompido", path.display())),
        Err(e) if e.kind() == ErrorKind::NotFound => Ok(None),
        Err(e) => Err(e).with_context(|| format!("Falha ao ler {}", path.display())),
    }
}

/// Grava a identidade
pub fn save(path: &Path, identity: &DeviceIdentity) -> anyhow::Result<()> {
    if let Some(dir) = path.parent() {
        std::fs::create_dir_all(dir)?;
    }
    write_safely(path, &serde_json::to_vec(identity)?)
        .with_context(|| format!("Falha ao gravar {}", path.display()))
}

/// Grava de um jeito que uma queda de energia deixa o arquivo antigo ou o novo, nunca a metade
pub fn write_safely(path: &Path, bytes: &[u8]) -> std::io::Result<()> {
    let mut partial = path.as_os_str().to_owned();
    partial.push(".novo");
    let mut file = File::create(&partial)?;
    file.write_all(bytes)?;
    file.sync_all()?;
    drop(file);
    std::fs::rename(partial, path)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn token(c: char) -> String {
        c.to_string().repeat(84)
    }

    #[test]
    fn token_comes_from_the_downloaded_file_name() {
        let t = token('a');
        for name in [
            format!("velodesk-{t}.exe"),
            format!("velodesk-{t} (1).exe"),
            format!("VeloDesk-{t}.exe"),
        ] {
            let path = Path::new("C:\\Downloads").join(&name);
            assert_eq!(token_from_exe_name(&path), Some(t.clone()), "{name}");
        }
        for name in ["velodesk-agent.exe", "outro.exe", "velodesk-á.exe"] {
            assert_eq!(token_from_exe_name(Path::new(name)), None, "{name}");
        }
    }

    #[test]
    fn stored_credential_wins_until_a_new_token_arrives() {
        let stored = DeviceIdentity {
            enrollment_token: token('a'),
            credential: "id.segredo".into(),
        };
        let credential = Some(Authentication::Credential("id.segredo".into()));

        assert_eq!(
            Authentication::choose(Some(stored.clone()), None),
            credential
        );
        assert_eq!(
            Authentication::choose(Some(stored.clone()), Some(token('a'))),
            credential
        );
        assert_eq!(
            Authentication::choose(Some(stored), Some(token('b'))),
            Some(Authentication::Enroll(token('b')))
        );
        assert_eq!(Authentication::choose(None, None), None);
    }

    #[test]
    fn an_enrollment_without_credential_enrolls() {
        // O instalador grava o link; quem troca pela credencial é o motor, ao conectar.
        let waiting = DeviceIdentity {
            enrollment_token: token('a'),
            credential: String::new(),
        };
        assert_eq!(
            Authentication::choose(Some(waiting), None),
            Some(Authentication::Enroll(token('a')))
        );
    }

    #[test]
    fn identity_never_leaves_the_machine_without_tls() {
        for url in [
            "wss://suporte.exemplo.com/ws",
            "ws://127.0.0.1:8080/ws",
            "ws://localhost/ws",
            "ws://[::1]:8080/ws",
        ] {
            assert!(is_safe_channel(url), "{url}");
        }
        for url in [
            "ws://suporte.exemplo.com/ws",
            "ws://192.168.0.10:8080/ws",
            "ws://127.0.0.1@exemplo.com/ws",
            "ws://127.0.0.1.exemplo.com/ws",
            "http://127.0.0.1/ws",
            "",
        ] {
            assert!(!is_safe_channel(url), "{url}");
        }
    }

    #[test]
    fn identity_survives_restart() {
        let dir = std::env::temp_dir().join(format!("velodesk-identity-{}", std::process::id()));
        let path = dir.join("device.json");
        let identity = DeviceIdentity {
            enrollment_token: token('a'),
            credential: "id.segredo".into(),
        };

        assert_eq!(load(&path).unwrap(), None);
        save(&path, &identity).unwrap();
        assert_eq!(load(&path).unwrap(), Some(identity.clone()));
        save(&path, &identity).unwrap(); // por cima do que já existe
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 1, "sem sobras");
        std::fs::write(&path, "{").unwrap();
        assert!(load(&path).is_err());
        std::fs::remove_dir_all(dir).unwrap();
    }
}
