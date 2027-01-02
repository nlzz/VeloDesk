//! Janela do cliente: mostra quem está acessando, o código, e os botões que permitem, encerram ou
//! chamam o suporte. Roda num processo só dela, com a conta da pessoa, e quem decide é o motor
//! ([`Engine`]). O conteúdo é a página de [`webview`]; sem o WebView2, ou se ele falhar, ficam os
//! controles simples do Windows, que permitem e encerram do mesmo jeito.

use super::banner::Banner;
use super::link::Engine;
use super::tray;
use super::view::{Request, Stage, View};
use super::webview::{self, Action, Events, Page};
use crate::service::process::outside;
use crate::{identity, install};
use std::cell::{Cell, OnceCell, RefCell};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};
use windows::core::{w, Result, HSTRING, PCWSTR};
use windows::Win32::Foundation::{
    CloseHandle, GetLastError, COLORREF, ERROR_ALREADY_EXISTS, HWND, LPARAM, LRESULT, RECT, WPARAM,
};
use windows::Win32::Graphics::Dwm::*;
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::System::Com::{CoInitializeEx, COINIT_APARTMENTTHREADED};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::System::SystemInformation::GetTickCount;
use windows::Win32::System::Threading::CreateMutexW;
use windows::Win32::UI::Input::KeyboardAndMouse::{GetLastInputInfo, LASTINPUTINFO};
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
/// Com alguém podendo entrar, a janela diz ao motor que continua viva
const ALIVE_EVERY: Duration = Duration::from_secs(1);
/// Na frente, mas sem ninguém no teclado nem no mouse: a janela foi esquecida aberta
const FORGOTTEN_MS: u32 = 5 * 60 * 1000;
/// O motor mandou um estado novo
const WM_STATE: u32 = WM_APP;
/// A instalação terminou; `wParam` diz como
const WM_INSTALL: u32 = WM_APP + 2;
const DONE: usize = 0;
const REFUSED: usize = 1;
const FAILED: usize = 2;

/// Nomes de classe, novos desde a 1.1.0: é por eles que o programa acha a janela já aberta
const LOOSE: PCWSTR = w!("VeloDeskAvulso");
const INSTALLED: PCWSTR = w!("VeloDeskInstalado");

struct Ui {
    window: HWND,
    installed: bool,
    /// O aviso de que o programa continua aberto já apareceu
    told: Cell<bool>,
    /// Pasta da pessoa: os arquivos da página e a marca de que ela já leu o aviso da primeira vez
    folder: PathBuf,
    /// O aviso da primeira vez ainda não foi lido
    welcome: Cell<bool>,
    installing: Cell<bool>,
    /// Como vai a instalação
    setup: Cell<&'static str>,
    engine: Arc<Engine>,
    banner: Banner,
    /// Conexão, mensagem, código e botão, na ordem de [`texts`]
    controls: [HWND; 4],
    shown: RefCell<[String; 4]>,
    last_click: Cell<Option<Instant>>,
    last_alive: Cell<Option<Instant>>,
    in_use: Cell<bool>,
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

impl Ui {
    /// O estado do motor, com o que só a janela sabe
    fn view(&self) -> View {
        let mut view = self.engine.view();
        view.refused &= self.installed;
        view.busy = self.installing.get();
        view.setup = self.setup.get().into();
        if self.welcome.get() {
            view.welcome = welcome(&view.company);
        }
        view
    }

    /// Conta ao motor, quando muda, se a pessoa está na janela: uma troca de versão espera por ela
    fn tell_in_use(&self, value: bool) {
        if self.in_use.replace(value) != value {
            self.engine.ask(&Request::InUse { value });
        }
    }

