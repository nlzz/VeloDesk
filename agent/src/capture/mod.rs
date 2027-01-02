//! Captura do monitor principal via DXGI Desktop Duplication.

use crate::service::desktop;
use std::time::{Duration, Instant};
use windows::core::{Interface, Result};
use windows::Win32::Foundation::HMODULE;
use windows::Win32::Graphics::Direct3D::D3D_DRIVER_TYPE_UNKNOWN;
use windows::Win32::Graphics::Direct3D11::*;
use windows::Win32::Graphics::Dxgi::*;

/// Imagem em NV12, o formato que o codificador H.264 do Windows aceita. Lados sempre pares.
#[derive(Default)]
pub struct Frame {
    pub width: u32,
    pub height: u32,
    pub data: Vec<u8>,
}

impl Frame {
    /// Converte BGRA para NV12 (BT.709, faixa limitada), reaproveitando a memória
    fn update_from_bgra(&mut self, bgra: &[u8], pitch: usize, width: u32, height: u32) {
        (self.width, self.height) = (width & !1, height & !1);
        let (w, h) = (self.width as usize, self.height as usize);
        self.data.resize(w * h * 3 / 2, 0);
        let (luma, chroma) = self.data.split_at_mut(w * h);

        for (y, out) in luma.chunks_exact_mut(w).enumerate() {
            let row = &bgra[y * pitch..][..w * 4];
            for (px, out) in row.as_chunks::<4>().0.iter().zip(out) {
                let (b, g, r) = (px[0] as i32, px[1] as i32, px[2] as i32);
                *out = (16 + ((11966 * r + 40254 * g + 4064 * b + 32768) >> 16)) as u8;
            }
        }
        for (y, out) in chroma.chunks_exact_mut(w).enumerate() {
            let top = &bgra[y * 2 * pitch..][..w * 4];
            let bottom = &bgra[(y * 2 + 1) * pitch..][..w * 4];
            let rows = top.as_chunks::<8>().0.iter().zip(bottom.as_chunks::<8>().0);
            for ((t, d), out) in rows.zip(out.as_chunks_mut::<2>().0) {
                let sum = |c: usize| t[c] as i32 + t[c + 4] as i32 + d[c] as i32 + d[c + 4] as i32;
                let (b, g, r) = (sum(0), sum(1), sum(2)); // quatro pixels: divide por 4 no deslocamento
                out[0] = (128 + ((-6595 * r - 22189 * g + 28784 * b + 131072) >> 18)) as u8;
                out[1] = (128 + ((28784 * r - 26145 * g - 2639 * b + 131072) >> 18)) as u8;
            }
        }
    }
}

/// Logo depois de abrir a captura, a primeira imagem costuma vir preta e a certa chega em seguida
const BLACK_WAIT: Duration = Duration::from_secs(1);

/// Decide se a imagem recebida vale. Depois de reabrir, a primeira vale mesmo sem novidade na tela:
/// senão o técnico continuaria vendo a anterior.
fn accept(reopened_at: Option<Instant>, has_news: bool, black: bool, now: Instant) -> bool {
    match reopened_at {
        None => has_news,
        Some(at) => !black || now.saturating_duration_since(at) >= BLACK_WAIT,
    }
}

/// Captura o monitor principal e guarda a última imagem
// shortcut: só o monitor principal, em pé e sem o ponteiro do mouse; ampliar quando um atendimento precisar.
pub struct ScreenCapturer {
    source: Option<Source>,
    /// Desde quando a captura reaberta espera a primeira imagem que valha
    reopened_at: Option<Instant>,
    frame: Frame,
}

impl ScreenCapturer {
    /// Abre a captura; falha se não houver monitor ou permissão
    pub fn new() -> Result<Self> {
        Ok(Self {
            source: Some(Source::open()?),
            reopened_at: Some(Instant::now()),
            frame: Frame::default(),
        })
    }

    /// Última imagem capturada; vazia antes da primeira
    pub fn frame(&self) -> &Frame {
        &self.frame
    }

