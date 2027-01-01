//! Janela do cliente: mostra quem está acessando, o código, e os botões que permitem, encerram ou
//! chamam o suporte. O conteúdo é a página de [`webview`]; sem o WebView2, ou se ele falhar, ficam
//! os controles simples do Windows, que permitem e encerram do mesmo jeito.

use super::banner::Banner;
use super::consent::{Access, ConsentGate, Support};
use super::webview::{self, Action, Events, Page};
use std::cell::{Cell, OnceCell, RefCell};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};
use windows::core::{w, Result, HSTRING, PCWSTR};
use windows::Win32::Foundation::{COLORREF, HANDLE, HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows::Win32::Graphics::Dwm::*;
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::System::Com::{CoInitializeEx, COINIT_APARTMENTTHREADED};
use windows::Win32::System::Console::{FreeConsole, GetConsoleProcessList};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::System::Power::RegisterSuspendResumeNotification;
use windows::Win32::UI::WindowsAndMessaging::*;

const WIDTH: i32 = 400;
const HEIGHT: i32 = 520;
pub(super) const NAVY: COLORREF = COLORREF(0x002A_170F); // BGR, o mesmo da página
const BUTTON_ID: usize = 1; // IDOK: Enter aciona o botão
const REFRESH_MS: u32 = 250;
/// Um clique duplo não pode permitir e cancelar em seguida
const CLICK_GUARD: Duration = Duration::from_millis(700);
/// Se a página demorar mais que isso, os controles simples aparecem até ela ficar pronta
const PAGE_WAIT: Duration = Duration::from_secs(3);
/// Tamanho do pedido de suporte, em letras; o servidor usa o mesmo limite
const SUPPORT_TEXT: usize = 200;

struct Ui {
    gate: Arc<ConsentGate>,
    banner: Banner,
    /// Conexão, mensagem, código, botão e aviso, na ordem de [`texts`]
    controls: [HWND; 5],
    shown: RefCell<[String; 5]>,
    last_click: Cell<Option<Instant>>,
    page: RefCell<Option<Page>>,
    page_status: Cell<PageStatus>,
    /// Último estado entregue à página
    posted: RefCell<String>,
}

#[derive(Clone, Copy, PartialEq)]
enum PageStatus {
    OpeningSince(Instant),
    Ready,
    Failed,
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

/// O mesmo estado, como a página o lê
fn page_state(gate: &ConsentGate, now: Instant) -> String {
    let (support, reason) = match gate.support() {
        Support::None => ("none", String::new()),
        Support::Sending(_) => ("sending", String::new()),
        Support::Sent => ("sent", String::new()),
        Support::Refused(reason) => ("refused", reason),
    };
    let mut state = serde_json::json!({
        "access": "closed", "code": "", "operator": "", "time": "", "shared": false,
        "support": support, "reason": reason, "can_ask": gate.support_enabled(),
        "id": gate.agent_id(), "connection": gate.connection(),
    });
    match gate.access(now) {
        Access::Closed => {}
        Access::Waiting {
            code, expires_at, ..
        } => {
            state["access"] = "waiting".into();
            state["code"] = code.into();
            state["time"] = clock(expires_at.saturating_duration_since(now)).into();
        }
        Access::Active {
            operator,
            since,
            shared,
        } => {
            state["access"] = "active".into();
            state["operator"] = operator.into();
            state["time"] = clock(now.saturating_duration_since(since)).into();
            state["shared"] = shared.into();
        }
    }
    state.to_string()
}

/// O pedido em uma linha só, ou nada se estiver vazio ou longo demais
fn support_text(raw: &str) -> Option<String> {
    let text = raw.split_whitespace().collect::<Vec<_>>().join(" ");
    (1..=SUPPORT_TEXT)
        .contains(&text.chars().count())
        .then_some(text)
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
        let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED); // o WebView2 exige

        let instance = GetModuleHandleW(None)?;
        let class = WNDCLASSW {
            lpfnWndProc: Some(window_proc),
            hInstance: instance.into(),
            hCursor: LoadCursorW(None, IDC_ARROW)?,
            hIcon: LoadIconW(Some(instance.into()), PCWSTR(1 as _)).unwrap_or_default(), // assets/velodesk.rc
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
            w!("VeloDesk"),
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

        // Barra de título escura; a cor exata só o Windows 11 aceita.
        let (dark, navy) = (1i32, NAVY);
        let _ = DwmSetWindowAttribute(
            window,
            DWMWA_USE_IMMERSIVE_DARK_MODE,
            (&raw const dark).cast(),
            size_of::<i32>() as u32,
        );
        let _ = DwmSetWindowAttribute(
            window,
            DWMWA_CAPTION_COLOR,
            (&raw const navy).cast(),
            size_of::<COLORREF>() as u32,
        );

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
                page: RefCell::default(),
                page_status: Cell::new(PageStatus::OpeningSince(Instant::now())),
                posted: RefCell::default(),
            });
        });
        show_controls(false);
        let events = Events {
            opened: |page| UI.with(|ui| drop(ui.get().map(|ui| ui.page.replace(Some(page))))),
            action: act,
            failed: page_failed,
        };
        if let Err(e) = webview::open(window, events) {
            log::info!("[Janela] Sem o WebView2, usando os controles simples: {e}");
            page_failed();
        }
        refresh();
        if SetTimer(Some(window), 1, REFRESH_MS, None) == 0 {
            return Err(windows::core::Error::from_thread());
        }
        // Sem a inscrição, notebooks modernos dormem sem avisar.
        let recipient = HANDLE(window.0);
        if let Err(e) = RegisterSuspendResumeNotification(recipient, DEVICE_NOTIFY_WINDOW_HANDLE) {
            log::warn!("[Janela] A suspensão do Windows não será avisada: {e}");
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

        match ui.page_status.get() {
            PageStatus::Ready => {
                let state = page_state(&ui.gate, now);
                if let Some(page) = ui.page.borrow().as_ref() {
                    if *ui.posted.borrow() != state && page.post(&state).is_ok() {
                        ui.posted.replace(state);
                    }
                }
            }
            PageStatus::OpeningSince(start) if now - start < PAGE_WAIT => {}
            status => {
                if status == PageStatus::Failed {
                    if let Some(page) = ui.page.take() {
                        page.close();
                    }
                }
                show_controls(true);
            }
        }
    });
}

