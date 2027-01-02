//! O que a janela mostra e o que ela pode pedir. Quem decide é o motor, com o [`ConsentGate`].

use super::consent::{Access, ConsentGate, Support};
use serde::{Deserialize, Serialize};
use std::time::{Duration, Instant};

/// Tamanho do pedido de suporte, em letras; o servidor usa o mesmo limite
const SUPPORT_TEXT: usize = 200;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Stage {
    /// Ninguém entra
    #[default]
    Closed,
    /// A pessoa escolhe entre instalar e usar sem instalar; ainda não há conexão
    Offer,
    /// Há um código à espera do técnico
    Waiting,
    /// Um técnico está em atendimento
    Active,
}

/// O estado como a janela e a página o leem
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct View {
    pub access: Stage,
    pub code: String,
    pub operator: String,
    /// Quanto falta para o código vencer, ou há quanto tempo o atendimento dura
    pub time: String,
    /// A tela e o diagnóstico deste atendimento foram levados ao Claude
    pub shared: bool,
    pub support: String,
    /// Por que o pedido de suporte não entrou na fila
    pub reason: String,
    pub can_ask: bool,
    /// Vazio enquanto não há conexão com o servidor
    pub id: String,
    pub connection: String,
    /// Empresa que dá o suporte
    pub company: String,
    /// O servidor não reconhece este computador; só instalado, dá para retirar
    pub refused: bool,
    /// Trocando de versão: "Permitir acesso" espera
    pub updating: bool,
    /// Preenchidos pela janela: o aviso da primeira vez e o andamento da instalação
    pub welcome: String,
    pub setup: String,
    pub busy: bool,
}

/// O que a janela pode pedir; qualquer outra mensagem é ignorada
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "do", rename_all = "lowercase")]
pub enum Request {
    Allow,
    /// Cancela a permissão ou encerra o atendimento
    Close,
    /// Usar sem instalar
    UseHere,
    Support {
        text: String,
    },
    /// O Windows vai desligar ou a pessoa fechou o programa
    Leaving {
        reason: String,
    },
    /// A pessoa está, ou deixou de estar, com a janela na frente
    InUse {
        value: bool,
    },
    /// A moldura e o botão de encerrar continuam funcionando
    Alive,
}

impl View {
    pub fn of(gate: &ConsentGate, now: Instant) -> Self {
        let (support, reason) = match gate.support() {
            Support::None => ("none", String::new()),
            Support::Sending(_) => ("sending", String::new()),
            Support::Sent => ("sent", String::new()),
            Support::Refused(reason) => ("refused", reason),
        };
        let mut view = Self {
            support: support.into(),
            reason,
            can_ask: gate.support_enabled(),
            id: gate.agent_id(),
            connection: gate.connection(),
            company: gate.company(),
            refused: gate.refused(),
            updating: gate.updating(now),
            ..Self::default()
        };
        match gate.access(now) {
            Access::Closed if gate.offering() => view.access = Stage::Offer,
            Access::Closed => {}
            Access::Waiting {
                code, expires_at, ..
            } => {
                view.access = Stage::Waiting;
                view.code = code;
                view.time = clock(expires_at.saturating_duration_since(now));
            }
            Access::Active {
                operator,
                since,
                shared,
            } => {
                view.access = Stage::Active;
                view.operator = operator;
                view.time = clock(now.saturating_duration_since(since));
                view.shared = shared;
            }
        }
        view
    }
}

impl View {
    /// Aviso no topo da tela; vazio sem atendimento
    pub fn notice(&self) -> String {
        let label = match self.shared {
            false => "Acesso remoto:",
            true => "Tela enviada ao Claude por",
        };
        match self.access {
            Stage::Active => format!("{}   {label} {}", self.time, self.operator),
            _ => String::new(),
        }
    }
}

/// Minutos e segundos, com horas só quando houver
fn clock(time: Duration) -> String {
    let (minutes, seconds) = (time.as_secs() / 60, time.as_secs() % 60);
    match minutes / 60 {
        0 => format!("{minutes}:{seconds:02}"),
        hours => format!("{hours}:{:02}:{seconds:02}", minutes % 60),
    }
}

/// O pedido em uma linha só, ou nada se estiver vazio ou longo demais
pub fn support_text(raw: &str) -> Option<String> {
    let text = raw.split_whitespace().collect::<Vec<_>>().join(" ");
    (1..=SUPPORT_TEXT)
        .contains(&text.chars().count())
        .then_some(text)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_window_gets_the_state_and_only_what_it_needs() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let view = || View::of(&gate, now);
        gate.set_connection("Sem conexão");
        gate.ask_support("ajuda".into());
        gate.support_answered(Some("fila cheia".into()));
        let closed = view();
        assert_eq!((closed.access, closed.id.as_str()), (Stage::Closed, ""));
        assert_eq!(
            (closed.support.as_str(), closed.reason.as_str()),
            ("refused", "fila cheia")
        );
        assert!(!closed.can_ask, "sem o servidor confirmar, não há botão");

        gate.set_online("111-222-333".into());
        gate.set_support_enabled(true);
        gate.set_connection("Sem conexão");
        assert!(view().can_ask, "a queda da conexão não esconde o botão");
        gate.set_online("111-222-333".into());
        gate.set_support_enabled(false);
        assert!(!view().can_ask);

        gate.allow(now);
        let waiting = view();
        assert_eq!(
            (waiting.access, waiting.time.as_str(), waiting.id.as_str()),
            (Stage::Waiting, "5:00", "111-222-333")
        );

        gate.approve("</script><b>Ana", &waiting.code, now).unwrap();
        let active = View::of(&gate, now + Duration::from_secs(3725));
        assert_eq!(
            (active.access, active.time.as_str()),
            (Stage::Active, "1:02:05")
        );
        assert_eq!(active.operator, "</script><b>Ana");
        assert_eq!(
            (active.code.as_str(), active.support.as_str()),
            ("", "none")
        );
    }

    #[test]
    fn the_page_reads_plain_words() {
        let json = serde_json::to_value(View::default()).unwrap();
        assert_eq!(json["access"], "closed");
        assert_eq!(json["can_ask"], false);
    }

    #[test]
    fn a_support_request_is_one_short_line() {
        assert_eq!(support_text(" a\n b ").as_deref(), Some("a b"));
        assert_eq!(support_text(" \n "), None);
        assert!(support_text(&"á".repeat(SUPPORT_TEXT)).is_some());
        assert_eq!(support_text(&"á".repeat(SUPPORT_TEXT + 1)), None);
    }
}
