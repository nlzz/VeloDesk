//! Gerenciador de Sessão WebRTC (PeerConnection, SDP Offer/Answer e ICE).

pub mod datachannel;
pub mod stream;

use crate::input::InputInjector;
use crate::protocol::signaling::{ICECandidateMessage, ICEServer};
use datachannel::RemoteInput;
use rtc::ice::mdns::MulticastDnsMode;
use rtc::interceptor::{Registry, Slot};
use rtc::media_stream::MediaStreamTrack;
use rtc::peer_connection::configuration::interceptor_registry::register_default_interceptors;
use rtc::peer_connection::configuration::media_engine::{MediaEngine, MIME_TYPE_H264};
use rtc::peer_connection::configuration::setting_engine::SettingEngineBuilder;
use rtc::peer_connection::configuration::RTCConfigurationBuilder;
use rtc::peer_connection::sdp::RTCSessionDescription;
use rtc::peer_connection::transport::{RTCIceCandidate, RTCIceCandidateInit, RTCIceServer};
use rtc::rtp::packetizer::new_packetizer;
use rtc::rtp::sequence::new_random_sequencer;
use rtc::rtp_transceiver::rtp_sender::{
    RTCRtpCodec, RTCRtpCodecParameters, RTCRtpCodingParameters, RTCRtpEncodingParameters,
    RtpCodecKind,
};
use std::sync::atomic::Ordering;
use std::sync::Arc;
use std::time::Instant;
use stream::{KeyframeRequests, StreamControl, VideoStreamer, CLOCK_RATE};
use thiserror::Error;
use tokio::sync::mpsc;
use webrtc::media_stream::track_local::static_rtp::TrackLocalStaticRTP;
use webrtc::media_stream::track_local::TrackLocal;
use webrtc::peer_connection::{
    PeerConnection, PeerConnectionBuilder, PeerConnectionEventHandler, RTCIceGatheringState,
    RTCPeerConnectionIceEvent, RTCPeerConnectionState,
};

/// Erros relacionados ao ciclo de vida da sessão WebRTC
#[derive(Debug, Error)]
pub enum WebRtcError {
    /// Falha na inicialização da PeerConnection
    #[error("Falha ao criar PeerConnection: {0}")]
    PeerConnectionFailed(String),
    /// Falha na negociação SDP
    #[error("Falha ao negociar SDP (Offer/Answer): {0}")]
    SdpNegotiationFailed(String),
    /// Falha ao adicionar candidato ICE
    #[error("Falha ao processar candidato ICE: {0}")]
    IceCandidateFailed(String),
    /// Captura ou codificador de vídeo indisponível
    #[error("Falha ao iniciar a transmissão da tela: {0}")]
    VideoFailed(String),
}

/// Candidato de rede deste agente, no formato que o navegador entende
fn candidate_message(session_id: &str, candidate: &RTCIceCandidate) -> Option<String> {
    let message = ICECandidateMessage {
        r#type: "ice_candidate".to_string(),
        session_id: session_id.to_string(),
        candidate: serde_json::to_value(candidate.to_json().ok()?).ok()?,
    };
    serde_json::to_string(&message).ok()
}

/// Manipulador de eventos da PeerConnection
#[derive(Clone)]
struct WebRtcEventHandler {
    session_id: String,
    outbox_tx: mpsc::Sender<String>,
    input: Arc<RemoteInput>,
    control: Arc<StreamControl>,
}

#[async_trait::async_trait]
impl PeerConnectionEventHandler for WebRtcEventHandler {
    async fn on_ice_candidate(&self, event: RTCPeerConnectionIceEvent) {
        if let Some(json) = candidate_message(&self.session_id, &event.candidate) {
            let _ = self.outbox_tx.send(json).await;
        }
    }

    async fn on_ice_gathering_state_change(&self, state: RTCIceGatheringState) {
        log::debug!("[WebRTC] ICE Gathering State: {:?}", state);
    }

    async fn on_connection_state_change(&self, state: RTCPeerConnectionState) {
        log::info!("[WebRTC] Peer Connection State: {:?}", state);
        let connected = state == RTCPeerConnectionState::Connected;
        // Quem acabou de conectar não tem imagem anterior para completar.
        self.control.keyframe.fetch_or(connected, Ordering::Relaxed);
        self.control.connected.store(connected, Ordering::Relaxed);
        if !connected {
            self.input.release_all(); // sem rede, o "soltar" do operador não chega
        }
    }
}

/// Sessão WebRTC completa associada a um técnico conectado
pub struct WebRtcSession {
    /// Identificador único da sessão
    pub session_id: String,
    peer_connection: Arc<dyn PeerConnection>,
    control: Arc<StreamControl>,
}

