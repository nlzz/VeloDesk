//! Moldura em volta da tela e aviso no topo, visíveis durante todo o atendimento.

use super::window::{control, end_access, scaled, NAVY};
use std::cell::Cell;
use windows::core::{w, Result};
use windows::Win32::Foundation::{COLORREF, HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::UI::Controls::DRAWITEMSTRUCT;
use windows::Win32::UI::WindowsAndMessaging::*;

const BLUE: COLORREF = COLORREF(0x00EB_6325); // BGR
const RED: COLORREF = COLORREF(0x0026_26DC);
const WHITE: COLORREF = COLORREF(0x00FF_FFFF);
// Medidas a 96 DPI
const BORDER: i32 = 4;
const WIDTH: i32 = 560;
const HEIGHT: i32 = 36;
const END_ID: usize = 1;

/// As duas janelas nascem escondidas. Use na thread que as criou.
pub struct Banner {
    frame: HWND,
    bar: HWND,
    /// Onde a janela do cliente escreve quem está acessando
    pub text: HWND,
    screen: Cell<(i32, i32)>,
}

impl Banner {
    pub fn create() -> Result<Self> {
        // SAFETY: chamadas Win32 na thread que cria e possui as janelas.
        unsafe {
            let class = WNDCLASSW {
                lpfnWndProc: Some(window_proc),
                hCursor: LoadCursorW(None, IDC_ARROW)?,
                hbrBackground: CreateSolidBrush(BLUE),
                lpszClassName: w!("VeloDeskBanner"),
                ..Default::default()
            };
            RegisterClassW(&class);
            let popup = |extra| {
                let style = WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE | extra;
                let (class, title) = (class.lpszClassName, w!("VeloDesk"));
                CreateWindowExW(
                    style, class, title, WS_POPUP, 0, 0, WIDTH, HEIGHT, None, None, None, None,
                )
            };
            // A moldura deixa o mouse passar para o que está embaixo.
            let frame = popup(WS_EX_LAYERED | WS_EX_TRANSPARENT)?;
            SetLayeredWindowAttributes(frame, COLORREF(0), 255, LWA_ALPHA)?;
            // Só o cliente vê a moldura; o Windows 10 anterior a 2020 não sabe escondê-la do técnico.
            let _ = SetWindowDisplayAffinity(frame, WDA_EXCLUDEFROMCAPTURE);
            let bar = popup(WINDOW_EX_STYLE::default())?;
            // SS_NOPREFIX (0x80), SS_CENTERIMAGE (0x200) e SS_ENDELLIPSIS (0x4000).
            let text = control(bar, w!("STATIC"), 0x4280, [14, 4, 410, 28], 0, 14)?;
            let style = BS_OWNERDRAW as u32;
            let end = control(bar, w!("BUTTON"), style, [428, 4, 128, 28], END_ID, 13)?;
            SetWindowTextW(end, w!("Encerrar acesso"))?;
            Ok(Self {
                frame,
                bar,
                text,
                screen: Cell::default(),
            })
        }
    }

    /// Mostra ou esconde. Repita durante o atendimento: outro programa pode ter coberto ou
    /// escondido as janelas, ou a resolução pode ter mudado.
    // shortcut: só o monitor principal, o único transmitido; acompanhar a captura quando ela mudar.
    pub fn update(&self, active: bool) {
        // SAFETY: janelas desta thread; a região passa a pertencer à moldura.
        unsafe {
            if !active {
                for window in [self.frame, self.bar] {
                    let _ = ShowWindow(window, SW_HIDE);
                }
                return;
            }
            let (width, height) = (GetSystemMetrics(SM_CXSCREEN), GetSystemMetrics(SM_CYSCREEN));
            let (border, bar_width) = (scaled(BORDER), scaled(WIDTH));
            if self.screen.replace((width, height)) != (width, height) {
                let edge = CreateRectRgn(0, 0, width, height);
                let inside = CreateRectRgn(border, border, width - border, height - border);
                CombineRgn(Some(edge), Some(edge), Some(inside), RGN_DIFF);
                let _ = DeleteObject(inside.into());
                SetWindowRgn(self.frame, Some(edge), true);
            }
            for (window, x, width, height) in [
                (self.frame, 0, width, height),
                (self.bar, (width - bar_width) / 2, bar_width, scaled(HEIGHT)),
            ] {
                let flags = SWP_NOACTIVATE | SWP_SHOWWINDOW;
                let _ = SetWindowPos(window, Some(HWND_TOPMOST), x, 0, width, height, flags);
            }
        }
    }
}

unsafe extern "system" fn window_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    match msg {
        WM_COMMAND if wparam.0 == END_ID => end_access(), // BN_CLICKED é 0 na palavra alta
        WM_CLOSE => {} // o aviso só some com o fim do atendimento
        WM_CTLCOLORSTATIC => {
            let dc = HDC(wparam.0 as *mut _);
            SetTextColor(dc, WHITE);
            SetBkColor(dc, NAVY);
            SetDCBrushColor(dc, NAVY);
            return LRESULT(GetStockObject(DC_BRUSH).0 as isize);
        }
        // O fundo da barra é azul-marinho; a classe, da moldura, é azul.
        WM_ERASEBKGND if GetWindowLongPtrW(hwnd, GWL_EXSTYLE) as u32 & WS_EX_TRANSPARENT.0 == 0 => {
            let (dc, mut area) = (HDC(wparam.0 as *mut _), RECT::default());
            let _ = GetClientRect(hwnd, &mut area);
            SetDCBrushColor(dc, NAVY);
            FillRect(dc, &area, HBRUSH(GetStockObject(DC_BRUSH).0));
            return LRESULT(1);
        }
        WM_DRAWITEM => {
            // SAFETY: o Windows garante a estrutura enquanto a mensagem é tratada.
            let item = &mut *(lparam.0 as *mut DRAWITEMSTRUCT);
            SetDCBrushColor(item.hDC, RED);
            FillRect(item.hDC, &item.rcItem, HBRUSH(GetStockObject(DC_BRUSH).0));
            SetTextColor(item.hDC, WHITE);
            SetBkMode(item.hDC, TRANSPARENT);
            let mut text = [0; 32];
            let length = GetWindowTextW(item.hwndItem, &mut text) as usize;
            let format = DT_CENTER | DT_VCENTER | DT_SINGLELINE;
            DrawTextW(item.hDC, &mut text[..length], &mut item.rcItem, format);
            return LRESULT(1);
        }
        _ => return DefWindowProcW(hwnd, msg, wparam, lparam),
    }
    LRESULT(0)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::capture::ScreenCapturer;

    #[test]
    fn they_stay_on_top_during_the_session_and_only_then() {
        let banner = Banner::create().unwrap();
        let windows = [banner.frame, banner.bar];
        // SAFETY: janelas desta thread.
        let visible = || windows.map(|w| unsafe { IsWindowVisible(w).as_bool() });
        assert_eq!(visible(), [false, false]);

        banner.update(true);
        assert_eq!(visible(), [true, true]);
        // SAFETY: janelas e região desta thread.
        unsafe {
            for window in windows {
                // Outro programa não consegue fechar nem esconder o aviso.
                SendMessageW(window, WM_CLOSE, None, None);
                let _ = ShowWindow(window, SW_HIDE);
                let _ = SetWindowPos(window, Some(HWND_NOTOPMOST), 0, 0, 0, 0, SWP_NOSIZE);
            }
            banner.update(true);
            assert_eq!(visible(), [true, true]);
            for window in windows {
                let style = GetWindowLongPtrW(window, GWL_EXSTYLE) as u32;
                assert_ne!(style & WS_EX_TOPMOST.0, 0);
            }

            let region = CreateRectRgn(0, 0, 0, 0);
            GetWindowRgn(banner.frame, region);
            let (width, height) = (GetSystemMetrics(SM_CXSCREEN), GetSystemMetrics(SM_CYSCREEN));
            for (x, y) in [(0, 0), (width - 1, height / 2), (width / 2, height - 1)] {
                assert!(
                    PtInRegion(region, x, y).as_bool(),
                    "falta moldura em {x},{y}"
                );
            }
            assert!(!PtInRegion(region, width / 2, height / 2).as_bool());
        }

        banner.update(false);
        assert_eq!(visible(), [false, false]);
    }

    #[test]
    fn the_technician_does_not_see_the_frame() {
        // Sem monitor (servidor de integração), não há o que capturar.
        let Ok(mut capturer) = ScreenCapturer::new() else {
            return;
        };
        let banner = Banner::create().unwrap();
        banner.update(true);
        for _ in 0..10 {
            let mut msg = MSG::default();
            // SAFETY: mensagens desta thread.
            while unsafe { PeekMessageW(&mut msg, None, 0, 0, PM_REMOVE) }.as_bool() {
                unsafe { DispatchMessageW(&msg) };
            }
            let _ = capturer.capture(100);
        }
        let frame = capturer.frame();
        let (width, height) = (frame.width as usize, frame.height as usize);
        let colors = &frame.data[width * height..];
        // O azul da moldura, na cor do vídeo, na borda esquerda da imagem.
        let blue = |row: &&[u8]| row[0].abs_diff(194) < 4 && row[1].abs_diff(95) < 4;
        let seen = colors.chunks(width).filter(blue).count();
        assert!(
            seen < height / 4,
            "moldura em {seen} de {} linhas",
            height / 2
        );
        banner.update(false);
    }
}
