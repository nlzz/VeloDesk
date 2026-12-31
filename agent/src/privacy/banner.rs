//! Moldura em volta da tela e aviso no topo, visíveis durante todo o atendimento.

use super::window::{control, end_access, scaled};
use std::cell::Cell;
use windows::core::{w, Result};
use windows::Win32::Foundation::{COLORREF, HWND, LPARAM, LRESULT, WPARAM};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::UI::WindowsAndMessaging::*;

const BLUE: COLORREF = COLORREF(0x00EB_6325); // BGR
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
            let bar = popup(WINDOW_EX_STYLE::default())?;
            // SS_NOPREFIX (0x80), SS_CENTERIMAGE (0x200) e SS_ENDELLIPSIS (0x4000).
            let text = control(bar, w!("STATIC"), 0x4280, [14, 4, 410, 28], 0, 14)?;
            let end = control(bar, w!("BUTTON"), 0, [436, 5, 116, 26], END_ID, 13)?;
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
            SetTextColor(dc, COLORREF(0x00FF_FFFF));
            SetBkColor(dc, BLUE);
            SetDCBrushColor(dc, BLUE);
            return LRESULT(GetStockObject(DC_BRUSH).0 as isize);
        }
        _ => return DefWindowProcW(hwnd, msg, wparam, lparam),
    }
    LRESULT(0)
}

#[cfg(test)]
mod tests {
    use super::*;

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
}