/// A captura da tela nunca sobrevive à sessão, mesmo se ela for descartada sem `close`
impl Drop for WebRtcSession {
    fn drop(&mut self) {
        self.control.stopped.store(true, Ordering::Relaxed);
    }
}

impl WebRtcSession {
    /// Constrói e inicializa uma nova sessão WebRTC configurada com STUN/TURN
    pub async fn new(
        session_id: &str,
        ice_servers: &[ICEServer],
        injector: Arc<dyn InputInjector>,
        fps: u32,
        bitrate: u32,
        outbox_tx: mpsc::Sender<String>,
    ) -> Result<Self, WebRtcError> {
        let control = Arc::new(StreamControl::default());
        let input = Arc::new(RemoteInput::new(injector));

        // 1. Configura MediaEngine com H.264
        let mut media_engine = MediaEngine::default();
        let video_codec = RTCRtpCodecParameters {
            rtp_codec: RTCRtpCodec {
                mime_type: MIME_TYPE_H264.to_string(),
                clock_rate: CLOCK_RATE,
                channels: 0,
                sdp_fmtp_line:
                    "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
                        .to_string(),
                rtcp_feedback: vec![],
            },
            payload_type: 102,
        };
        media_engine
            .register_codec(video_codec.clone(), RtpCodecKind::Video)
            .map_err(|e| WebRtcError::PeerConnectionFailed(e.to_string()))?;

        let registry = register_default_interceptors(Registry::new(), &mut media_engine)
            .map_err(|e| WebRtcError::PeerConnectionFailed(e.to_string()))?
            .with(
                Slot::from(14_000),
                KeyframeRequests::new(Arc::clone(&control)),
            );

        // 2. Converte servidores ICE da sinalização para o WebRTC
        let mut rtc_ice_servers = Vec::new();
        for s in ice_servers {
            rtc_ice_servers.push(RTCIceServer {
                urls: s.urls.clone(),
                username: s.username.clone().unwrap_or_default(),
                credential: s.credential.clone().unwrap_or_default(),
            });
        }

        if rtc_ice_servers.is_empty() {
            rtc_ice_servers.push(RTCIceServer {
                urls: vec!["stun:stun.l.google.com:19302".to_string()],
                ..Default::default()
            });
        }

        let config = RTCConfigurationBuilder::new()
            .with_ice_servers(rtc_ice_servers)
            .build();

        let handler = Arc::new(WebRtcEventHandler {
            session_id: session_id.to_string(),
            outbox_tx,
            input: Arc::clone(&input),
            control: Arc::clone(&control),
        });

        // Procurar nomes ".local" exige multicast; numa rede que o recusa, a sessão inteira falharia.
        let settings = SettingEngineBuilder::new()
            .with_multicast_dns_mode(MulticastDnsMode::Disabled)
            .build();

        // 3. Constrói a PeerConnection
        let pc = PeerConnectionBuilder::new()
            .with_configuration(config)
            .with_media_engine(media_engine)
            .with_setting_engine(settings)
            .with_interceptor_registry(registry)
            .with_handler(handler)
            .with_udp_addrs(vec!["0.0.0.0:0".to_string()])
            .build()
            .await
            .map_err(|e| WebRtcError::PeerConnectionFailed(e.to_string()))?;

        // 4. Cria a trilha de vídeo H.264
        let ssrc = 1001;
        let codec = video_codec.rtp_codec;
        let packetizer = new_packetizer(
            Instant::now(),
            1200,
            video_codec.payload_type,
            ssrc,
            codec
                .payloader()
                .map_err(|e| WebRtcError::PeerConnectionFailed(e.to_string()))?,
            Box::new(new_random_sequencer()),
            CLOCK_RATE,
        );
        let track = Arc::new(TrackLocalStaticRTP::new(MediaStreamTrack::new(
            "velodesk-stream".to_string(),
            "velodesk-video".to_string(),
            "VeloDesk Desktop".to_string(),
            RtpCodecKind::Video,
            vec![RTCRtpEncodingParameters {
                rtp_coding_parameters: RTCRtpCodingParameters {
                    ssrc: Some(ssrc),
                    ..Default::default()
                },
                codec,
                ..Default::default()
            }],
        )));
        pc.add_track(Arc::clone(&track) as Arc<dyn TrackLocal>)
            .await
            .map_err(|e| WebRtcError::PeerConnectionFailed(e.to_string()))?;

        // 5. Só o agente abre os canais, ordenados e com reenvio: um clique perdido ou uma tecla
        // que não sobe custam mais que o atraso de um reenvio.
        for label in ["velodesk-input", "velodesk-control"] {
            let channel = pc
                .create_data_channel(label, None)
                .await
                .map_err(|e| WebRtcError::PeerConnectionFailed(e.to_string()))?;
            Arc::clone(&input).listen(channel);
        }

        // 6. Abre a captura e o codificador; a transmissão começa quando o operador conectar
        let session = Self {
            session_id: session_id.to_string(),
            peer_connection: Arc::new(pc),
            control: Arc::clone(&control),
        };
        VideoStreamer {
            track,
            packetizer: Box::new(packetizer),
            control,
            fps,
            bitrate,
        }
        .start()
        .await
        .map_err(|e| WebRtcError::VideoFailed(e.to_string()))?;
        Ok(session)
    }

