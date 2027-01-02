//! Diagnóstico para o atendimento e captura rápida da tela.

pub mod diagnostics;
pub mod screenshot;

pub use diagnostics::diagnose;
pub use screenshot::capture_desktop_screenshot;
