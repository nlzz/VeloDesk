//! Cliente WebSocket assíncrono para sinalização e handshake WebRTC.

use crate::config::AgentConfig;
use crate::helpdesk::diagnose;
use crate::identity::{self, Authentication, DeviceIdentity};
use crate::input::{DefaultInputInjector, InputInjector};
use crate::privacy::consent::{ConsentGate, Support};
use crate::protocol::signaling::*;
use crate::webrtc_session::WebRtcSession;
use futures_util::{SinkExt, StreamExt};
use std::path::PathBuf;
use std::sync::Arc;
use std::time::{Duration, Instant};
use thiserror::Error;
use tokio::net::TcpStream;
use tokio::sync::Mutex;
use tokio::task::JoinHandle;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::{header::AUTHORIZATION, HeaderValue, StatusCode};
use tokio_tungstenite::tungstenite::{Error as WsError, Message};
use tokio_tungstenite::{connect_async, MaybeTlsStream, WebSocketStream};

/// Erros na comunicação com o servidor de sinalização
#[derive(Debug, Error)]
pub enum SignalingError {
    /// Falha na conexão WebSocket inicial
    #[error("Falha ao conectar no servidor de sinalização: {0}")]
    ConnectionFailed(Box<tokio_tungstenite::tungstenite::Error>),
    /// Erro de serialização JSON
    #[error("Erro de codificação JSON: {0}")]
    Json(#[from] serde_json::Error),
    /// Registro rejeitado pelo servidor
    #[error("Registro rejeitado pelo servidor: {0}")]
    RegistrationRejected(String),
}

impl From<tokio_tungstenite::tungstenite::Error> for SignalingError {
    fn from(e: tokio_tungstenite::tungstenite::Error) -> Self {
        Self::ConnectionFailed(Box::new(e))
    }
}

const OFFLINE: &str = "Sem conexão com o servidor. Tentando de novo...";
const UNKNOWN_TERMINAL: &str =
    "Este link de cadastro venceu ou não é válido. Peça um novo ao seu técnico.";

/// Cliente de sinalização que gerencia a presença do agente e sessões ativas
pub struct SignalingClient {
    config: AgentConfig,
    auth: Authentication,
    identity_path: PathBuf,
    turn_credentials: Option<TURNCredentialsResponse>,
    active_session: Arc<Mutex<Option<WebRtcSession>>>,
    injector: Arc<dyn InputInjector>,
    gate: Arc<ConsentGate>,
    /// Coleta do diagnóstico em andamento; uma por vez
    diagnosis: Option<JoinHandle<()>>,
}

impl SignalingClient {
    /// Cria uma nova instância do cliente com a configuração informada
    pub fn new(
        config: AgentConfig,
        auth: Authentication,
        identity_path: PathBuf,
        gate: Arc<ConsentGate>,
    ) -> Self {
        Self {
            config,
            auth,
            identity_path,
            turn_credentials: None,
            active_session: Arc::new(Mutex::new(None)),
            injector: Arc::new(DefaultInputInjector::new()),
            gate,
            diagnosis: None,
        }
    }

    /// Executa o loop contínuo de conexão, registro e sinalização
    pub async fn run(&mut self) {
        let mut retry_delay = Duration::from_secs(2);
        self.gate.set_connection("Conectando ao servidor...");

        loop {
            log::info!(
                "[Signaling] Conectando ao velodesk-server em {}...",
                self.config.server_url
            );

            match self.connect().await {
                Ok(ws_stream) => {
                    log::info!("[Signaling] WebSocket conectado com sucesso!");
                    let result = self.handle_connection(ws_stream).await;
                    // Sem o servidor, o técnico não teria como ser avisado do fim.
                    self.end_session().await;
                    // Um cadastro recusado continua recusado: mantém a espera crescente.
                    if !matches!(result, Err(SignalingError::RegistrationRejected(_))) {
                        retry_delay = Duration::from_secs(2);
                    }
                    self.gate.set_connection(match &result {
                        Err(SignalingError::RegistrationRejected(reason)) => reason,
                        _ => OFFLINE,
                    });
                    if let Err(e) = result {
                        log::warn!("[Signaling] Conexão encerrada: {e}");
                    }
                }
                Err(SignalingError::ConnectionFailed(e)) if matches!(&*e, WsError::Http(resp) if resp.status() == StatusCode::UNAUTHORIZED) =>
                {
                    self.gate.set_connection(UNKNOWN_TERMINAL);
                    log::error!("[Signaling] {UNKNOWN_TERMINAL}");
                }
                Err(e) => {
                    self.gate.set_connection(OFFLINE);
                    log::warn!(
                        "[Signaling] Falha ao conectar no servidor (tentando novamente em {:?}): {e}",
                        retry_delay
                    );
                }
            }

            tokio::time::sleep(retry_delay).await;
            retry_delay = (retry_delay * 2).min(Duration::from_secs(30));
        }
    }