    /// Cria uma SDP Offer para iniciar a negociação com o operador
    pub async fn create_offer(&self) -> Result<String, WebRtcError> {
        let offer = self
            .peer_connection
            .create_offer(None)
            .await
            .map_err(|e| WebRtcError::SdpNegotiationFailed(e.to_string()))?;

        self.peer_connection
            .set_local_description(offer.clone())
            .await
            .map_err(|e| WebRtcError::SdpNegotiationFailed(e.to_string()))?;

        Ok(offer.sdp)
    }

    /// Aplica a SDP Answer retornada pelo operador
    pub async fn set_remote_answer(&self, sdp: &str) -> Result<(), WebRtcError> {
        let desc = RTCSessionDescription::answer(sdp.to_string())
            .map_err(|e| WebRtcError::SdpNegotiationFailed(e.to_string()))?;
        self.peer_connection
            .set_remote_description(desc)
            .await
            .map_err(|e| WebRtcError::SdpNegotiationFailed(e.to_string()))?;
        Ok(())
    }

    /// Adiciona um candidato ICE recebido do operador via sinalização
    pub async fn add_remote_candidate(
        &self,
        cand_json: &serde_json::Value,
    ) -> Result<(), WebRtcError> {
        let candidate_str = if let Some(s) = cand_json.get("candidate").and_then(|v| v.as_str()) {
            s.to_string()
        } else if let Some(s) = cand_json.as_str() {
            s.to_string()
        } else {
            return Ok(());
        };

        let sdp_mid = cand_json
            .get("sdpMid")
            .and_then(|v| v.as_str())
            .map(|s| s.to_string());
        let sdp_mline_index = cand_json
            .get("sdpMLineIndex")
            .and_then(|v| v.as_u64())
            .map(|n| n as u16);

        let init = RTCIceCandidateInit {
            candidate: candidate_str,
            sdp_mid,
            sdp_mline_index,
            username_fragment: None,
            url: None,
        };

        self.peer_connection
            .add_ice_candidate(init)
            .await
            .map_err(|e| WebRtcError::IceCandidateFailed(e.to_string()))?;

        Ok(())
    }

    /// Encerra a sessão e desliga a captura e streaming
    pub async fn close(&mut self) {
        self.control.stopped.store(true, Ordering::Relaxed);
        let _ = self.peer_connection.close().await;
        log::info!("[WebRTC] Sessão {} encerrada com sucesso", self.session_id);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use rtc::peer_connection::transport::{RTCIceCandidateType, RTCIceProtocol};

    #[tokio::test]
    async fn a_session_starts_without_multicast() {
        // Sem monitor (servidor de integração), não há o que transmitir.
        if crate::capture::ScreenCapturer::new().is_err() {
            return;
        }
        let (outbox, _sent) = mpsc::channel(32);
        let injector = Arc::new(crate::input::DefaultInputInjector::new());
        let mut session = WebRtcSession::new("s1", &[], injector, 30, 4_000_000, outbox)
            .await
            .unwrap();
        let sdp = session.create_offer().await.unwrap();
        session.close().await;
        assert!(sdp.contains("m=video"), "{sdp}");
        assert!(!sdp.contains(".local"), "{sdp}");
    }

    #[test]
    fn candidates_use_the_browser_format() {
        let candidate = RTCIceCandidate {
            foundation: "1".into(),
            address: "192.0.2.10".into(),
            port: 5000,
            component: 1,
            protocol: RTCIceProtocol::Udp,
            typ: RTCIceCandidateType::Host,
            ..Default::default()
        };
        let json = candidate_message("s1", &candidate).unwrap();
        let message: serde_json::Value = serde_json::from_str(&json).unwrap();
        let sent = &message["candidate"];
        let line = sent["candidate"].as_str().unwrap_or_default();
        assert!(line.starts_with("candidate:1 1 udp"), "{json}");
        assert!(line.contains("192.0.2.10 5000"), "{json}");
        assert_eq!(sent["sdpMLineIndex"], 0, "{json}");
    }
}