    /// Espera uma mudança na tela por até `timeout_ms` e diz se há imagem nova
    pub fn capture(&mut self, timeout_ms: u32) -> Result<bool> {
        let source = match &mut self.source {
            Some(source) => source,
            None => {
                let source = Source::open()?;
                self.reopened_at.get_or_insert_with(Instant::now);
                self.source.insert(source)
            }
        };
        match source.capture(timeout_ms, self.reopened_at, &mut self.frame) {
            Err(e) if e.code() == DXGI_ERROR_WAIT_TIMEOUT => {
                // Só veio a imagem preta: numa captura nova ela já terá esperado o bastante.
                if self
                    .reopened_at
                    .is_some_and(|at| at.elapsed() >= BLACK_WAIT)
                {
                    self.source = None;
                }
                Ok(false)
            }
            Err(e) => {
                // UAC, tela bloqueada e troca de resolução invalidam a captura: reabre na próxima chamada.
                self.source = None;
                Err(e)
            }
            Ok(changed) => {
                if changed {
                    self.reopened_at = None;
                }
                Ok(changed)
            }
        }
    }
}

struct Source {
    device: ID3D11Device,
    context: ID3D11DeviceContext,
    duplication: IDXGIOutputDuplication,
    /// Cópia legível pela CPU, com o tamanho da tela
    staging: Option<(ID3D11Texture2D, D3D11_TEXTURE2D_DESC)>,
}

impl Source {
    fn open() -> Result<Self> {
        // Sem permissão para a tela segura, a captura falha em seguida e a imagem fica parada.
        let _ = desktop::follow_input();
        // SAFETY: interfaces COM recém-criadas e ponteiros de saída locais.
        unsafe {
            let factory: IDXGIFactory1 = CreateDXGIFactory1()?;
            let adapters = (0..).map_while(|i| factory.EnumAdapters1(i).ok());
            for adapter in adapters {
                for output in (0..).map_while(|i| adapter.EnumOutputs(i).ok()) {
                    let area = output.GetDesc()?.DesktopCoordinates;
                    // O Windows põe o monitor principal na origem da área de trabalho.
                    if (area.left, area.top) == (0, 0) {
                        return Self::duplicate(&adapter, &output);
                    }
                }
            }
            Err(DXGI_ERROR_NOT_FOUND.into())
        }
    }

    /// O dispositivo precisa ser da mesma placa que desenha o monitor
    unsafe fn duplicate(adapter: &IDXGIAdapter1, output: &IDXGIOutput) -> Result<Self> {
        let (mut device, mut context) = (None, None);
        D3D11CreateDevice(
            adapter,
            D3D_DRIVER_TYPE_UNKNOWN,
            HMODULE::default(),
            D3D11_CREATE_DEVICE_BGRA_SUPPORT,
            None,
            D3D11_SDK_VERSION,
            Some(&mut device),
            None,
            Some(&mut context),
        )?;
        let (Some(device), Some(context)) = (device, context) else {
            return Err(DXGI_ERROR_NOT_FOUND.into());
        };
        let duplication = output.cast::<IDXGIOutput1>()?.DuplicateOutput(&device)?;
        Ok(Self {
            device,
            context,
            duplication,
            staging: None,
        })
    }

    fn capture(
        &mut self,
        timeout_ms: u32,
        reopened_at: Option<Instant>,
        frame: &mut Frame,
    ) -> Result<bool> {
        let mut info = DXGI_OUTDUPL_FRAME_INFO::default();
        let mut resource = None;
        // SAFETY: cada quadro adquirido é liberado antes de retornar.
        unsafe {
            self.duplication
                .AcquireNextFrame(timeout_ms, &mut info, &mut resource)?;
            // Sem apresentação nova, só o ponteiro se mexeu.
            let has_news = info.LastPresentTime != 0;
            let copied = match resource {
                Some(resource) if has_news || reopened_at.is_some() => {
                    self.copy(&resource, frame, |black| {
                        accept(reopened_at, has_news, black, Instant::now())
                    })
                }
                _ => Ok(false),
            };
            self.duplication.ReleaseFrame()?;
            copied
        }
    }