    /// Abre o `/ws` apresentando a identidade do terminal no handshake
    async fn connect(&self) -> Result<WebSocketStream<MaybeTlsStream<TcpStream>>, SignalingError> {
        let mut request = self.config.server_url.as_str().into_client_request()?;
        let mut value = HeaderValue::from_str(&self.auth.header()).map_err(WsError::from)?;
        value.set_sensitive(true);
        request.headers_mut().insert(AUTHORIZATION, value);
        Ok(connect_async(request).await?.0)
    }

    /// Troca o token de cadastro pela credencial definitiva e a persiste
    fn store_credential(&mut self, credential: String) {
        if let Authentication::Enroll(token) = &self.auth {
            let identity = DeviceIdentity {
                enrollment_token: token.clone(),
                credential: credential.clone(),
            };
            if let Err(e) = identity::save(&self.identity_path, &identity) {
                log::error!("[Signaling] Cadastro não salvo; será refeito ao reiniciar: {e:#}");
            }
        }
        self.auth = Authentication::Credential(credential);
    }

    /// Gerencia uma conexão WebSocket ativa
    async fn handle_connection<S>(&mut self, ws_stream: S) -> Result<(), SignalingError>
    where
        S: StreamExt<Item = Result<Message, tokio_tungstenite::tungstenite::Error>>
            + SinkExt<Message, Error = tokio_tungstenite::tungstenite::Error>
            + Unpin
            + Send
            + 'static,
    {
        let (mut write, mut read) = ws_stream.split();

        // 1. Envia registro de presença
        let reg_msg = RegisterMessage::new(&self.config.hostname);
        let reg_json = serde_json::to_string(&reg_msg)?;
        write.send(Message::Text(reg_json.into())).await?;

        let mut heartbeat_timer =
            tokio::time::interval(Duration::from_secs(self.config.heartbeat_interval_secs));
        let (outbox_tx, mut outbox_rx) = tokio::sync::mpsc::channel::<String>(32);

        loop {
            tokio::select! {
                // Heartbeat periódico (ping)
                _ = heartbeat_timer.tick() => {
                    let ping = HeartbeatMessage { r#type: "ping".to_string() };
                    if let Ok(json) = serde_json::to_string(&ping) {
                        let _ = write.send(Message::Text(json.into())).await;
                    }
                }

                // Envio de mensagens da caixa de saída (Offer, Candidatos ICE)
                Some(outgoing) = outbox_rx.recv() => {
                    write.send(Message::Text(outgoing.into())).await?;
                }

                // O cliente clicou em encerrar
                _ = self.gate.ended_by_client.notified() => {
                    if let Some(session_id) = self.end_session().await {
                        log::info!("[Signaling] Atendimento encerrado pelo cliente: {session_id}");
                        let json = serde_json::to_string(&DisconnectMessage::new(&session_id, "client_ended"))?;
                        write.send(Message::Text(json.into())).await?;
                    }
                }

                // O cliente pediu ajuda
                _ = self.gate.support_asked.notified() => {
                    if let Support::Sending(description) = self.gate.support() {
                        let request = SupportRequestMessage {
                            r#type: "support_request".to_string(),
                            description,
                        };
                        write.send(Message::Text(serde_json::to_string(&request)?.into())).await?;
                    }
                }

                // Recepção de mensagens do servidor
                Some(msg_res) = read.next() => {
                    match msg_res {
                        Ok(Message::Text(text)) => {
                            let text_str = text.as_str();
                            self.process_server_message(text_str, &outbox_tx).await?;
                        }
                        Ok(Message::Close(_)) => {
                            log::info!("[Signaling] Servidor solicitou encerramento da conexão");
                            break;
                        }
                        Ok(Message::Ping(p)) => {
                            let _ = write.send(Message::Pong(p)).await;
                        }
                        Err(e) => {
                            return Err(e.into());
                        }
                        _ => {}
                    }
                }
            }
        }

        Ok(())
    }

    /// Informa se `session_id` é o atendimento em andamento
    async fn is_active(&self, session_id: &str) -> bool {
        let session = self.active_session.lock().await;
        session.as_ref().is_some_and(|s| s.session_id == session_id)
    }

    /// Encerra o atendimento em andamento, se houver, e devolve o ID dele
    async fn end_session(&self) -> Option<String> {
        let session = self.active_session.lock().await.take();
        let session_id = match session {
            Some(mut session) => {
                session.close().await;
                Some(session.session_id.clone())
            }
            None => None,
        };
        self.gate.session_ended();
        session_id
    }

    /// Processa uma mensagem de texto JSON recebida do servidor de sinalização
    async fn process_server_message(
        &mut self,
        raw: &str,
        outbox: &tokio::sync::mpsc::Sender<String>,
    ) -> Result<(), SignalingError> {
        let env: MessageEnvelope = match serde_json::from_str(raw) {
            Ok(e) => e,
            Err(e) => {
                log::debug!("[Signaling] Mensagem não parseável: {e}");
                return Ok(());
            }
        };

        match env.r#type.as_str() {
            "register_ack" => {
                let ack: RegisterAckMessage = serde_json::from_str(raw)?;
                if ack.status == "ok" {
                    log::info!(
                        "[Signaling] Agente autenticado e registrado com sucesso! ID: {}",
                        ack.agent_id
                    );
                    self.gate.set_online(ack.agent_id);
                    self.gate.set_support_enabled(ack.support_enabled);
                    // A conexão pode ter caído entre o pedido e a resposta.
                    self.gate.support_asked.notify_one();
                    if let Some(credential) = ack.credential {
                        self.store_credential(credential);
                    }
                    self.turn_credentials = ack.turn_credentials;
                } else {
                    let err_msg = ack
                        .message
                        .unwrap_or_else(|| "Motivo não especificado".to_string());
                    return Err(SignalingError::RegistrationRejected(err_msg));
                }
            }

            "incoming_connection" => {
                let inc: IncomingConnectionMessage = serde_json::from_str(raw)?;
                let decision = self
                    .gate
                    .approve(&inc.operator_name, &inc.code, Instant::now());
                log::info!(
                    "[Signaling] Pedido de acesso de {:?} (sessão {}): {decision:?}",
                    inc.operator_name,
                    inc.session_id
                );
                let answer = ConsentMessage {
                    r#type: match decision {
                        Ok(()) => "consent_approved",
                        Err(_) => "consent_denied",
                    }
                    .to_string(),
                    session_id: inc.session_id.clone(),
                    reason: decision.err().map(str::to_string),
                };
                let _ = outbox.send(serde_json::to_string(&answer)?).await;

                if decision.is_ok() && !self.start_session(&inc.session_id, outbox).await {
                    self.gate.session_ended();
                    let failed = DisconnectMessage::new(&inc.session_id, "agent_error");
                    let _ = outbox.send(serde_json::to_string(&failed)?).await;
                }
            }

            "webrtc_answer" => {
                let ans: WebRTCAnswerMessage = serde_json::from_str(raw)?;
                let session_guard = self.active_session.lock().await;
                if let Some(session) = session_guard.as_ref() {
                    if session.session_id == ans.session_id {
                        if let Err(e) = session.set_remote_answer(&ans.sdp).await {
                            log::warn!("[Signaling] Falha ao aplicar SDP Answer: {e}");
                        } else {
                            log::info!("[Signaling] SDP Answer aplicada com sucesso!");
                        }
                    }
                }
            }

            "ice_candidate" => {
                let cand: ICECandidateMessage = serde_json::from_str(raw)?;
                let session_guard = self.active_session.lock().await;
                if let Some(session) = session_guard.as_ref() {
                    if session.session_id == cand.session_id {
                        if let Err(e) = session.add_remote_candidate(&cand.candidate).await {
                            log::debug!("[Signaling] Erro ao adicionar candidato ICE remoto: {e}");
                        }
                    }
                }
            }

            "disconnect" => {
                let disc: DisconnectMessage = serde_json::from_str(raw)?;
                log::info!(
                    "[Signaling] Sessão encerrada pelo peer: {}",
                    disc.session_id
                );
                // Outro pedido pode ter sido cancelado enquanto este atendimento continua.
                if self.is_active(&disc.session_id).await {
                    self.end_session().await;
                }
            }

            "assist_request" => {
                let request: AssistRequestMessage = serde_json::from_str(raw)?;
                let busy = self.diagnosis.as_ref().is_some_and(|d| !d.is_finished());
                // O cliente é avisado antes de qualquer dado sair daqui.
                if !busy && self.is_active(&request.session_id).await && self.gate.share() {
                    log::info!("[Signaling] Diagnóstico pedido para levar ao Claude");
                    let outbox = outbox.clone();
                    self.diagnosis = Some(tokio::spawn(async move {
                        let result = diagnose().await;
                        let answer = AssistReportMessage {
                            r#type: "assist_report".to_string(),
                            session_id: request.session_id,
                            error: result.as_ref().err().map(|e| format!("{e:#}")),
                            report: result.ok(),
                        };
                        if let Ok(json) = serde_json::to_string(&answer) {
                            let _ = outbox.send(json).await;
                        }
                    }));
                }
            }

            "support_ack" => {
                let ack: SupportAckMessage = serde_json::from_str(raw)?;
                self.gate.support_answered(ack.error);
            }

            "support_policy" => {
                let policy: SupportPolicyMessage = serde_json::from_str(raw)?;
                self.gate.set_support_enabled(policy.enabled);
            }

            "pong" => {
                log::trace!("[Signaling] Pong recebido do servidor");
            }

            other => {
                log::debug!("[Signaling] Tipo de mensagem não tratado: {other}");
            }
        }

