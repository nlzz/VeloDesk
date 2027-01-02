//! Permissão local: nenhuma sessão abre sem um código que o cliente gerou neste computador.

use rand_core::{OsRng, RngCore};
use std::sync::{Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};
use tokio::sync::Notify;

/// Tempo que o cliente tem para informar o código ao técnico
pub const CODE_TTL: Duration = Duration::from_secs(300);
const MAX_WRONG_CODES: u8 = 5;
/// Uma troca de versão que não aconteceu devolve o botão depois disto
const UPDATE_TTL: Duration = Duration::from_secs(180);
/// O Windows encerra à força quem demora a responder ao desligamento
const GOODBYE_WAIT: Duration = Duration::from_secs(2);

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

/// Pedido de ajuda que o cliente escreveu na janela. Não abre acesso nenhum.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub enum Support {
    #[default]
    None,
    /// O texto ainda sem resposta do servidor
    Sending(String),
    Sent,
    /// Não entrou na fila, e por quê
    Refused(String),
}

struct State {
    access: Access,
    support: Support,
    support_enabled: bool,
    connection: String,
    agent_id: String,
    goodbye: Option<&'static str>,
    /// A pessoa ainda não escolheu entre instalar e usar sem instalar
    offering: bool,
    refused: bool,
    company: String,
    window_in_use: bool,
    /// Trocando de versão: até lá, ninguém gera código
    updating_until: Option<Instant>,
}

/// Decide quem entra. Compartilhado entre a janela do cliente e a sinalização.
pub struct ConsentGate {
    state: Mutex<State>,
    /// Avisa a sinalização de que o cliente encerrou o atendimento
    pub ended_by_client: Notify,
    /// Avisa a sinalização de que há um pedido de ajuda a enviar
    pub support_asked: Notify,
    /// Avisa a sinalização de que há uma despedida a enviar
    pub leaving: Notify,
    /// O computador acordou: vale tentar conectar agora
    pub back: Notify,
    said_goodbye: Condvar,
    chosen: Notify,
}

