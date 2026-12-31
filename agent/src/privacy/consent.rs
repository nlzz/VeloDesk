//! Permissão local: nenhuma sessão abre sem um código que o cliente gerou neste computador.

use rand_core::{OsRng, RngCore};
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};
use tokio::sync::Notify;

/// Tempo que o cliente tem para informar o código ao técnico
pub const CODE_TTL: Duration = Duration::from_secs(300);
const MAX_WRONG_CODES: u8 = 5;

/// Situação do acesso remoto neste computador
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Access {
    /// Ninguém entra
    Closed,
    /// O cliente permitiu um acesso e o código ainda não foi usado
    Waiting {
        code: String,
        expires_at: Instant,
        wrong_codes: u8,
    },
    /// Um técnico está em atendimento
    Active {
        operator: String,
        since: Instant,
        /// A tela e o diagnóstico deste atendimento já foram levados ao Claude
        shared: bool,
    },
}

struct State {
    access: Access,
    connection: String,
}

/// Decide quem entra. Compartilhado entre a janela do cliente e a sinalização.
pub struct ConsentGate {
    state: Mutex<State>,
    /// Avisa a sinalização de que o cliente encerrou o atendimento
    pub ended_by_client: Notify,
}

impl ConsentGate {
    /// Começa fechado
    pub fn new() -> Self {
        Self {
            state: Mutex::new(State {
                access: Access::Closed,
                connection: String::new(),
            }),
            ended_by_client: Notify::new(),
        }
    }

    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Trava o estado e fecha a permissão se o código já venceu
    fn lock_at(&self, now: Instant) -> MutexGuard<'_, State> {
        let mut state = self.lock();
        if matches!(state.access, Access::Waiting { expires_at, .. } if now >= expires_at) {
            state.access = Access::Closed;
        }
        state
    }

    /// Situação atual, já descontado o código vencido
    pub fn access(&self, now: Instant) -> Access {
        self.lock_at(now).access.clone()
    }

    /// O cliente clicou em permitir: gera um código para um único atendimento
    pub fn allow(&self, now: Instant) {
        let mut state = self.lock();
        if !matches!(state.access, Access::Active { .. }) {
            state.access = Access::Waiting {
                code: format!("{:06}", OsRng.next_u64() % 1_000_000),
                expires_at: now + CODE_TTL,
                wrong_codes: 0,
            };
        }
    }

    /// O cliente cancelou a permissão ou encerrou o atendimento
    pub fn close(&self) {
        let previous = std::mem::replace(&mut self.lock().access, Access::Closed);
        if matches!(previous, Access::Active { .. }) {
            self.ended_by_client.notify_one();
        }
    }

    /// O técnico apresentou um código. O erro é o motivo enviado ao servidor.
    pub fn approve(&self, operator: &str, code: &str, now: Instant) -> Result<(), &'static str> {
        let mut state = self.lock_at(now);
        match &mut state.access {
            Access::Closed => return Err("closed"),
            Access::Active { .. } => return Err("busy"),
            Access::Waiting {
                code: expected,
                wrong_codes,
                ..
            } if expected != code => {
                *wrong_codes += 1;
                // Bloqueia a força bruta: um novo código exige outro clique do cliente.
                if *wrong_codes >= MAX_WRONG_CODES {
                    state.access = Access::Closed;
                }
                return Err("invalid_code");
            }
            Access::Waiting { .. } => {}
        }
        state.access = Access::Active {
            operator: operator.to_string(),
            since: now,
            shared: false,
        };
        Ok(())
    }

    /// Avisa o cliente de que a tela e o diagnóstico vão para o Claude, até o fim do atendimento.
    /// Devolve `false` se não há atendimento.
    pub fn share(&self) -> bool {
        match &mut self.lock().access {
            Access::Active { shared, .. } => {
                *shared = true;
                true
            }
            _ => false,
        }
    }

    /// O atendimento terminou por outro motivo; uma permissão ainda não usada continua valendo
    pub fn session_ended(&self) {
        let mut state = self.lock();
        if matches!(state.access, Access::Active { .. }) {
            state.access = Access::Closed;
        }
    }

    /// Texto sobre a conexão com o servidor, exibido na janela
    pub fn connection(&self) -> String {
        self.lock().connection.clone()
    }

    /// Atualiza o texto sobre a conexão com o servidor
    pub fn set_connection(&self, text: impl Into<String>) {
        self.lock().connection = text.into();
    }
}