    fn understood(&self) {
        if self.welcome.replace(false) {
            if let Err(e) = remember(&self.folder) {
                log::warn!("[Janela] O aviso da primeira vez vai se repetir: {e}");
            }
        }
    }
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

/// O que cada pessoa do Windows precisa saber na primeira vez que entra num computador instalado
fn welcome(company: &str) -> String {
    let company = match company {
        "" => "empresa de suporte",
        company => company,
    };
    format!(
        "O VeloDesk fica neste computador e abre com o Windows. A {company} vê se ele está ligado \
         agora e quando foi o último contato, mas só entra com o seu código. Para retirar: \
         Configurações do Windows > Aplicativos."
    )
}

fn knows(folder: &Path) -> bool {
    folder.join("avisado").exists()
}

fn remember(folder: &Path) -> std::io::Result<()> {
    std::fs::create_dir_all(folder)?;
    std::fs::write(folder.join("avisado"), "")
}

/// A pessoa está com a janela na frente, agora
fn has_person(window: HWND) -> bool {
    let mut last = LASTINPUTINFO {
        cbSize: size_of::<LASTINPUTINFO>() as u32,
        ..Default::default()
    };
    // SAFETY: só consulta a janela da frente e a última vez que alguém usou teclado ou mouse.
    unsafe {
        let known = GetLastInputInfo(&mut last).as_bool();
        let idle = GetTickCount().wrapping_sub(last.dwTime);
        GetForegroundWindow() == window && (!known || idle < FORGOTTEN_MS)
    }
}

/// Textos para cada situação: conexão, mensagem, código e botão
fn texts(view: &View) -> [String; 4] {
    let (operator, time) = (&view.operator, &view.time);
    let (message, button) = match view.access {
        Stage::Offer if !view.setup.is_empty() => (view.setup.clone(), "Continuar"),
        Stage::Offer => (
            "O VeloDesk pode ficar instalado neste computador ou ser usado só desta vez. Ninguém entra sem o seu código.".into(),
            "Continuar",
        ),
        Stage::Closed if !view.welcome.is_empty() => (view.welcome.clone(), "Entendi"),
        Stage::Closed if view.refused => (
            "O suporte não reconhece mais este computador. Para voltar a usar, retire o VeloDesk e instale com um novo link.".into(),
            "Retirar o VeloDesk",
        ),
        Stage::Closed if view.updating => ("Atualizando, só um instante.".into(), "Permitir acesso"),
        Stage::Closed => (
            "Ninguém pode acessar este computador.\nSó permita se você pediu o atendimento.".into(),
            "Permitir acesso",
        ),
        Stage::Waiting => (
            format!("Informe este código ao técnico. Vale para um atendimento, por mais {time}."),
            "Cancelar",
        ),
        Stage::Active => {
            let message = match view.shared {
                false => "está vendo e controlando este computador.",
                true => "está controlando este computador e enviou a tela e um diagnóstico ao Claude, IA da Anthropic.",
            };
            (format!("{operator} {message}"), "Encerrar acesso")
        }
    };
    let code = match view.code.split_at_checked(3) {
        Some((start, end)) => format!("{start} {end}"),
        None => String::new(),
    };
    [view.connection.clone(), message, code, button.into()]
}

/// Traz para a frente a janela de um VeloDesk já aberto. Devolve `false` se não há nenhum.
pub fn show_existing() -> bool {
    show(INSTALLED) || show(LOOSE)
}

/// O mesmo, para a janela instalada, que pode estar abrindo agora
pub fn wait_installed() -> bool {
    (0..50).any(|_| {
        show(INSTALLED) || {
            std::thread::sleep(Duration::from_millis(200));
            false
        }
    })
}

/// Sem instalação, só um programa por vez: dois com o mesmo cadastro tomariam o lugar um do outro no
/// servidor. Devolve `false` se outro já está aberto, com a janela dele na frente.
pub fn only_loose() -> bool {
    for _ in 0..50 {
        if reserve(w!("Local\\VeloDeskAvulso")) {
            return true;
        }
        if show(LOOSE) {
            return false;
        }
        std::thread::sleep(Duration::from_millis(200));
    }
    true // o outro não mostra a janela nem termina: pior seria deixar a pessoa sem nada
}

/// Guarda `name` até este programa terminar. Devolve `false` se outro já o guardou.
fn reserve(name: PCWSTR) -> bool {
    // SAFETY: o erro é lido logo depois da chamada; quem não ficou com o nome solta o que abriu.
    unsafe {
        let Ok(turn) = CreateMutexW(None, false, name) else {
            return false;
        };
        let first = GetLastError() != ERROR_ALREADY_EXISTS;
        if !first {
            let _ = CloseHandle(turn);
        }
        first
    }
}

fn show(class: PCWSTR) -> bool {
    // SAFETY: só procura a janela pelo nome e manda a ela a mensagem do clique no ícone.
    unsafe {
        let Ok(window) = FindWindowW(class, None) else {
            return false;
        };
        let mut process = 0;
        GetWindowThreadProcessId(window, Some(&mut process));
        let _ = AllowSetForegroundWindow(process);
        let click = LPARAM(WM_LBUTTONUP as isize);
        PostMessageW(Some(window), tray::WM_TRAY, WPARAM(0), click).is_ok()
    }
}

/// Mostra o ícone e a janela; instalado, a janela só na primeira vez de cada pessoa. Só retorna
/// quando o programa termina.
pub fn run(installed: bool) -> anyhow::Result<()> {
    let folder = match installed {
        true => install::person_folder()?,
        false => identity::person_folder()?,
    };
    let welcome = installed && !knows(&folder);
    // SAFETY: chamadas Win32 na thread que cria e possui a janela; os ponteiros vivem até o retorno.
    unsafe {
        let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED); // o WebView2 exige

        let instance = GetModuleHandleW(None)?;
        let class = WNDCLASSW {
            lpfnWndProc: Some(window_proc),
            hInstance: instance.into(),
            hCursor: LoadCursorW(None, IDC_ARROW)?,
            hIcon: LoadIconW(Some(instance.into()), PCWSTR(1 as _)).unwrap_or_default(), // assets/velodesk.rc
            hbrBackground: GetSysColorBrush(COLOR_WINDOW),
            lpszClassName: if installed { INSTALLED } else { LOOSE },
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
        let banner = Banner::create(end_access)?;
        // SS_NOPREFIX (0x80): um "&" no nome do técnico não some. SS_CENTER: 0x1.
        let controls = [
            line(w!("STATIC"), 0x80, 16, 20, 0, 13)?,
            line(w!("STATIC"), 0x80, 46, 180, 0, 16)?,
            line(w!("STATIC"), 0x80 | 0x1, 232, 60, 0, 44)?,
            line(
                w!("BUTTON"),
                WS_TABSTOP.0 | BS_DEFPUSHBUTTON as u32,
                320,
                44,
                BUTTON_ID,
                16,
            )?,
        ];
        let target = window.0 as isize;
        let changed = move || {
            let _ = PostMessageW(Some(HWND(target as _)), WM_STATE, WPARAM(0), LPARAM(0));
        };
        // Sem isto, o ícone ficaria ao lado do relógio até alguém passar o mouse nele.
        let engine = Engine::connect(changed, move || tray::hide(HWND(target as _)));
        UI.with(|ui| {
            let _ = ui.set(Ui {
                window,
                installed,
                told: Cell::default(),
                folder,
                welcome: Cell::new(welcome),
                installing: Cell::default(),
                setup: Cell::default(),
                engine,
                banner,
                controls,
                shown: RefCell::default(),
                last_click: Cell::default(),
                last_alive: Cell::default(),
                in_use: Cell::default(),
                page: RefCell::default(),
                page_status: Cell::new(PageStatus::Failed),
                posted: RefCell::default(),
            });
        });
        tray::show(window);
        if !installed || welcome {
            open();
        }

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

/// Mostra a janela. Se estava escondida, carrega a página de novo.
fn open() {
    let Some((window, folder, hidden)) = UI.with(|ui| {
        let ui = ui.get()?;
        // SAFETY: a janela pertence a esta thread.
        let hidden = unsafe { !IsWindowVisible(ui.window).as_bool() };
        if hidden {
            let opening = PageStatus::OpeningSince(Instant::now());
            ui.page_status.set(opening);
        }
        Some((ui.window, ui.folder.clone(), hidden))
    }) else {
        return;
    };
    // SAFETY: a janela pertence a esta thread.
    unsafe {
        if hidden {
            show_controls(false);
            let events = Events {
                opened: page_opened,
                action: act,
                failed: page_failed,
            };
            if let Err(e) = webview::open(window, &folder, events) {
                log::info!("[Janela] Sem o WebView2, usando os controles simples: {e}");
                page_failed();
            }
            SetTimer(Some(window), 1, REFRESH_MS, None);
        }
        let _ = ShowWindow(window, SW_SHOWNORMAL);
        let _ = SetForegroundWindow(window);
    }
    refresh();
}

/// Esconde a janela. Ninguém entra com ela escondida, e sem a página ela quase não pesa.
fn hide() {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        ui.engine.ask(&Request::Close);
        ui.understood();
        ui.tell_in_use(false);
        // SAFETY: a janela pertence a esta thread.
        unsafe {
            let _ = ShowWindow(ui.window, SW_HIDE);
            let _ = KillTimer(Some(ui.window), 1);
        }
        if let Some(page) = ui.page.take() {
            page.close();
        }
        // shortcut: avisa uma vez por login, guardar em disco se alguém reclamar
        if !ui.told.replace(true) {
            tray::balloon(
                ui.window,
                "O VeloDesk continua ao lado do relógio. Se não aparecer, clique na setinha.",
            );
        }
    });
}

/// A página ficou pronta para carregar. Se a janela já se escondeu, não serve mais.
fn page_opened(page: Page) {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        // SAFETY: a janela pertence a esta thread.
        let wanted = unsafe { IsWindowVisible(ui.window).as_bool() };
        let old = if wanted {
            ui.page.replace(Some(page))
        } else {
            Some(page)
        };
        if let Some(old) = old {
            old.close();
        }
    });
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
        let (view, now) = (ui.view(), Instant::now());
        let next = texts(&view);
        let mut shown = ui.shown.borrow_mut();
        for ((hwnd, old), new) in ui.controls.iter().zip(shown.iter()).zip(&next) {
            if old != new {
                // SAFETY: os controles pertencem a esta thread e vivem enquanto a janela existir.
                let _ = unsafe { SetWindowTextW(*hwnd, &HSTRING::from(new)) };
            }
        }
        ui.banner.update(&view.notice());
        // SAFETY: a janela pertence a esta thread.
        let visible = unsafe { IsWindowVisible(ui.window).as_bool() };
        ui.tell_in_use(visible && has_person(ui.window));
        *shown = next;
        // Depois da moldura: o sinal de vida garante que ela acabou de ser conferida.
        let due = ui.last_alive.get().is_none_or(|at| now - at >= ALIVE_EVERY);
        if view.access != Stage::Closed && due {
            ui.last_alive.set(Some(now));
            ui.engine.ask(&Request::Alive);
        }