    /// Passa a imagem para `frame` se `accept`, que recebe se ela é toda preta, deixar
    unsafe fn copy(
        &mut self,
        resource: &IDXGIResource,
        frame: &mut Frame,
        accept: impl Fn(bool) -> bool,
    ) -> Result<bool> {
        let screen: ID3D11Texture2D = resource.cast()?;
        let mut desc = D3D11_TEXTURE2D_DESC::default();
        screen.GetDesc(&mut desc);
        let size = |d: &D3D11_TEXTURE2D_DESC| (d.Width, d.Height, d.Format);
        if !matches!(&self.staging, Some((_, current)) if size(current) == size(&desc)) {
            desc.Usage = D3D11_USAGE_STAGING;
            desc.BindFlags = 0;
            desc.CPUAccessFlags = D3D11_CPU_ACCESS_READ.0 as u32;
            desc.MiscFlags = 0;
            let mut texture = None;
            self.device
                .CreateTexture2D(&desc, None, Some(&mut texture))?;
            self.staging = texture.map(|t| (t, desc));
        }
        let Some((staging, _)) = &self.staging else {
            return Err(DXGI_ERROR_NOT_FOUND.into());
        };

        self.context.CopyResource(staging, &screen);
        let mut mapped = D3D11_MAPPED_SUBRESOURCE::default();
        self.context
            .Map(staging, 0, D3D11_MAP_READ, 0, Some(&mut mapped))?;
        let pitch = mapped.RowPitch as usize;
        let bgra =
            std::slice::from_raw_parts(mapped.pData as *const u8, pitch * desc.Height as usize);
        // O quarto byte, a transparência, não conta. Para no primeiro ponto aceso.
        let dark = |px: &[u8; 4]| px[..3] == [0; 3];
        let accepted = accept(bgra.as_chunks::<4>().0.iter().all(dark));
        if accepted {
            frame.update_from_bgra(bgra, pitch, desc.Width, desc.Height);
        }
        self.context.Unmap(staging, 0);
        Ok(accepted)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn converts_known_colors_and_ignores_row_padding() {
        // Uma linha de 4 pixels: dois brancos e dois vermelhos, com 8 bytes de sobra no fim.
        let mut row = [[255, 255, 255, 255]; 2].concat();
        row.extend([[0, 0, 255, 255]; 2].concat());
        row.extend([99; 8]);
        let mut frame = Frame::default();
        frame.update_from_bgra(&row.repeat(3), 24, 4, 3); // altura ímpar: a última linha sai

        assert_eq!((frame.width, frame.height), (4, 2));
        assert_eq!(frame.data[..8], [235, 235, 63, 63, 235, 235, 63, 63]);
        assert_eq!(frame.data[8..], [128, 128, 102, 240]);
    }

    #[test]
    fn after_reopening_the_first_image_counts_unless_it_is_black() {
        let (now, second) = (Instant::now(), Duration::from_secs(1));
        // Com a captura andando, só interessa o que mudou, mesmo que seja uma tela preta.
        assert!(accept(None, true, true, now));
        assert!(!accept(None, false, false, now));

        let reopened = Some(now);
        assert!(accept(reopened, false, false, now));
        assert!(!accept(reopened, true, true, now + second / 2));
        assert!(
            accept(reopened, true, true, now + second),
            "a tela pode estar mesmo preta"
        );
    }

    #[test]
    fn captures_the_main_monitor() {
        // Sem monitor (servidor de integração), não há o que capturar.
        let Ok(mut capturer) = ScreenCapturer::new() else {
            return;
        };
        let got = (0..20).any(|_| capturer.capture(100).unwrap_or(false));
        assert!(got, "nenhuma imagem em 2 segundos");
        let frame = capturer.frame();
        assert_eq!(
            frame.data.len(),
            (frame.width * frame.height * 3 / 2) as usize
        );
        assert!(
            frame.data.iter().any(|p| *p != frame.data[0]),
            "a imagem veio vazia"
        );
    }
}
