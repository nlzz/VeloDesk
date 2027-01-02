//! Injetor de eventos de mouse e teclado via Win32 `SendInput`.

use crate::privacy::banner;
use crate::protocol::input::InputMessage;
use crate::service::desktop;
use thiserror::Error;
use windows::Win32::UI::Input::KeyboardAndMouse::*;

/// Erros possíveis durante injeção de input
#[derive(Debug, Error)]
pub enum InjectError {
    /// Falha na API Win32 SendInput (retornou 0 eventos inseridos)
    #[error("Win32 SendInput falhou ao injetar eventos")]
    SendInputFailed,
    /// Botão de mouse desconhecido ou não suportado
    #[error("Botão de mouse inválido: {0}")]
    InvalidMouseButton(u8),
}

/// Na pergunta do Windows e na tela da senha, mouse e teclado só valem com o aviso à vista
fn may_type(default_screen: bool, banner_visible: bool) -> bool {
    default_screen || banner_visible
}

/// Liga quando o envio começa a ser retido, para o aviso em log sair uma vez por período, não por evento
static INPUT_RETAINED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

/// Contrato para injeção de eventos de entrada no sistema operacional
pub trait InputInjector: Send + Sync {
    /// Injeta um evento de entrada recebido do operador
    fn inject(&self, msg: &InputMessage) -> Result<(), InjectError>;
}

use std::sync::Arc;

/// Injetor padrão de produção que utiliza as APIs nativas do Windows
#[derive(Default, Clone)]
pub struct DefaultInputInjector {
    preemption: Option<Arc<crate::privacy::InputPreemptionManager>>,
}

impl DefaultInputInjector {
    /// Cria uma nova instância do injetor padrão
    pub fn new() -> Self {
        Self { preemption: None }
    }

    /// Cria injetor integrado à salvaguarda de preempção física LGPD
    pub fn with_preemption(preemption: Arc<crate::privacy::InputPreemptionManager>) -> Self {
        Self {
            preemption: Some(preemption),
        }
    }

    /// Envia uma lista de estruturas INPUT para o subsistema Win32 de forma segura
    fn send_inputs(&self, inputs: &[INPUT]) -> Result<(), InjectError> {
        if inputs.is_empty() {
            return Ok(());
        }

        if let Some(ref p) = self.preemption {
            if p.is_blocked_sync() {
                log::debug!("[InputInjector] Entrada remota descartada por preempção local ativa.");
                return Ok(());
            }
        }

        // SAFETY: Passamos uma fatia válida e contígua de structs `INPUT` inicializadas
        // com tipos e flags suportados pela API Win32. O tamanho especificado corresponde
        // com precisão a std::mem::size_of::<INPUT>().
        let sent = unsafe { SendInput(inputs, std::mem::size_of::<INPUT>() as i32) };

        if sent as usize != inputs.len() {
            Err(InjectError::SendInputFailed)
        } else {
            Ok(())
        }
    }
}

impl InputInjector for DefaultInputInjector {
    fn inject(&self, msg: &InputMessage) -> Result<(), InjectError> {
        // Na dúvida (erro ao ler a tela em uso), trata como tela segura: só digita com o aviso à
        // vista. Antes era `unwrap_or(true)`, que liberava o envio sem aviso se a leitura falhasse.
        let default_screen = desktop::follow_input().unwrap_or(false);
        // Soltar vale sempre: uma tecla presa seria pior.
        let release = matches!(
            msg,
            InputMessage::KeyUp { .. } | InputMessage::MouseUp { .. }
        );
        use std::sync::atomic::Ordering::Relaxed;
        if !release && !may_type(default_screen, banner::on_secure_screen()) {
            // Descartar sem rastro deixaria "o controle parou" impossível de diagnosticar em campo.
            if !INPUT_RETAINED.swap(true, Relaxed) {
                log::warn!(
                    "[InputInjector] Entrada remota retida: a tela em uso não foi confirmada e o \
                     aviso não está à vista. Sem a conta do sistema isso é esperado na tela segura."
                );
            }
            return Ok(());
        }
        if INPUT_RETAINED.swap(false, Relaxed) {
            log::info!("[InputInjector] Entrada remota liberada novamente.");
        }
        match msg {
            InputMessage::MouseMove { x, y } => {
                // Converte as coordenadas normalizadas 0.0..=1.0 para o espaço absoluto 0..=65535 do Win32
                let clamped_x = x.clamp(0.0, 1.0);
                let clamped_y = y.clamp(0.0, 1.0);
                let abs_x = (clamped_x * 65535.0).round() as i32;
                let abs_y = (clamped_y * 65535.0).round() as i32;

                let input = INPUT {
                    r#type: INPUT_MOUSE,
                    Anonymous: INPUT_0 {
                        mi: MOUSEINPUT {
                            dx: abs_x,
                            dy: abs_y,
                            mouseData: 0,
                            // Sem VIRTUALDESK: as coordenadas valem para o monitor principal, o único capturado.
                            dwFlags: MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE,
                            time: 0,
                            dwExtraInfo: 0,
                        },
                    },
                };
                self.send_inputs(&[input])
            }

            InputMessage::MouseDown { b } => {
                let flag = match b {
                    0 => MOUSEEVENTF_LEFTDOWN,
                    1 => MOUSEEVENTF_MIDDLEDOWN,
                    2 => MOUSEEVENTF_RIGHTDOWN,
                    other => return Err(InjectError::InvalidMouseButton(*other)),
                };

                let input = INPUT {
                    r#type: INPUT_MOUSE,
                    Anonymous: INPUT_0 {
                        mi: MOUSEINPUT {
                            dx: 0,
                            dy: 0,
                            mouseData: 0,
                            dwFlags: flag,
                            time: 0,
                            dwExtraInfo: 0,
                        },
                    },
                };
                self.send_inputs(&[input])
            }

            InputMessage::MouseUp { b } => {
                let flag = match b {
                    0 => MOUSEEVENTF_LEFTUP,
                    1 => MOUSEEVENTF_MIDDLEUP,
                    2 => MOUSEEVENTF_RIGHTUP,
                    other => return Err(InjectError::InvalidMouseButton(*other)),
                };

                let input = INPUT {
                    r#type: INPUT_MOUSE,
                    Anonymous: INPUT_0 {
                        mi: MOUSEINPUT {
                            dx: 0,
                            dy: 0,
                            mouseData: 0,
                            dwFlags: flag,
                            time: 0,
                            dwExtraInfo: 0,
                        },
                    },
                };
                self.send_inputs(&[input])
            }

            InputMessage::MouseWheel { dx, dy } => {
                let mut inputs = Vec::with_capacity(2);

                if *dy != 0 {
                    inputs.push(INPUT {
                        r#type: INPUT_MOUSE,
                        Anonymous: INPUT_0 {
                            mi: MOUSEINPUT {
                                dx: 0,
                                dy: 0,
                                mouseData: *dy as u32,
                                dwFlags: MOUSEEVENTF_WHEEL,
                                time: 0,
                                dwExtraInfo: 0,
                            },
                        },
                    });
                }

                if *dx != 0 {
                    inputs.push(INPUT {
                        r#type: INPUT_MOUSE,
                        Anonymous: INPUT_0 {
                            mi: MOUSEINPUT {
                                dx: 0,
                                dy: 0,
                                mouseData: *dx as u32,
                                dwFlags: MOUSEEVENTF_HWHEEL,
                                time: 0,
                                dwExtraInfo: 0,
                            },
                        },
                    });
                }

                self.send_inputs(&inputs)
            }

            // Quem sabe o que está pressionado é a sessão (`RemoteInput`).
            InputMessage::ReleaseAll => Ok(()),

            InputMessage::KeyDown { v, .. } => self.send_inputs(&[key_input(*v, false)]),
            InputMessage::KeyUp { v, .. } => self.send_inputs(&[key_input(*v, true)]),
        }
    }
}

