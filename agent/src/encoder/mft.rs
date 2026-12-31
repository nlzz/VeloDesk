//! Codificador H.264 da Microsoft (Media Foundation Transform), em modo de baixa latência.

use crate::capture::Frame;
use crate::encoder::mft_interop::{pack_u64, MfGuard};
use std::mem::ManuallyDrop;
use std::time::Duration;
use windows::core::{Interface, Result, GUID};
use windows::Win32::Media::MediaFoundation::*;
use windows::Win32::System::Com::{CoCreateInstance, CLSCTX_INPROC_SERVER};
use windows::Win32::System::Variant::VARIANT;

/// Codificador para um tamanho fixo de imagem. Use na thread que o criou, com COM iniciado.
// shortcut: codifica na CPU; usar a MFT da placa de vídeo se o PC do cliente não acompanhar.
pub struct MftEncoder {
    transform: IMFTransform,
    codec: ICodecAPI,
    /// Tamanho da imagem aceita
    pub size: (u32, u32),
    frame_duration: i64,
    output_size: u32,
    _media_foundation: MfGuard, // por último: os objetos acima são liberados antes
}

impl MftEncoder {
    /// Prepara o codificador para imagens NV12 de `width` x `height`
    pub fn new(width: u32, height: u32, fps: u32, bitrate: u32) -> Result<Self> {
        let media_foundation = MfGuard::new()?;
        // SAFETY: objetos COM criados e usados na mesma thread.
        unsafe {
            let transform: IMFTransform =
                CoCreateInstance(&CLSID_MSH264EncoderMFT, None, CLSCTX_INPROC_SERVER)?;
            let codec: ICodecAPI = transform.cast()?;
            let rate_control = eAVEncCommonRateControlMode_PeakConstrainedVBR.0 as u32;
            for (property, value) in [
                (CODECAPI_AVLowLatencyMode, VARIANT::from(true)),
                // Sem limite, o Windows usa uma thread por núcleo e gasta quase o dobro de CPU por imagem.
                (CODECAPI_AVEncNumWorkerThreads, VARIANT::from(2u32)),
                (
                    CODECAPI_AVEncCommonRateControlMode,
                    VARIANT::from(rate_control),
                ),
                (CODECAPI_AVEncCommonMaxBitRate, VARIANT::from(bitrate * 2)),
                (CODECAPI_AVEncMPVGOPSize, VARIANT::from(fps * 10)),
            ] {
                codec.SetValue(&property, &value)?;
            }

            let video_type = |subtype: &GUID| -> Result<IMFMediaType> {
                let media = MFCreateMediaType()?;
                media.SetGUID(&MF_MT_MAJOR_TYPE, &MFMediaType_Video)?;
                media.SetGUID(&MF_MT_SUBTYPE, subtype)?;
                media.SetUINT64(&MF_MT_FRAME_SIZE, pack_u64(width, height))?;
                media.SetUINT64(&MF_MT_FRAME_RATE, pack_u64(fps, 1))?;
                media.SetUINT32(&MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive.0 as u32)?;
                media.SetUINT32(&MF_MT_VIDEO_NOMINAL_RANGE, MFNominalRange_16_235.0 as u32)?;
                media.SetUINT32(&MF_MT_YUV_MATRIX, MFVideoTransferMatrix_BT709.0 as u32)?;
                Ok(media)
            };
            // O codificador exige a saída antes da entrada.
            let output = video_type(&MFVideoFormat_H264)?;
            output.SetUINT32(&MF_MT_AVG_BITRATE, bitrate)?;
            output.SetUINT32(&MF_MT_MPEG2_PROFILE, eAVEncH264VProfile_Base.0 as u32)?;
            transform.SetOutputType(0, &output, 0)?;
            transform.SetInputType(0, &video_type(&MFVideoFormat_NV12)?, 0)?;
            transform.ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0)?;

            Ok(Self {
                output_size: transform.GetOutputStreamInfo(0)?.cbSize,
                transform,
                codec,
                size: (width, height),
                frame_duration: 10_000_000 / fps as i64,
                _media_foundation: media_foundation,
            })
        }
    }

    /// Codifica uma imagem e devolve o trecho H.264 (Annex B). `time` conta do início da transmissão.
    pub fn encode(&mut self, frame: &Frame, time: Duration, keyframe: bool) -> Result<Vec<u8>> {
        // SAFETY: os buffers têm o tamanho informado e só são lidos entre Lock e Unlock.
        unsafe {
            if keyframe {
                self.codec
                    .SetValue(&CODECAPI_AVEncVideoForceKeyFrame, &VARIANT::from(1u32))?;
            }
            let (input, buffer) = new_sample(frame.data.len() as u32)?;
            let mut data = std::ptr::null_mut();
            buffer.Lock(&mut data, None, None)?;
            std::ptr::copy_nonoverlapping(frame.data.as_ptr(), data, frame.data.len());
            buffer.Unlock()?;
            buffer.SetCurrentLength(frame.data.len() as u32)?;
            input.SetSampleTime((time.as_nanos() / 100) as i64)?;
            input.SetSampleDuration(self.frame_duration)?;
            self.transform.ProcessInput(0, &input, 0)?;

            let mut stream = Vec::new();
            loop {
                let (output, buffer) = new_sample(self.output_size)?;
                let mut slot = [MFT_OUTPUT_DATA_BUFFER {
                    pSample: ManuallyDrop::new(Some(output)),
                    ..Default::default()
                }];
                let result = self.transform.ProcessOutput(0, &mut slot, &mut 0);
                let [slot] = slot;
                drop(ManuallyDrop::into_inner(slot.pSample));
                drop(ManuallyDrop::into_inner(slot.pEvents));
                match result {
                    Err(e) if e.code() == MF_E_TRANSFORM_NEED_MORE_INPUT => return Ok(stream),
                    other => other?,
                }
                let (mut data, mut length) = (std::ptr::null_mut(), 0);
                buffer.Lock(&mut data, None, Some(&mut length))?;
                stream.extend_from_slice(std::slice::from_raw_parts(data, length as usize));
                buffer.Unlock()?;
            }
        }
    }
}