        match ui.page_status.get() {
            PageStatus::Ready => {
                let state = serde_json::to_string(&view).expect("só textos e números");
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
        for control in &ui.controls {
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
fn end_access() {
    UI.with(|ui| {
        if let Some(ui) = ui.get() {
            ui.engine.ask(&Request::Close);
        }
    });
}

/// Clique no botão simples, que é um só e faz o que está escrito nele
fn click() {
    let Some((window, view)) = UI.with(|ui| ui.get().map(|ui| (ui.window, ui.view()))) else {
        return;
    };
    act(match view.access {
        Stage::Offer if view.busy => return,
        Stage::Offer => match choose(window) {
            Some(action) => action,
            None => return,
        },
        Stage::Closed if !view.welcome.is_empty() => Action::Understood,
        Stage::Closed if view.refused => Action::Remove,
        Stage::Closed => Action::Allow,
        Stage::Waiting | Stage::Active => Action::Close,
    });
}

/// Sem a página, a escolha entre instalar e usar sem instalar é uma pergunta do Windows
fn choose(window: HWND) -> Option<Action> {
    let text = w!("Instalar o VeloDesk neste computador?\n\n\
        Sim: ele fica instalado e abre com o Windows.\n\
        Não: usar só desta vez, sem instalar.");
    // SAFETY: a janela pertence a esta thread.
    match unsafe { MessageBoxW(Some(window), text, w!("VeloDesk"), MB_YESNOCANCEL) } {
        IDYES => Some(Action::Install),
        IDNO => Some(Action::UseHere),
        _ => None,
    }
}

/// Pede a permissão ao Windows e instala, em outra thread: a pergunta espera o quanto a pessoa quiser
fn start_install(ui: &Ui) {
    if ui.installing.replace(true) {
        return;
    }
    ui.setup
        .set("Responda Sim à pergunta do Windows e espere alguns segundos.");
    let target = ui.window.0 as isize;
    std::thread::spawn(move || {
        let window = HWND(target as _);
        let result = match install_from_here(window) {
            Ok(Some(0)) => {
                wait_installed();
                DONE
            }
            Ok(Some(_)) => FAILED,
            Ok(None) => REFUSED,
            Err(e) => {
                log::error!("[Janela] A instalação não começou: {e:#}");
                FAILED
            }
        };
        // SAFETY: só manda uma mensagem; se a janela já fechou, o Windows recusa.
        let _ = unsafe { PostMessageW(Some(window), WM_INSTALL, WPARAM(result), LPARAM(0)) };
    });
}

/// Instala com o link do nome deste arquivo, levando o cadastro de quem já usava por ele
fn install_from_here(window: HWND) -> anyhow::Result<Option<u32>> {
    let path = identity::default_path()?;
    let options = format!("--install --identity \"{}\"", path.display());
    let code = install::with_permission(window, &options)?;
    if code == Some(0) {
        if let Some(token) = identity::token_from_exe_name(&std::env::current_exe()?) {
            install::forget_carried(&path, &token);
        }
    }
    Ok(code)
}

/// A instalação terminou. Se deu certo, quem continua é a janela instalada.
fn install_ended(result: usize) {
    let window = UI.with(|ui| {
        let ui = ui.get()?;
        ui.installing.set(false);
        ui.setup.set(match result {
            DONE => return Some(ui.window),
            REFUSED => {
                "Faltou a permissão de um administrador. Tente de novo, ou use sem instalar."
            }
            _ => "A instalação não terminou. Tente de novo, ou use sem instalar.",
        });
        None
    });
    match window {
        // SAFETY: a janela pertence a esta thread.
        Some(window) => drop(unsafe { DestroyWindow(window) }),
        None => refresh(),
    }
}

fn act(action: Action) {
    UI.with(|ui| {
        let Some(ui) = ui.get() else { return };
        let now = Instant::now();
        if !matches!(action, Action::Ready | Action::Support { .. }) {
            let previous = ui.last_click.replace(Some(now));
            if previous.is_some_and(|at| now - at < CLICK_GUARD) {
                return;
            }
        }
        match action {
            Action::Ready => {
                if let Some(page) = ui.page.borrow().as_ref() {
                    if page.show().is_ok() {
                        ui.posted.take();
                        ui.page_status.set(PageStatus::Ready);
                        show_controls(false);
                        page.focus();
                    }
                }
            }
            Action::Support { text } => {
                ui.engine.ask(&Request::Support { text });
            }
            Action::Allow => ui.engine.ask(&Request::Allow),
            Action::Close => ui.engine.ask(&Request::Close),
            Action::Install => start_install(ui),
            Action::UseHere if ui.installing.get() => {}
            Action::UseHere => ui.engine.ask(&Request::UseHere),
            Action::Understood => ui.understood(),
            Action::Remove => {
                // Fora do grupo do motor: a retirada para o serviço, e o grupo fecha com ele.
                let opened = std::env::current_exe()
                    .and_then(|exe| outside(Command::new(exe).arg("--uninstall")).spawn());
                if let Err(e) = opened {
                    log::error!("[Janela] A retirada não abriu: {e}");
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
        _ => None,
    }
}

/// O Explorer avisa todas as janelas quando recomeça
fn explorer_restarted() -> u32 {
    static MESSAGE: OnceLock<u32> = OnceLock::new();
    // SAFETY: só consulta o número da mensagem pelo nome.
    *MESSAGE.get_or_init(|| unsafe { RegisterWindowMessageW(w!("TaskbarCreated")) })
}

fn leave(reason: &'static str) {
    if let Some(engine) = UI.with(|ui| ui.get().map(|ui| Arc::clone(&ui.engine))) {
        engine.leave(reason);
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
    if msg == explorer_restarted() {
        tray::show(hwnd);
    }
    match msg {
        WM_COMMAND if wparam.0 == BUTTON_ID => click(), // BN_CLICKED é 0 na palavra alta
        WM_TIMER | WM_STATE => refresh(),
        WM_CLOSE => match UI.with(|ui| ui.get().map(|ui| ui.engine.view().access)) {
            Some(Stage::Offer) => drop(DestroyWindow(hwnd)), // não quis nem instalar nem usar
            _ => hide(),
        },
        WM_INSTALL => install_ended(wparam.0),
        tray::WM_TRAY => match lparam.0 as u32 {
            WM_LBUTTONUP => open(),
            WM_RBUTTONUP => {
                let installed = UI.with(|ui| ui.get().is_some_and(|ui| ui.installed));
                match tray::menu(hwnd, installed) {
                    Ok(tray::OPEN) => open(),
                    Ok(tray::QUIT) => drop(DestroyWindow(hwnd)),
                    _ => {}
                }
            }
            _ => {}
        },
        WM_CTLCOLORSTATIC => return LRESULT(GetSysColorBrush(COLOR_WINDOW).0 as isize),
        WM_SETFOCUS => UI.with(|ui| {
            if let Some(page) = ui.get().and_then(|ui| ui.page.try_borrow().ok()) {
                if let Some(page) = page.as_ref() {
                    page.focus();
                }
            }
        }),
        WM_DESTROY => {
            tray::hide(hwnd);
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
    fn only_one_program_opens_at_a_time() {
        let name = HSTRING::from(format!("Local\\VeloDeskTeste{}", std::process::id()));
        let name = PCWSTR(name.as_ptr());
        assert!(reserve(name));
        assert!(
            !reserve(name),
            "os dois se conectariam com o mesmo cadastro"
        );
        assert!(!reserve(name), "perguntar não toma o lugar");
    }

    #[test]
    fn windows_events_become_reasons() {
        let reason = |msg, wparam, lparam: u32| farewell(msg, WPARAM(wparam), LPARAM(lparam as _));
        assert_eq!(reason(WM_ENDSESSION, 1, 0), Some("shutdown"));
        assert_eq!(reason(WM_ENDSESSION, 1, ENDSESSION_LOGOFF), Some("logoff"));
        // Outro programa impediu o desligamento.
        assert_eq!(reason(WM_ENDSESSION, 0, ENDSESSION_LOGOFF), None);
        assert_eq!(reason(WM_TIMER, 1, 0), None);
    }

    #[test]
    fn the_first_window_of_each_person_says_what_was_installed() {
        let base = std::env::temp_dir().join(format!("velodesk-aviso-{}", std::process::id()));
        let folder = base.join("instalado");
        assert!(!knows(&folder));
        let view = View {
            welcome: welcome("Suporte Alfa"),
            ..View::default()
        };
        let [_, message, _, button] = texts(&view);
        assert_eq!(button, "Entendi");
        for said in [
            "A Suporte Alfa vê",
            "abre com o Windows",
            "seu código",
            "Aplicativos",
        ] {
            assert!(message.contains(said), "{message}");
        }
        // Sem conexão na primeira vez, o aviso não espera pelo nome.
        assert!(welcome("").contains("A empresa de suporte vê"));

        remember(&folder).unwrap();
        assert!(knows(&folder), "o aviso não se repete");
        std::fs::remove_dir_all(&base).unwrap();
    }

    #[test]
    fn the_window_says_who_can_enter_and_offers_the_right_action() {
        let closed = View {
            connection: "ID".into(),
            ..View::default()
        };
        let [connection, message, code, button] = texts(&closed);
        assert_eq!(
            (connection.as_str(), code.as_str(), button.as_str()),
            ("ID", "", "Permitir acesso")
        );
        assert!(message.contains("Ninguém"));
        assert_eq!(closed.notice(), "", "sem atendimento não há aviso");

        let waiting = View {
            access: Stage::Waiting,
            code: "042042".into(),
            time: "1:05".into(),
            ..View::default()
        };
        let [_, message, code, button] = texts(&waiting);
        assert_eq!((code.as_str(), button.as_str()), ("042 042", "Cancelar"));
        assert!(message.contains("1:05"));
        assert_eq!(waiting.notice(), "", "permitir ainda não é ser acessado");

        let mut active = View {
            access: Stage::Active,
            operator: "Ana & Cia".into(),
            time: "1:02:05".into(),
            ..View::default()
        };
        let [_, message, code, button] = texts(&active);
        assert_eq!((code.as_str(), button.as_str()), ("", "Encerrar acesso"));
        assert!(message.starts_with("Ana & Cia está"));
        assert_eq!(active.notice(), "1:02:05   Acesso remoto: Ana & Cia");

        active.shared = true;
        let [_, message, _, button] = texts(&active);
        assert_eq!(button, "Encerrar acesso");
        assert!(message.contains("diagnóstico ao Claude"), "{message}");
        assert_eq!(
            active.notice(),
            "1:02:05   Tela enviada ao Claude por Ana & Cia"
        );
    }
}
