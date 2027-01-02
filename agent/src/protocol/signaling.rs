//! Mensagens de Sinalização (WebSocket) entre o Agente e o velodesk-server.

use serde::{Deserialize, Serialize};

/// Envelope base para identificar o tipo de mensagem recebida
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct MessageEnvelope {
    /// Tipo discriminador da mensagem
    pub r#type: String,
}

/// Mensagem de registro de presença enviada pelo Agente ao Servidor
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct RegisterMessage {
    /// Tipo fixo: "register"
    pub r#type: String,
    /// Versão do agente
    #[serde(skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    /// Nome de host da máquina
    #[serde(skip_serializing_if = "Option::is_none")]
    pub hostname: Option<String>,
}

impl RegisterMessage {
    /// Cria uma nova mensagem de registro
    pub fn new(hostname: &str) -> Self {
        Self {
            r#type: "register".to_string(),
            version: Some(env!("CARGO_PKG_VERSION").to_string()),
            hostname: Some(hostname.to_string()),
        }
    }
}

/// Resposta do Servidor confirmando o registro e entregando credenciais TURN
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RegisterAckMessage {
    /// Tipo fixo: "register_ack"
    pub r#type: String,
    /// Status: "ok" ou "error"
    pub status: String,
    /// Código de 9 dígitos atribuído pelo servidor
    pub agent_id: String,
    /// Credencial definitiva, enviada só na resposta ao cadastro
    #[serde(default)]
    pub credential: Option<String>,
    /// Credenciais do Coturn geradas pelo servidor
    pub turn_credentials: Option<TURNCredentialsResponse>,
    /// Mensagem de erro ou aviso (se houver)
    pub message: Option<String>,
    /// A empresa usa o botão "Chamar o suporte"
    #[serde(default)]
    pub support_enabled: bool,
    /// Nome da empresa que dá o suporte
    #[serde(default)]
    pub support_company: String,
}

/// A empresa ligou ou desligou o botão "Chamar o suporte"
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SupportPolicyMessage {
    pub enabled: bool,
}

/// Servidor ICE (STUN ou TURN)
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct ICEServer {
    /// URLs do servidor (ex: stun:..., turn:...:3478?transport=udp)
    pub urls: Vec<String>,
    /// Nome de usuário temporário (para TURN)
    pub username: Option<String>,
    /// Credencial / senha efêmera derivada via HMAC-SHA1
    pub credential: Option<String>,
}

/// Resposta de credenciais TURN efêmeras
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct TURNCredentialsResponse {
    /// Lista de servidores STUN/TURN
    pub ice_servers: Vec<ICEServer>,
    /// Time-to-live em segundos
    pub ttl: i64,
    /// Timestamp Unix de expiração
    pub expires_at: i64,
}

/// Notificação enviada pelo Servidor avisando sobre conexão iniciada pelo Operador
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct IncomingConnectionMessage {
    /// Tipo fixo: "incoming_connection"
    pub r#type: String,
    /// Identificador único da sessão WebRTC
    pub session_id: String,
    /// Nome do técnico, atribuído pelo servidor a partir do login
    pub operator_name: String,
    /// Código que o técnico recebeu do cliente
    pub code: String,
}

/// Decisão do cliente sobre um pedido de conexão
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ConsentMessage {
    /// "consent_approved" ou "consent_denied"
    pub r#type: String,
    /// ID da sessão pedida
    pub session_id: String,
    /// Motivo da recusa: "closed", "invalid_code" ou "busy"
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reason: Option<String>,
}

/// Oferta SDP enviada pelo Host ao Viewer
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct WebRTCOfferMessage {
    /// Tipo fixo: "webrtc_offer"
    pub r#type: String,
    /// ID da sessão
    pub session_id: String,
    /// Payload SDP formatado
    pub sdp: String,
}

/// Resposta SDP enviada pelo Viewer ao Host
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct WebRTCAnswerMessage {
    /// Tipo fixo: "webrtc_answer"
    pub r#type: String,
    /// ID da sessão
    pub session_id: String,
    /// Payload SDP formatado
    pub sdp: String,
}

/// Troca de candidatos ICE bidirecional
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ICECandidateMessage {
    /// Tipo fixo: "ice_candidate"
    pub r#type: String,
    /// ID da sessão
    pub session_id: String,
    /// Candidato ICE codificado em JSON (ou objeto com candidate, sdpMid, sdpMLineIndex)
    pub candidate: serde_json::Value,
}

/// Mensagem de encerramento de sessão
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct DisconnectMessage {
    /// Tipo fixo: "disconnect"
    pub r#type: String,
    /// ID da sessão
    pub session_id: String,
    /// Motivo da desconexão
    pub reason: Option<String>,
}

impl DisconnectMessage {
    /// Cria o aviso de encerramento
    pub fn new(session_id: &str, reason: &str) -> Self {
        Self {
            r#type: "disconnect".to_string(),
            session_id: session_id.to_string(),
            reason: Some(reason.to_string()),
        }
    }
}

/// Pedido do diagnóstico que o operador master leva ao Claude
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AssistRequestMessage {
    /// Tipo fixo: "assist_request"
    pub r#type: String,
    /// ID da sessão
    pub session_id: String,
}

/// Pedido de ajuda do cliente, para a fila de chamados
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SupportRequestMessage {
    /// Tipo fixo: "support_request"
    pub r#type: String,
    /// O que o cliente escreveu
    pub description: String,
}

/// O servidor pôs o pedido na fila, ou diz por que não
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SupportAckMessage {
    /// Motivo da recusa
    pub error: Option<String>,
}

/// Resposta com o diagnóstico, ou o motivo de não haver um
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AssistReportMessage {
    /// Tipo fixo: "assist_report"
    pub r#type: String,
    /// ID da sessão
    pub session_id: String,
    /// Diagnóstico em texto
    #[serde(skip_serializing_if = "Option::is_none")]
    pub report: Option<String>,
    /// Motivo da falha
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
}

/// Última mensagem da conexão: por que este computador vai sumir
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GoodbyeMessage {
    /// Tipo fixo: "goodbye"
    pub r#type: String,
    pub reason: String,
}

/// Mensagem de batimento cardíaco (Heartbeat)
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct HeartbeatMessage {
    /// Tipo fixo: "ping" ou "pong"
    pub r#type: String,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_register_message_serialization() {
        let reg = RegisterMessage::new("DESKTOP-TEST");
        let json = serde_json::to_string(&reg).expect("serialization failed");
        assert!(json.contains("\"type\":\"register\""));
        assert!(json.contains("\"hostname\":\"DESKTOP-TEST\""));
        assert_eq!(reg.version.as_deref(), Some(env!("CARGO_PKG_VERSION")));
    }

    #[test]
    fn test_register_ack_deserialization() {
        let raw = r#"{
            "type": "register_ack",
            "status": "ok",
            "agent_id": "832-192-041",
            "turn_credentials": {
                "ice_servers": [
                    {"urls": ["stun:stun.staycloud.net:3478"]},
                    {
                        "urls": ["turn:turn.staycloud.net:3478?transport=udp"],
                        "username": "1730000000:832-192-041",
                        "credential": "base64secret=="
                    }
                ],
                "ttl": 86400,
                "expires_at": 1730086400
            }
        }"#;

        let ack: RegisterAckMessage = serde_json::from_str(raw).expect("deserialization failed");
        assert_eq!(ack.status, "ok");
        assert_eq!(ack.agent_id, "832-192-041");
        assert!(ack.turn_credentials.is_some());
        let creds = ack.turn_credentials.unwrap();
        assert_eq!(creds.ice_servers.len(), 2);
    }
}