unsafe fn new_sample(size: u32) -> Result<(IMFSample, IMFMediaBuffer)> {
    let (sample, buffer) = (MFCreateSample()?, MFCreateMemoryBuffer(size)?);
    sample.AddBuffer(&buffer)?;
    Ok((sample, buffer))
}

#[cfg(test)]
mod tests {
    use super::*;
    use windows::Win32::System::Com::{CoInitializeEx, COINIT_MULTITHREADED};

    const SIZE: (u32, u32) = (640, 480);

    fn encoder() -> MftEncoder {
        // SAFETY: sem ponteiros; repetir a chamada na mesma thread é permitido.
        let _ = unsafe { CoInitializeEx(None, COINIT_MULTITHREADED) };
        MftEncoder::new(SIZE.0, SIZE.1, 30, 4_000_000).unwrap()
    }

    fn frame(pixel: impl FnMut(u32) -> u8) -> Frame {
        Frame {
            width: SIZE.0,
            height: SIZE.1,
            data: (0..SIZE.0 * SIZE.1 * 3 / 2).map(pixel).collect(),
        }
    }

    /// Tipos das unidades do trecho: 7 = SPS, 8 = PPS, 5 = quadro-chave, 1 = quadro comum
    fn units(stream: &[u8]) -> Vec<u8> {
        stream
            .windows(4)
            .filter(|w| w[..3] == [0, 0, 1])
            .map(|w| w[3] & 0x1F)
            .collect()
    }

    #[test]
    fn the_stream_depends_on_the_image() {
        let size = |f: Frame| encoder().encode(&f, Duration::ZERO, true).unwrap().len();
        let flat = size(frame(|_| 128));
        let detailed = size(frame(|i| (i.wrapping_mul(2654435761) >> 24) as u8));
        assert!(
            detailed > flat * 10,
            "liso: {flat} bytes, detalhado: {detailed} bytes"
        );
    }

    #[test]
    fn every_frame_comes_out_at_once_and_keyframes_on_request() {
        let mut encoder = encoder();
        for n in 0..12u32 {
            let requested = n == 0 || n == 7;
            let time = Duration::from_millis(33 * n as u64);
            let image = frame(|i| ((i + n * 5) % 200) as u8);
            let units = units(&encoder.encode(&image, time, requested).unwrap());
            // Cada thread do codificador gera uma fatia da imagem.
            let slices = units.iter().filter(|t| [1, 5].contains(*t)).count();
            assert!(slices <= 2, "{n}: {slices} fatias");
            if requested {
                assert!(
                    [7, 8, 5].iter().all(|t| units.contains(t)),
                    "{n}: {units:?}"
                );
            } else {
                assert!(units.contains(&1) && !units.contains(&5), "{n}: {units:?}");
            }
        }
    }
}