/// Mostra ou esconde os controles simples, que ficam embaixo da página
fn show_controls(visible: bool) {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        for control in &ui.controls[..4] {
            // SAFETY: os controles pertencem a esta thread.
            let _ = unsafe { ShowWindow(*control, if visible { SW_SHOWNA } else { SW_HIDE }) };
        }
    });
}

/// A troca pelos controles simples fica para o próximo ciclo: aqui a página ainda está na pilha
fn page_failed() {
    UI.with(|ui| {
        if let Some(ui) = ui.get() {
            ui.page_status.set(PageStatus::Failed);
        }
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

/// Clique no botão simples, que é um só para permitir e encerrar
fn click() {
    let closed = UI.with(|ui| {
        let access = ui.get().map(|ui| ui.gate.access(Instant::now()));
        access == Some(Access::Closed)
    });
    act(if closed { Action::Allow } else { Action::Close });
}

fn act(action: Action) {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        let now = Instant::now();
        match action {
            Action::Ready => {
                if let Some(page) = ui.page.borrow().as_ref() {
                    if page.show().is_ok() {
                        ui.page_status.set(PageStatus::Ready);
                        show_controls(false);
                        page.focus();
                    }
                }
            }
            Action::Support { text } => {
                if let Some(text) = support_text(&text) {
                    ui.gate.ask_support(text);
                }
            }
            Action::Allow | Action::Close => {
                let previous = ui.last_click.replace(Some(now));
                if previous.is_some_and(|at| now - at < CLICK_GUARD) {
                    return;
                }
                if action == Action::Close {
                    ui.gate.close();
                } else if ui.gate.access(now) == Access::Closed {
                    ui.gate.allow(now);
                }
            }
        }
    });
    refresh();
}

/// O que o Windows está prestes a fazer. Desligar e reiniciar chegam iguais.
fn farewell(msg: u32, wparam: WPARAM, lparam: LPARAM) -> Option<&'static str> {
    match msg {
        WM_ENDSESSION if wparam.0 == 0 => None, // alguém impediu
        WM_ENDSESSION if lparam.0 as u32 & ENDSESSION_LOGOFF != 0 => Some("logoff"),
        WM_ENDSESSION => Some("shutdown"),
        WM_POWERBROADCAST if wparam.0 == PBT_APMSUSPEND as usize => Some("suspend"),
        _ => None,
    }
}

fn leave(reason: &'static str) {
    if let Some(gate) = UI.with(|ui| ui.get().map(|ui| Arc::clone(&ui.gate))) {
        gate.leave(reason);
    }
}

