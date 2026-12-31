//! Gerenciamento de WebRTC Data Channels para injeção de input e controle.

use crate::input::InputInjector;
use crate::protocol::input::InputMessage;
use std::sync::{Arc, Mutex, PoisonError};
use webrtc::data_channel::{DataChannel, DataChannelEvent};

/// Mouse e teclado do operador nesta sessão. Lembra o que está pressionado, para nada ficar
/// preso no computador do cliente quando o operador perde o foco, a conexão ou a sessão.
pub struct RemoteInput {
    injector: Arc<dyn InputInjector>,
    /// O evento que solta cada tecla ou botão pressionado
    held: Mutex<Vec<InputMessage>>,
}

impl RemoteInput {
    pub fn new(injector: Arc<dyn InputInjector>) -> Self {
        Self {
            injector,
            held: Mutex::default(),
        }
    }

    /// Repassa um evento ao Windows
    pub fn dispatch(&self, msg: InputMessage) {
        // Travado até o fim: soltar tudo não pode se misturar com um evento em andamento.
        let mut held = self.held.lock().unwrap_or_else(PoisonError::into_inner);
        let position = held.iter().position(|up| target(up) == target(&msg));
        match (&msg, position) {
            (InputMessage::ReleaseAll, _) => {
                return held.drain(..).rev().for_each(|up| self.inject(&up));
            }
            (InputMessage::MouseUp { .. } | InputMessage::KeyUp { .. }, position) => {
                if let Some(i) = position {
                    self.inject(&held.remove(i));
                }
                return;
            }
            (InputMessage::MouseDown { b }, None) => held.push(InputMessage::MouseUp { b: *b }),
            (InputMessage::KeyDown { c, v }, None) => {
                held.push(InputMessage::KeyUp {
                    c: c.clone(),
                    v: *v,
                });
            }
            _ => {}
        }
        self.inject(&msg);
    }

    /// Solta tudo o que o operador deixou pressionado
    pub fn release_all(&self) {
        self.dispatch(InputMessage::ReleaseAll);
    }

    fn inject(&self, msg: &InputMessage) {
        if let Err(e) = self.injector.inject(msg) {
            log::warn!("[DataChannel] Falha ao injetar evento de entrada: {e}");
        }
    }

    /// Inicia uma tarefa assíncrona para escutar eventos no Data Channel informado
    pub fn listen(self: Arc<Self>, channel: Arc<dyn DataChannel>) {
        tokio::spawn(async move {
            let label = channel
                .label()
                .await
                .unwrap_or_else(|_| "unknown".to_string());
            log::info!(
                "[DataChannel] Canal '{}' conectado e pronto para processamento",
                label
            );

            while let Some(event) = channel.poll().await {
                match event {
                    DataChannelEvent::OnMessage(msg) => {
                        if label == "velodesk-input" || label == "input" {
                            match InputMessage::from_slice(&msg.data) {
                                Ok(input_msg) => self.dispatch(input_msg),
                                Err(e) => {
                                    log::debug!(
                                        "[DataChannel] Mensagem de input inválida recebida: {e}"
                                    );
                                }
                            }
                        } else if label == "velodesk-control" {
                            log::debug!(
                                "[DataChannel] Mensagem de controle recebida: {} bytes",
                                msg.data.len()
                            );
                        }
                    }
                    DataChannelEvent::OnClose => {
                        log::info!("[DataChannel] Canal '{}' foi encerrado", label);
                        break;
                    }
                    DataChannelEvent::OnError => {
                        log::warn!("[DataChannel] Erro reportado no canal '{}'", label);
                    }
                    _ => {}
                }
            }
            self.release_all();
        });
    }
}

/// Botão ou tecla física do evento; o código virtual pode mudar entre apertar e soltar
fn target(msg: &InputMessage) -> Option<(&str, u8)> {
    match msg {
        InputMessage::MouseDown { b } | InputMessage::MouseUp { b } => Some(("mouse", *b)),
        InputMessage::KeyDown { c, .. } | InputMessage::KeyUp { c, .. } => Some((c, 0)),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::input::injector::MockInputInjector;

    fn sent(messages: &[&str], end: bool) -> Vec<InputMessage> {
        let injector = Arc::new(MockInputInjector::default());
        let input = RemoteInput::new(injector.clone());
        for json in messages {
            input.dispatch(InputMessage::from_slice(json.as_bytes()).unwrap());
        }
        if end {
            input.release_all();
            input.release_all(); // repetir não solta nada de novo
        }
        let events = injector.events.lock().unwrap();
        events.clone()
    }

    #[test]
    fn nothing_stays_pressed_after_the_session() {
        let ctrl = r#"{"t":"kd","c":"ControlLeft","v":17}"#;
        // A tecla segurada se repete sozinha, mas é uma só.
        let events = sent(&[r#"{"t":"md","b":0}"#, ctrl, ctrl], true);
        let released = [
            InputMessage::KeyUp {
                c: "ControlLeft".into(),
                v: 17,
            },
            InputMessage::MouseUp { b: 0 },
        ];
        assert_eq!(events[3..], released);
    }

    #[test]
    fn losing_focus_releases_without_ending_the_session() {
        let alt = r#"{"t":"kd","c":"AltLeft","v":18}"#;
        let events = sent(
            &[alt, r#"{"t":"ra"}"#, r#"{"t":"mm","x":0.25,"y":0.75}"#],
            true,
        );
        let expected = [
            InputMessage::KeyUp {
                c: "AltLeft".into(),
                v: 18,
            },
            InputMessage::MouseMove { x: 0.25, y: 0.75 },
        ];
        assert_eq!(events[1..], expected);
    }

    #[test]
    fn a_release_matches_the_key_that_was_pressed() {
        // O navegador pode informar outro código virtual ao soltar; vale a tecla física.
        let messages = [
            r#"{"t":"kd","c":"IntlRo","v":193}"#,
            r#"{"t":"ku","c":"IntlRo","v":229}"#,
            r#"{"t":"mu","b":2}"#, // nunca foi pressionado: soltar abriria um menu
        ];
        let events = sent(&messages, true);
        assert_eq!(events.len(), 2, "{events:?}");
        assert!(matches!(events[1], InputMessage::KeyUp { v: 193, .. }));
    }
}
