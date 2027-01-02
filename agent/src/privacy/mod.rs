//! VeloDesk v2.0 - Módulo Central de Salvaguardas Mandatórias de Privacidade e LGPD
//!
//! Reúne:
//! - Janela do cliente, moldura e aviso no topo da tela durante o atendimento
//! - Preempção de mouse físico local por 3 segundos
//! - Privacy Masking para campos de senha
//! - Quarentena isolada e varredura antivírus via Windows AMSI (AmsiScanBuffer)

pub mod amsi;
pub mod banner;
pub mod consent;
pub mod link;
pub mod lockout;
pub mod masking;
pub mod tray;
pub mod view;
pub mod webview;
pub mod window;

pub use amsi::{QuarantineManager, QuarantineScanResult};
pub use consent::{Access, ConsentGate};
pub use lockout::InputPreemptionManager;
pub use masking::PrivacyMaskingController;

use std::sync::Arc;

/// Controlador Unificado de Privacidade e Blindagem Jurídica do Agente
#[derive(Clone)]
pub struct PrivacyManager {
    pub preemption: InputPreemptionManager,
    pub masking: PrivacyMaskingController,
    pub quarantine: Arc<QuarantineManager>,
}

impl PrivacyManager {
    /// Inicializa todos os subsistemas de privacidade e quarentena
    pub fn new() -> anyhow::Result<Self> {
        let quarantine = QuarantineManager::new()?;
        Ok(Self {
            preemption: InputPreemptionManager::default(),
            masking: PrivacyMaskingController::new(),
            quarantine: Arc::new(quarantine),
        })
    }
}
