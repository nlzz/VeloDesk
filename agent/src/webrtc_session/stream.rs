//! Transmissão da tela: captura, codifica e envia numa thread própria, para não travar a rede.

use crate::capture::ScreenCapturer;
use crate::encoder::MftEncoder;
use rtc::interceptor::{Interceptor, Packet, StreamInfo, TaggedPacket};
use rtc::rtcp::payload_feedbacks::full_intra_request::FullIntraRequest;
use rtc::rtcp::payload_feedbacks::picture_loss_indication::PictureLossIndication;
use rtc::rtp::packetizer::Packetizer;
use rtc::sansio::Protocol;
use std::collections::VecDeque;
use std::sync::atomic::{AtomicBool, Ordering::Relaxed};
use std::sync::Arc;
use std::time::{Duration, Instant};
use tokio::runtime::Handle;
use tokio::sync::oneshot;
use webrtc::media_stream::track_local::static_rtp::TrackLocalStaticRTP;
use webrtc::media_stream::track_local::TrackLocal;
use windows::Win32::System::Com::{CoInitializeEx, COINIT_MULTITHREADED};

pub const CLOCK_RATE: u32 = 90_000;
/// Depois da última mudança, reenvia alguns quadros para a imagem parada ganhar nitidez
const SHARPEN_FRAMES: u32 = 10;
/// Tela parada também envia: sem quadros por 3 s, o navegador pede a imagem inteira de novo
const STILL_INTERVAL: Duration = Duration::from_secs(1);

/// Sinais entre a sessão e a thread de vídeo
#[derive(Default)]
pub struct StreamControl {
    /// A sessão terminou: a captura precisa parar
    pub stopped: AtomicBool,
    /// Há um navegador recebendo; antes disso nada é enviado
    pub connected: AtomicBool,
    /// O próximo quadro precisa ser decodificável sozinho
    pub keyframe: AtomicBool,
}

// shortcut: taxa de bits fixa; ajustar à rede quando um cliente com internet lenta vir a imagem travar.
pub struct VideoStreamer {
    pub track: Arc<TrackLocalStaticRTP>,
    pub packetizer: Box<dyn Packetizer + Send>,
    pub control: Arc<StreamControl>,
    pub fps: u32,
    pub bitrate: u32,
}

impl VideoStreamer {
    /// Abre a captura e o codificador e começa a transmitir; falha se um dos dois não funcionar
    pub async fn start(self) -> anyhow::Result<()> {
        let (ready, started) = oneshot::channel();
        let runtime = Handle::current();
        std::thread::Builder::new()
            .name("velodesk-video".into())
            .spawn(move || {
                // SAFETY: inicia o COM nesta thread, que é a única a usar a captura e o codificador.
                let _ = unsafe { CoInitializeEx(None, COINIT_MULTITHREADED) };
                match self.open() {
                    Ok((capturer, encoder)) => {
                        let _ = ready.send(Ok(()));
                        self.run(capturer, encoder, runtime);
                    }
                    Err(e) => {
                        let _ = ready.send(Err(e));
                    }
                }
            })?;
        started.await??;
        Ok(())
    }

    fn open(&self) -> windows::core::Result<(ScreenCapturer, MftEncoder)> {
        let mut capturer = ScreenCapturer::new()?;
        for _ in 0..20 {
            if capturer.capture(100)? {
                break;
            }
        }
        let frame = capturer.frame();
        let encoder = MftEncoder::new(frame.width, frame.height, self.fps, self.bitrate)?;
        Ok((capturer, encoder))
    }