impl ConsentGate {
    /// Começa fechado
    pub fn new() -> Self {
        Self {
            state: Mutex::new(State {
                access: Access::Closed,
                support: Support::None,
                support_enabled: false,
                connection: String::new(),
                agent_id: String::new(),
                goodbye: None,
                offering: false,
                refused: false,
                company: String::new(),
                window_in_use: false,
                updating_until: None,
            }),
            ended_by_client: Notify::new(),
            support_asked: Notify::new(),
            leaving: Notify::new(),
            back: Notify::new(),
            said_goodbye: Condvar::new(),
            chosen: Notify::new(),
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
        let updating = state.updating_until.is_some_and(|end| now < end);
        if !updating && !matches!(state.access, Access::Active { .. }) {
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
        state.support = Support::None;
        Ok(())
    }

    /// Situação do pedido de ajuda
    pub fn support(&self) -> Support {
        self.lock().support.clone()
    }

    /// A empresa usa o botão "Chamar o suporte"; não, até o servidor confirmar
    pub fn support_enabled(&self) -> bool {
        self.lock().support_enabled
    }

    pub fn set_support_enabled(&self, enabled: bool) {
        self.lock().support_enabled = enabled;
    }

    /// O cliente pediu ajuda; sem conexão, o pedido sai quando ela voltar
    pub fn ask_support(&self, description: String) {
        self.lock().support = Support::Sending(description);
        self.support_asked.notify_one();
    }

    /// O servidor respondeu ao pedido; `refusal` é o motivo de não ter entrado na fila
    pub fn support_answered(&self, refusal: Option<String>) {
        let mut state = self.lock();
        if matches!(state.support, Support::Sending(_)) {
            state.support = refusal.map_or(Support::Sent, Support::Refused);
        }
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

    /// ID deste computador; vazio enquanto não há conexão com o servidor
    pub fn agent_id(&self) -> String {
        self.lock().agent_id.clone()
    }

    /// Sem conexão: `text` diz por quê
    pub fn set_connection(&self, text: impl Into<String>) {
        let mut state = self.lock();
        state.connection = text.into();
        state.agent_id.clear();
        state.refused = false;
    }

    /// O servidor não reconhece o cadastro deste computador
    pub fn refuse(&self, text: &str) {
        let mut state = self.lock();
        state.connection = text.into();
        state.agent_id.clear();
        state.refused = true;
    }

    pub fn refused(&self) -> bool {
        self.lock().refused
    }

    /// Empresa que dá o suporte; vazio até o servidor dizer
    pub fn company(&self) -> String {
        self.lock().company.clone()
    }

    pub fn set_company(&self, name: String) {
        self.lock().company = name;
    }

    /// Conectado ao servidor como `agent_id`
    pub fn set_online(&self, agent_id: String) {
        let mut state = self.lock();
        state.connection = format!("ID deste computador: {agent_id}");
        state.agent_id = agent_id;
    }
}

/// Troca de versão: só quando não atrapalha ninguém
impl ConsentGate {
    /// A pessoa está com a janela na frente
    pub fn set_window_in_use(&self, in_use: bool) {
        self.lock().window_in_use = in_use;
    }

    /// Reserva o computador para a troca. No mesmo instante, "Permitir acesso" se desliga: um código
    /// gerado agora morreria com esta versão.
    pub fn begin_update(&self, now: Instant) -> bool {
        let mut state = self.lock_at(now);
        let free = state.access == Access::Closed
            && !matches!(state.support, Support::Sending(_))
            && !state.window_in_use;
        if free {
            state.updating_until = Some(now + UPDATE_TTL);
        }
        free
    }

    pub fn updating(&self, now: Instant) -> bool {
        self.lock().updating_until.is_some_and(|end| now < end)
    }
}

/// Primeira tela: nada se conecta antes de a pessoa escolher
impl ConsentGate {
    pub fn offer_install(&self) {
        self.lock().offering = true;
    }

    pub fn offering(&self) -> bool {
        self.lock().offering
    }

    /// A pessoa quer usar sem instalar
    pub fn use_here(&self) {
        self.lock().offering = false;
        self.chosen.notify_one();
    }

    /// Espera a escolha, se houver uma a fazer
    pub async fn in_use(&self) {
        while self.offering() {
            self.chosen.notified().await;
        }
    }
}

/// Despedida: o servidor fica sabendo por que este computador vai sumir
impl ConsentGate {
    /// O programa vai cair por `reason`. Só volta depois do aviso enviado, ou de 2 segundos.
    pub fn leave(&self, reason: &'static str) {
        let mut state = self.lock();
        if state.agent_id.is_empty() {
            return; // sem conexão, não há a quem avisar
        }
        state.goodbye = Some(reason);
        self.leaving.notify_one();
        let (mut state, _) = self
            .said_goodbye
            .wait_timeout_while(state, GOODBYE_WAIT, |state| state.goodbye.is_some())
            .unwrap_or_else(PoisonError::into_inner);
        state.goodbye = None;
    }

    /// Motivo a enviar, se ainda houver alguém esperando o envio
    pub fn goodbye(&self) -> Option<&'static str> {
        self.lock().goodbye
    }

    /// A despedida foi enviada e a conexão acabou
    pub fn gone(&self) {
        let mut state = self.lock();
        state.goodbye = None;
        state.agent_id.clear();
        self.said_goodbye.notify_all();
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
    fn a_support_request_waits_for_the_server_and_ends_with_the_visit() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        gate.support_answered(None);
        assert_eq!(gate.support(), Support::None, "ninguém pediu nada");

        gate.ask_support("Sem internet".into());
        assert_eq!(gate.support(), Support::Sending("Sem internet".into()));
        gate.support_answered(Some("fila cheia".into()));
        assert_eq!(gate.support(), Support::Refused("fila cheia".into()));

        gate.ask_support("Sem internet".into());
        gate.support_answered(None);
        assert_eq!(gate.support(), Support::Sent);
        gate.support_answered(Some("resposta repetida".into()));
        assert_eq!(gate.support(), Support::Sent);
        assert_eq!(
            gate.access(now),
            Access::Closed,
            "pedir ajuda não abre acesso"
        );

        let code = allowed(&gate, now);
        gate.approve("Ana", &code, now).unwrap();
        assert_eq!(gate.support(), Support::None, "o técnico chegou");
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
    fn goodbye_waits_for_the_signaling_but_not_forever() {
        let gate = ConsentGate::new();
        let start = Instant::now();
        gate.leave("closed");
        assert!(start.elapsed() < Duration::from_millis(100), "sem conexão");
        assert_eq!(gate.goodbye(), None);

        gate.set_online("111-222-333".into());
        std::thread::scope(|scope| {
            scope.spawn(|| {
                while gate.goodbye() != Some("suspend") {
                    std::thread::sleep(Duration::from_millis(5));
                }
                gate.gone();
            });
            gate.leave("suspend");
        });
        assert!(start.elapsed() < GOODBYE_WAIT, "esperou mais que o envio");
        // O Windows às vezes repete o aviso; a segunda vez não pode prender a janela.
        let again = Instant::now();
        gate.leave("suspend");
        assert!(again.elapsed() < Duration::from_millis(100));

        gate.set_online("111-222-333".into());
        let stuck = Instant::now();
        gate.leave("shutdown");
        assert!((GOODBYE_WAIT..GOODBYE_WAIT * 2).contains(&stuck.elapsed()));
        assert_eq!(gate.goodbye(), None, "atrasada, a despedida seria mentira");
    }

    #[test]
    fn updating_waits_for_the_person() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let code = allowed(&gate, now);
        assert!(!gate.begin_update(now), "há um código na tela");
        gate.approve("Ana", &code, now).unwrap();
        assert!(!gate.begin_update(now), "há um atendimento");
        gate.session_ended();
        gate.ask_support("Sem internet".into());
        assert!(!gate.begin_update(now), "há um pedido sendo enviado");
        gate.support_answered(None);
        gate.set_window_in_use(true);
        assert!(!gate.begin_update(now), "a pessoa está na janela");
        gate.set_window_in_use(false);
        assert!(!gate.updating(now), "esperar não desliga o botão");
        assert!(gate.begin_update(now));

        let forgotten = ConsentGate::new();
        allowed(&forgotten, now);
        assert!(forgotten.begin_update(now + CODE_TTL), "o código venceu");
    }

    #[test]
    fn no_code_is_born_during_an_update() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        assert!(gate.begin_update(now));
        gate.allow(now + Duration::from_secs(1));
        assert_eq!(gate.access(now), Access::Closed);
        assert!(gate.updating(now));
    }

    #[test]
    fn a_stuck_update_gives_the_button_back() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        assert!(gate.begin_update(now));
        let almost = now + Duration::from_secs(179);
        gate.allow(almost);
        assert_eq!(gate.access(almost), Access::Closed);
        let after = now + Duration::from_secs(180);
        assert!(!gate.updating(after));
        allowed(&gate, after);
    }

    #[test]
    fn the_end_of_a_session_keeps_a_new_permission() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let code = allowed(&gate, now);
        gate.session_ended();
        assert_eq!(gate.approve("Ana", &code, now), Ok(()));
    }
}