unsafe extern "system" fn window_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    if let Some(reason) = farewell(msg, wparam, lparam) {
        leave(reason);
    }
    match msg {
        WM_POWERBROADCAST if wparam.0 == PBT_APMRESUMEAUTOMATIC as usize => UI.with(|ui| {
            if let Some(ui) = ui.get() {
                ui.gate.back.notify_one();
            }
        }),
        WM_COMMAND if wparam.0 == BUTTON_ID => click(), // BN_CLICKED é 0 na palavra alta
        WM_TIMER => refresh(),
        WM_CTLCOLORSTATIC => return LRESULT(GetSysColorBrush(COLOR_WINDOW).0 as isize),
        WM_SETFOCUS => UI.with(|ui| {
            if let Some(page) = ui.get().and_then(|ui| ui.page.try_borrow().ok()) {
                if let Some(page) = page.as_ref() {
                    page.focus();
                }
            }
        }),
        WM_DESTROY => {
            if let Some(page) = UI.with(|ui| ui.get().and_then(|ui| ui.page.take())) {
                page.close();
            }
            leave("closed");
            PostQuitMessage(0);
        }
        _ => return DefWindowProcW(hwnd, msg, wparam, lparam),
    }
    LRESULT(0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_page_gets_the_state_and_only_what_it_needs() {
        let (gate, now) = (ConsentGate::new(), Instant::now());
        let state = || serde_json::from_str::<serde_json::Value>(&page_state(&gate, now)).unwrap();
        gate.set_connection("Sem conexão");
        gate.ask_support("ajuda".into());
        gate.support_answered(Some("fila cheia".into()));
        let closed = state();
        assert_eq!(
            (&closed["access"], &closed["id"]),
            (&"closed".into(), &"".into())
        );
        assert_eq!(
            (&closed["support"], &closed["reason"]),
            (&"refused".into(), &"fila cheia".into())
        );

        assert_eq!(
            closed["can_ask"], false,
            "sem o servidor confirmar, não há botão"
        );

        gate.set_online("111-222-333".into());
        gate.set_support_enabled(true);
        gate.set_connection("Sem conexão");
        assert_eq!(
            state()["can_ask"],
            true,
            "a queda da conexão não esconde o botão"
        );
        gate.set_online("111-222-333".into());
        gate.set_support_enabled(false);
        assert_eq!(state()["can_ask"], false);
        gate.allow(now);
        let waiting = state();
        assert_eq!(
            (&waiting["access"], &waiting["time"]),
            (&"waiting".into(), &"5:00".into())
        );
        assert_eq!(waiting["id"], "111-222-333");
        let code = waiting["code"].as_str().unwrap().to_string();

        gate.approve("</script><b>Ana", &code, now).unwrap();
        let active = state();
        assert_eq!(
            (&active["access"], &active["time"]),
            (&"active".into(), &"0:00".into())
        );
        assert_eq!(active["operator"], "</script><b>Ana");
        assert_eq!(
            (&active["code"], &active["support"]),
            (&"".into(), &"none".into())
        );
    }

    #[test]
    fn windows_events_become_reasons() {
        let reason = |msg, wparam, lparam: u32| farewell(msg, WPARAM(wparam), LPARAM(lparam as _));
        assert_eq!(reason(WM_ENDSESSION, 1, 0), Some("shutdown"));
        assert_eq!(reason(WM_ENDSESSION, 1, ENDSESSION_LOGOFF), Some("logoff"));
        // Outro programa impediu o desligamento.
        assert_eq!(reason(WM_ENDSESSION, 0, ENDSESSION_LOGOFF), None);
        let suspend = PBT_APMSUSPEND as usize;
        assert_eq!(reason(WM_POWERBROADCAST, suspend, 0), Some("suspend"));
        let resume = PBT_APMRESUMEAUTOMATIC as usize;
        assert_eq!(reason(WM_POWERBROADCAST, resume, 0), None);
        assert_eq!(reason(WM_TIMER, 1, 0), None);
    }

    #[test]
    fn a_support_request_is_one_short_line() {
        assert_eq!(support_text(" a\n b ").as_deref(), Some("a b"));
        assert_eq!(support_text(" \n "), None);
        assert!(support_text(&"á".repeat(SUPPORT_TEXT)).is_some());
        assert_eq!(support_text(&"á".repeat(SUPPORT_TEXT + 1)), None);
    }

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