    fn run(mut self, mut capturer: ScreenCapturer, mut encoder: MftEncoder, runtime: Handle) {
        let begin = Instant::now();
        let frame_time = Duration::from_secs(1) / self.fps;
        let mut sent_ticks = 0u64;
        let mut last_sent = begin;
        let mut sharpen = 0;
        let mut failing = false;

        while !self.control.stopped.load(Relaxed) {
            if !self.control.connected.load(Relaxed) {
                std::thread::sleep(Duration::from_millis(20));
                continue;
            }
            let tick = Instant::now();
            let changed = match capturer.capture(frame_time.as_millis() as u32) {
                Ok(changed) => changed,
                Err(e) => {
                    // Normal durante o UAC e a tela bloqueada, que este processo não pode ver.
                    if !std::mem::replace(&mut failing, true) {
                        log::warn!("[Video] Captura interrompida; tentando de novo: {e}");
                    }
                    std::thread::sleep(Duration::from_millis(200));
                    continue;
                }
            };
            if std::mem::take(&mut failing) {
                log::info!("[Video] Captura retomada");
            }

            let keyframe = self.control.keyframe.swap(false, Relaxed);
            if changed {
                sharpen = SHARPEN_FRAMES;
            } else if sharpen > 0 {
                sharpen -= 1;
            } else if !keyframe && last_sent.elapsed() < STILL_INTERVAL {
                continue;
            }
            last_sent = tick;

            let frame = capturer.frame();
            let time = begin.elapsed();
            let encoded = if encoder.size == (frame.width, frame.height) {
                encoder.encode(frame, time, keyframe)
            } else {
                MftEncoder::new(frame.width, frame.height, self.fps, self.bitrate).and_then(|new| {
                    encoder = new;
                    encoder.encode(frame, time, true)
                })
            };
            let data = match encoded {
                Ok(data) => data,
                Err(e) => {
                    log::error!("[Video] Falha ao codificar a tela: {e}");
                    self.control.keyframe.store(true, Relaxed);
                    std::thread::sleep(Duration::from_secs(1));
                    continue;
                }
            };

            // O tempo do RTP acompanha o relógio, e não a contagem de quadros: a tela pode ficar parada.
            let ticks = (time.as_micros() * CLOCK_RATE as u128 / 1_000_000) as u64;
            self.packetizer.skip_samples((ticks - sent_ticks) as u32);
            sent_ticks = ticks;
            match self.packetizer.packetize(tick, &data.into(), 0) {
                Ok(packets) => runtime.block_on(async {
                    for packet in packets {
                        if let Err(e) = self.track.write_rtp(packet).await {
                            log::debug!("[Video] Pacote não enviado: {e}");
                        }
                    }
                }),
                Err(e) => log::error!("[Video] Falha ao empacotar o vídeo: {e}"),
            }
            std::thread::sleep(frame_time.saturating_sub(tick.elapsed()));
        }
        log::info!("[Video] Transmissão da tela encerrada");
    }
}

/// Observa os pedidos de quadro-chave do navegador (PLI e FIR) sem alterar o tráfego
pub struct KeyframeRequests {
    control: Arc<StreamControl>,
    reads: VecDeque<TaggedPacket>,
    writes: VecDeque<TaggedPacket>,
}

impl KeyframeRequests {
    pub fn new(control: Arc<StreamControl>) -> Self {
        Self {
            control,
            reads: VecDeque::new(),
            writes: VecDeque::new(),
        }
    }
}

impl Protocol<TaggedPacket, TaggedPacket, ()> for KeyframeRequests {
    type Rout = TaggedPacket;
    type Wout = TaggedPacket;
    type Eout = ();
    type Error = rtc::shared::error::Error;
    type Time = Instant;

    fn handle_read(&mut self, msg: TaggedPacket) -> Result<(), Self::Error> {
        if let Packet::Rtcp(packets) = &msg.message.packet {
            if packets.iter().any(|p| {
                p.as_any().is::<PictureLossIndication>() || p.as_any().is::<FullIntraRequest>()
            }) {
                self.control.keyframe.store(true, Relaxed);
            }
        }
        self.reads.push_back(msg);
        Ok(())
    }

    fn poll_read(&mut self) -> Option<Self::Rout> {
        self.reads.pop_front()
    }

    fn handle_write(&mut self, msg: TaggedPacket) -> Result<(), Self::Error> {
        self.writes.push_back(msg);
        Ok(())
    }

    fn poll_write(&mut self) -> Option<Self::Wout> {
        self.writes.pop_front()
    }
}

impl Interceptor for KeyframeRequests {
    fn bind_local_stream(&mut self, _info: &StreamInfo) {}
    fn unbind_local_stream(&mut self, _info: &StreamInfo) {}
    fn bind_remote_stream(&mut self, _info: &StreamInfo) {}
    fn unbind_remote_stream(&mut self, _info: &StreamInfo) {}
}

#[cfg(test)]
mod tests {
    use super::*;
    use rtc::interceptor::AttributedPacket;
    use rtc::rtcp::receiver_report::ReceiverReport;
    use rtc::shared::TransportContext;

    #[test]
    fn only_a_keyframe_request_asks_for_a_keyframe() {
        let control = Arc::new(StreamControl::default());
        let mut requests = KeyframeRequests::new(Arc::clone(&control));
        let packets: [(Box<dyn rtc::rtcp::Packet>, bool); 3] = [
            (Box::new(ReceiverReport::default()), false),
            (Box::new(PictureLossIndication::default()), true),
            (Box::new(FullIntraRequest::default()), true),
        ];
        for (packet, expected) in packets {
            let message = AttributedPacket::new(Packet::Rtcp(vec![packet]));
            let tagged = TaggedPacket {
                now: Instant::now(),
                transport: TransportContext::default(),
                message,
            };
            requests.handle_read(tagged).unwrap();
            assert_eq!(control.keyframe.swap(false, Relaxed), expected);
            assert!(requests.poll_read().is_some(), "o tráfego precisa seguir");
        }
    }
}
