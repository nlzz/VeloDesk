//! Janela do cliente: mostra quem está acessando, o código, e o botão que permite ou encerra.

use super::banner::Banner;
use super::consent::{Access, ConsentGate};
use std::cell::{Cell, OnceCell, RefCell};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};
use windows::core::{w, Result, HSTRING, PCWSTR};
use windows::Win32::Foundation::{HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::System::Console::{FreeConsole, GetConsoleProcessList};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::WindowsAndMessaging::*;

const WIDTH: i32 = 400;
const HEIGHT: i32 = 270;
const BUTTON_ID: usize = 1; // IDOK: Enter aciona o botão
const REFRESH_MS: u32 = 250;
/// Um clique duplo não pode permitir e cancelar em seguida
const CLICK_GUARD: Duration = Duration::from_millis(700);

struct Ui {
    gate: Arc<ConsentGate>,
    banner: Banner,
    /// Conexão, mensagem, código, botão e aviso, na ordem de [`texts`]
    controls: [HWND; 5],
    shown: RefCell<[String; 5]>,
    last_click: Cell<Option<Instant>>,
}

thread_local! {
    static UI: OnceCell<Ui> = const { OnceCell::new() };
}

/// Ajusta uma medida de 96 DPI à escala do Windows (125%, 150%...)
pub(super) fn scaled(value: i32) -> i32 {
    static DPI: OnceLock<i32> = OnceLock::new();
    // SAFETY: o contexto da tela é devolvido em seguida.
    let dpi = DPI.get_or_init(|| unsafe {
        let screen = GetDC(None);
        let dpi = GetDeviceCaps(Some(screen), LOGPIXELSX);
        ReleaseDC(None, screen);
        dpi
    });
    value * dpi / 96
}

/// Minutos e segundos, com horas só quando houver
fn clock(time: Duration) -> String {
    let (minutes, seconds) = (time.as_secs() / 60, time.as_secs() % 60);
    match minutes / 60 {
        0 => format!("{minutes}:{seconds:02}"),
        hours => format!("{hours}:{:02}:{seconds:02}", minutes % 60),
    }
}

/// Textos para cada situação: conexão, mensagem, código, botão e aviso no topo da tela
fn texts(access: &Access, connection: String, now: Instant) -> [String; 5] {
    let mut notice = String::new();
    let (message, code, button) = match access {
        Access::Closed => (
            "Ninguém pode acessar este computador.\nSó permita se você pediu o atendimento.".into(),
            String::new(),
            "Permitir acesso",
        ),
        Access::Waiting {
            code, expires_at, ..
        } => (
            format!(
                "Informe este código ao técnico. Vale para um atendimento, por mais {}.",
                clock(expires_at.saturating_duration_since(now))
            ),
            format!("{} {}", &code[..3], &code[3..]),
            "Cancelar",
        ),
        Access::Active {
            operator,
            since,
            shared,
        } => {
            let time = clock(now.saturating_duration_since(*since));
            let (label, message) = match shared {
                false => (
                    "Acesso remoto:",
                    "está vendo e controlando este computador.",
                ),
                true => (
                    "Tela enviada ao Claude por",
                    "está controlando este computador e enviou a tela e um diagnóstico ao Claude, IA da Anthropic.",
                ),
            };
            notice = format!("{time}   {label} {operator}");
            (
                format!("{operator} {message}"),
                String::new(),
                "Encerrar acesso",
            )
        }
    };
    [connection, message, code, button.into(), notice]
}

/// Exibe a janela e só retorna quando o cliente a fecha
pub fn run(gate: Arc<ConsentGate>) -> Result<()> {
    // SAFETY: chamadas Win32 na thread que cria e possui a janela; os ponteiros vivem até o retorno.
    unsafe {
        // Aberto com dois cliques, o Windows cria um console só para este processo: dispensa-o.
        if GetConsoleProcessList(&mut [0; 2]) == 1 {
            let _ = FreeConsole();
        }

        // Sem declarar, cada Windows decide: a janela sai borrada em um PC e minúscula em outro.
        let _ = SetProcessDPIAware();

        let instance = GetModuleHandleW(None)?;
        let class = WNDCLASSW {
            lpfnWndProc: Some(window_proc),
            hInstance: instance.into(),
            hCursor: LoadCursorW(None, IDC_ARROW)?,
            hIcon: LoadIconW(None, IDI_SHIELD)?,
            hbrBackground: GetSysColorBrush(COLOR_WINDOW),
            lpszClassName: w!("VeloDeskConsent"),
            ..Default::default()
        };
        RegisterClassW(&class);

        let style = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX;
        let mut frame = RECT {
            right: scaled(WIDTH),
            bottom: scaled(HEIGHT),
            ..Default::default()
        };
        AdjustWindowRect(&mut frame, style, false)?;
        let window = CreateWindowExW(
            WS_EX_CONTROLPARENT,
            class.lpszClassName,
            w!("VeloDesk - Acesso remoto"),
            style,
            CW_USEDEFAULT,
            CW_USEDEFAULT,
            frame.right - frame.left,
            frame.bottom - frame.top,
            None,
            None,
            Some(instance.into()),
            None,
        )?;

        let line = |class, extra: u32, y, height, id, size| {
            control(window, class, extra, [20, y, WIDTH - 40, height], id, size)
        };
        let banner = Banner::create()?;
        // SS_NOPREFIX (0x80): um "&" no nome do técnico não some. SS_CENTER: 0x1.
        let controls = [
            line(w!("STATIC"), 0x80, 16, 20, 0, 13)?,
            line(w!("STATIC"), 0x80, 46, 66, 0, 16)?,
            line(w!("STATIC"), 0x80 | 0x1, 118, 60, 0, 44)?,
            line(
                w!("BUTTON"),
                WS_TABSTOP.0 | BS_DEFPUSHBUTTON as u32,
                206,
                44,
                BUTTON_ID,
                16,
            )?,
            banner.text,
        ];
        UI.with(|ui| {
            let _ = ui.set(Ui {
                gate,
                banner,
                controls,
                shown: RefCell::default(),
                last_click: Cell::default(),
            });
        });
        refresh();
        if SetTimer(Some(window), 1, REFRESH_MS, None) == 0 {
            return Err(windows::core::Error::from_thread());
        }
        let _ = ShowWindow(window, SW_SHOWNORMAL);

        let mut msg = MSG::default();
        while GetMessageW(&mut msg, None, 0, 0).as_bool() {
            if !IsDialogMessageW(window, &msg).as_bool() {
                let _ = TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
    }
    Ok(())
}

/// Cria um texto ou botão dentro de `parent`, em `[x, y, largura, altura]` a 96 DPI
pub(super) unsafe fn control(
    parent: HWND,
    class: PCWSTR,
    style: u32,
    area: [i32; 4],
    id: usize,
    size: i32,
) -> Result<HWND> {
    let [x, y, width, height] = area.map(scaled);
    let hwnd = CreateWindowExW(
        WINDOW_EX_STYLE::default(),
        class,
        None,
        WS_CHILD | WS_VISIBLE | WINDOW_STYLE(style),
        x,
        y,
        width,
        height,
        Some(parent),
        Some(HMENU(id as *mut _)),
        None,
        None,
    )?;
    let font = CreateFontW(
        -scaled(size),
        0,
        0,
        0,
        if size > 20 { 700 } else { 400 },
        0,
        0,
        0,
        DEFAULT_CHARSET,
        OUT_DEFAULT_PRECIS,
        CLIP_DEFAULT_PRECIS,
        CLEARTYPE_QUALITY,
        0,
        w!("Segoe UI"),
    );
    SendMessageW(
        hwnd,
        WM_SETFONT,
        Some(WPARAM(font.0 as usize)),
        Some(LPARAM(1)),
    );
    Ok(hwnd)
}

/// Atualiza só o que mudou, para não piscar nem repetir a leitura do leitor de tela
fn refresh() {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        let now = Instant::now();
        let next = texts(&ui.gate.access(now), ui.gate.connection(), now);
        let mut shown = ui.shown.borrow_mut();
        for ((hwnd, old), new) in ui.controls.iter().zip(shown.iter()).zip(&next) {
            if old != new {
                // SAFETY: os controles pertencem a esta thread e vivem enquanto a janela existir.
                let _ = unsafe { SetWindowTextW(*hwnd, &HSTRING::from(new)) };
            }
        }
        ui.banner.update(!next[4].is_empty());
        *shown = next;
    });
}

/// O cliente encerrou o atendimento pelo aviso no topo da tela
pub(super) fn end_access() {
    UI.with(|ui| {
        if let Some(ui) = ui.get() {
            ui.gate.close();
        }
    });
    refresh();
}

fn click() {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        let now = Instant::now();
        let previous = ui.last_click.replace(Some(now));
        if previous.is_some_and(|at| now - at < CLICK_GUARD) {
            return;
        }
        match ui.gate.access(now) {
            Access::Closed => ui.gate.allow(now),
            _ => ui.gate.close(),
        }
    });
    refresh();
}