impl Default for ConsentGate {
    fn default() -> Self {
        Self::new()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn allowed(gate: &ConsentGate, now: Instant) -> String {
        gate.allow(now);
        match gate.access(now) {
            Access::Waiting { code, .. } => code,
            other => panic!("esperava um código, obteve {other:?}"),
        }
    }

    fn wrong(code: &str) -> &'static str {
        if code == "000000" {
            "000001"
        } else {
            "000000"
        }
    }

    #[test]
    fn a_session_needs_the_code_the_client_generated() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        assert_eq!(gate.approve("Ana", "", now), Err("closed"));

        let code = allowed(&gate, now);
        assert!(code.len() == 6 && code.bytes().all(|b| b.is_ascii_digit()));
        assert_eq!(gate.approve("Ana", wrong(&code), now), Err("invalid_code"));
        assert_eq!(gate.approve("Ana", &code, now), Ok(()));
        let active = Access::Active {
            operator: "Ana".into(),
            since: now,
            shared: false,
        };
        assert_eq!(gate.access(now), active);

        // Durante o atendimento ninguém mais entra, nem com uma permissão nova.
        assert_eq!(gate.approve("Bia", &code, now), Err("busy"));
        gate.allow(now);
        assert_eq!(gate.access(now), active);
    }

    #[test]
    fn a_code_works_only_once() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let code = allowed(&gate, now);
        assert_eq!(gate.approve("Ana", &code, now), Ok(()));
        gate.session_ended();
        assert_eq!(gate.access(now), Access::Closed);
        assert_eq!(gate.approve("Ana", &code, now), Err("closed"));
    }

    #[test]
    fn sharing_is_shown_only_during_the_session_it_happened_in() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let shared = |gate: &ConsentGate| matches!(gate.access(now), Access::Active { shared, .. } if shared);
        assert!(!gate.share(), "sem atendimento não há o que levar");
        let code = allowed(&gate, now);
        assert!(!gate.share(), "permitir ainda não é ser acessado");
        gate.approve("Ana", &code, now).unwrap();
        assert!(!shared(&gate));
        assert!(gate.share());
        assert!(shared(&gate));

        gate.session_ended();
        let code = allowed(&gate, now);
        gate.approve("Bia", &code, now).unwrap();
        assert!(!shared(&gate), "o aviso é de outro atendimento");
    }

    #[test]
    fn an_unused_code_expires() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let code = allowed(&gate, now);
        assert_eq!(gate.approve("Ana", &code, now + CODE_TTL), Err("closed"));
        assert_eq!(gate.access(now), Access::Closed);
    }

    #[test]
    fn five_wrong_codes_revoke_the_permission() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let code = allowed(&gate, now);
        for _ in 0..5 {
            assert_eq!(gate.approve("Ana", wrong(&code), now), Err("invalid_code"));
        }
        assert_eq!(gate.approve("Ana", &code, now), Err("closed"));
    }

    #[tokio::test]
    async fn the_client_can_cancel_or_end_at_any_time() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let short = Duration::from_millis(50);
        let code = allowed(&gate, now);
        gate.close();
        assert_eq!(gate.approve("Ana", &code, now), Err("closed"));
        let idle = tokio::time::timeout(short, gate.ended_by_client.notified()).await;
        assert!(idle.is_err(), "cancelar um código não encerra atendimento");

        let code = allowed(&gate, now);
        assert_eq!(gate.approve("Ana", &code, now), Ok(()));
        gate.close();
        assert_eq!(gate.access(now), Access::Closed);
        let ended = tokio::time::timeout(short, gate.ended_by_client.notified()).await;
        assert!(ended.is_ok(), "a sinalização precisa ser avisada");
    }

    #[test]
    fn the_end_of_a_session_keeps_a_new_permission() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let code = allowed(&gate, now);
        gate.session_ended();
        assert_eq!(gate.approve("Ana", &code, now), Ok(()));
    }
}