        Ok(())
    }

    /// Inicializa a sessão WebRTC, já aprovada pelo cliente, e envia a SDP Offer.
    /// Devolve `false` se não foi possível iniciar.
    async fn start_session(
        &mut self,
        session_id: &str,
        outbox: &tokio::sync::mpsc::Sender<String>,
    ) -> bool {
        let ice_servers = self
            .turn_credentials
            .as_ref()
            .map(|t| t.ice_servers.clone())
            .unwrap_or_default();

        match WebRtcSession::new(
            session_id,
            &ice_servers,
            Arc::clone(&self.injector),
            self.config.target_fps,
            self.config.target_bitrate,
            outbox.clone(),
        )
        .await
        {
            Ok(mut session) => {
                match session.create_offer().await {
                    Ok(sdp) => {
                        let offer_msg = WebRTCOfferMessage {
                            r#type: "webrtc_offer".to_string(),
                            session_id: session_id.to_string(),
                            sdp,
                        };
                        if let Ok(json) = serde_json::to_string(&offer_msg) {
                            let _ = outbox.send(json).await;
                        }
                    }
                    Err(e) => {
                        log::error!("[Signaling] Falha ao criar SDP Offer: {e}");
                        session.close().await; // a captura já começou
                        return false;
                    }
                }

                let mut session_guard = self.active_session.lock().await;
                *session_guard = Some(session);
                true
            }
            Err(e) => {
                log::error!("[Signaling] Falha ao inicializar sessão WebRTC: {e}");
                false
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::privacy::consent::Access;
    use tokio::net::TcpListener;
    use tokio_tungstenite::tungstenite::handshake::server::{Request, Response};

    /// Aceita uma conexão, devolve o cabeçalho de identidade e responde ao registro.
    #[allow(clippy::result_large_err)] // assinatura imposta pelo tungstenite
    async fn serve_once(listener: &TcpListener, ack: &str) -> String {
        let (stream, _) = listener.accept().await.unwrap();
        let mut header = String::new();
        let mut ws =
            tokio_tungstenite::accept_hdr_async(stream, |req: &Request, resp: Response| {
                header = req.headers()["authorization"].to_str().unwrap().to_string();
                Ok(resp)
            })
            .await
            .unwrap();
        let register = ws.next().await.unwrap().unwrap();
        assert!(register
            .to_text()
            .unwrap()
            .contains("\"type\":\"register\""));
        ws.send(Message::Text(ack.into())).await.unwrap();
        ws.close(None).await.unwrap();
        while let Some(Ok(_)) = ws.next().await {}
        header
    }

    #[tokio::test]
    async fn without_the_clients_code_no_session_starts() {
        let gate: Arc<ConsentGate> = Arc::default();
        let mut client = SignalingClient::new(
            AgentConfig::default(),
            Authentication::Enroll("tok".into()),
            PathBuf::new(),
            Arc::clone(&gate),
        );
        let (outbox, mut sent) = tokio::sync::mpsc::channel(4);
        let request = r#"{"type":"incoming_connection","session_id":"s1","operator_name":"Ana","code":"errado"}"#;

        for reason in ["closed", "invalid_code"] {
            client
                .process_server_message(request, &outbox)
                .await
                .unwrap();
            let answer: ConsentMessage =
                serde_json::from_str(&sent.try_recv().expect("sem resposta ao servidor")).unwrap();
            assert_eq!(answer.r#type, "consent_denied");
            assert_eq!(answer.session_id, "s1");
            assert_eq!(answer.reason.as_deref(), Some(reason));
            assert!(client.active_session.lock().await.is_none());
            gate.allow(Instant::now());
        }
    }

    #[tokio::test]
    async fn without_a_session_nothing_is_collected() {
        let gate: Arc<ConsentGate> = Arc::default();
        let mut client = SignalingClient::new(
            AgentConfig::default(),
            Authentication::Enroll("tok".into()),
            PathBuf::new(),
            Arc::clone(&gate),
        );
        // O cliente permitiu outro técnico, mas este pedido não é da sessão aberta.
        let now = Instant::now();
        gate.allow(now);
        if let Access::Waiting { code, .. } = gate.access(now) {
            gate.approve("Ana", &code, now).unwrap();
        }
        let (outbox, mut sent) = tokio::sync::mpsc::channel(4);
        let request = r#"{"type":"assist_request","session_id":"s1"}"#;
        client
            .process_server_message(request, &outbox)
            .await
            .unwrap();
        assert!(client.diagnosis.is_none(), "a coleta começou");
        assert!(matches!(
            gate.access(now),
            Access::Active { shared: false, .. }
        ));
        assert!(sent.try_recv().is_err());
    }

    #[tokio::test]
    async fn a_support_request_made_offline_is_sent_and_answered() {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let config = AgentConfig {
            server_url: format!("ws://{}/ws", listener.local_addr().unwrap()),
            ..Default::default()
        };
        let gate: Arc<ConsentGate> = Arc::default();
        gate.ask_support("Impressora \"A\"".into());
        let auth = Authentication::Credential("id.segredo".into());
        let mut client = SignalingClient::new(config, auth, PathBuf::new(), Arc::clone(&gate));
        let running = tokio::spawn(async move { client.run().await });

        let (stream, _) = listener.accept().await.unwrap();
        let mut ws = tokio_tungstenite::accept_async(stream).await.unwrap();
        let ack = r#"{"type":"register_ack","status":"ok","agent_id":"111-222-333","support_enabled":true}"#;
        ws.send(Message::Text(ack.into())).await.unwrap();
        let request = loop {
            let message = ws.next().await.unwrap().unwrap();
            if message.to_text().unwrap().contains("support_request") {
                break message;
            }
        };
        let request: serde_json::Value = serde_json::from_str(request.to_text().unwrap()).unwrap();
        assert_eq!(request["description"], "Impressora \"A\"");
        ws.send(Message::Text(r#"{"type":"support_ack"}"#.into()))
            .await
            .unwrap();
        while gate.support() != Support::Sent {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
        assert_eq!(gate.agent_id(), "111-222-333");
        assert!(gate.support_enabled(), "o servidor liberou o botão");

        // A empresa desligou o botão com o programa aberto.
        ws.send(Message::Text(
            r#"{"type":"support_policy","enabled":false}"#.into(),
        ))
        .await
        .unwrap();
        while gate.support_enabled() {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
        running.abort();
    }

    #[tokio::test]
    async fn enrolls_once_then_reconnects_with_the_saved_credential() {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let config = AgentConfig {
            server_url: format!("ws://{}/ws", listener.local_addr().unwrap()),
            ..Default::default()
        };
        let dir = std::env::temp_dir().join(format!("velodesk-client-{}", std::process::id()));
        let path = dir.join("device.json");
        let mut client = SignalingClient::new(
            config,
            Authentication::Enroll("tok".into()),
            path.clone(),
            Arc::default(),
        );
        let running = tokio::spawn(async move { client.run().await });

        let ack = r#"{"type":"register_ack","status":"ok","agent_id":"111-222-333","credential":"id.segredo"}"#;
        assert_eq!(serve_once(&listener, ack).await, "Enroll tok");
        let ack = r#"{"type":"register_ack","status":"ok","agent_id":"111-222-333"}"#;
        assert_eq!(serve_once(&listener, ack).await, "Bearer id.segredo");
        running.abort();

        let saved = crate::identity::load(&path).unwrap().unwrap();
        assert_eq!(saved.enrollment_token, "tok");
        assert_eq!(saved.credential, "id.segredo");
        std::fs::remove_dir_all(dir).unwrap();
    }
}