unsafe extern "system" fn window_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    match msg {
        WM_COMMAND if wparam.0 == BUTTON_ID => click(), // BN_CLICKED é 0 na palavra alta
        WM_TIMER => refresh(),
        WM_CTLCOLORSTATIC => return LRESULT(GetSysColorBrush(COLOR_WINDOW).0 as isize),
        WM_DESTROY => PostQuitMessage(0),
        _ => return DefWindowProcW(hwnd, msg, wparam, lparam),
    }
    LRESULT(0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_window_says_who_can_enter_and_offers_the_right_action() {
        let now = Instant::now();
        let show = |access: Access| texts(&access, "ID".into(), now);

        let [connection, message, code, button, notice] = show(Access::Closed);
        assert_eq!(
            (connection.as_str(), code.as_str(), button.as_str()),
            ("ID", "", "Permitir acesso")
        );
        assert!(message.contains("Ninguém"));
        assert_eq!(notice, "", "sem atendimento não há aviso");

        let [_, message, code, button, notice] = show(Access::Waiting {
            code: "042042".into(),
            expires_at: now + Duration::from_secs(65),
            wrong_codes: 0,
        });
        assert_eq!((code.as_str(), button.as_str()), ("042 042", "Cancelar"));
        assert!(message.contains("1:05"));
        assert_eq!(notice, "", "permitir ainda não é ser acessado");

        let [_, message, code, button, notice] = show(Access::Active {
            operator: "Ana & Cia".into(),
            since: now - Duration::from_secs(3725),
            shared: false,
        });
        assert_eq!((code.as_str(), button.as_str()), ("", "Encerrar acesso"));
        assert!(message.starts_with("Ana & Cia está"));
        assert_eq!(notice, "1:02:05   Acesso remoto: Ana & Cia");

        let [_, message, _, button, notice] = show(Access::Active {
            operator: "Ana & Cia".into(),
            since: now,
            shared: true,
        });
        assert_eq!(button, "Encerrar acesso");
        assert!(message.contains("diagnóstico ao Claude"), "{message}");
        assert_eq!(notice, "0:00   Tela enviada ao Claude por Ana & Cia");
    }
}