fn key_input(v: u32, up: bool) -> INPUT {
    INPUT {
        r#type: INPUT_KEYBOARD,
        Anonymous: INPUT_0 {
            ki: KEYBDINPUT {
                wVk: VIRTUAL_KEY(v as u16),
                wScan: 0,
                dwFlags: key_flags(v, up),
                time: 0,
                dwExtraInfo: 0,
            },
        },
    }
}

fn key_flags(v: u32, up: bool) -> KEYBD_EVENT_FLAGS {
    let mut flags = KEYBD_EVENT_FLAGS(0);
    if up {
        flags |= KEYEVENTF_KEYUP;
    }
    // Setas, Home, End, Page Up/Down, Insert e Delete: sem a marca, o Windows as trata como as do
    // teclado numérico e, com NumLock ligado, solta o Shift (Shift+seta não seleciona).
    if matches!(v, 0x21..=0x28 | 0x2D | 0x2E) {
        flags |= KEYEVENTF_EXTENDEDKEY;
    }
    flags
}

/// Injetor simulado para suítes de testes unitários
#[derive(Debug, Default)]
pub struct MockInputInjector {
    /// Histórico de eventos recebidos
    pub events: std::sync::Mutex<Vec<InputMessage>>,
}

impl InputInjector for MockInputInjector {
    fn inject(&self, msg: &InputMessage) -> Result<(), InjectError> {
        if let InputMessage::MouseDown { b } | InputMessage::MouseUp { b } = msg {
            if *b > 2 {
                return Err(InjectError::InvalidMouseButton(*b));
            }
        }
        if let Ok(mut lock) = self.events.lock() {
            lock.push(msg.clone());
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_mock_injector_mouse_move() {
        let injector = MockInputInjector::default();
        let msg = InputMessage::MouseMove { x: 0.5, y: 0.5 };
        assert!(injector.inject(&msg).is_ok());

        let events = injector.events.lock().unwrap();
        assert_eq!(events.len(), 1);
        assert_eq!(events[0], msg);
    }

    #[test]
    fn no_input_on_a_secure_screen_without_the_banner() {
        // Na tela normal, quem garante o aviso é a janela: sem ela, o atendimento acaba.
        assert!(may_type(true, false));
        assert!(may_type(false, true));
        assert!(!may_type(false, false));
    }

    #[test]
    fn navigation_keys_are_not_the_numeric_pad() {
        let (left, delete, a, numpad4) = (0x25, 0x2E, 0x41, 0x64);
        for (key, extended) in [(left, true), (delete, true), (a, false), (numpad4, false)] {
            for up in [false, true] {
                let flags = key_flags(key, up);
                assert_eq!(flags.contains(KEYEVENTF_EXTENDEDKEY), extended, "{key:#x}");
                assert_eq!(flags.contains(KEYEVENTF_KEYUP), up);
            }
        }
    }

    #[test]
    fn test_mock_injector_invalid_button() {
        let injector = MockInputInjector::default();
        let invalid = InputMessage::MouseDown { b: 99 };
        assert!(injector.inject(&invalid).is_err());
    }
}
