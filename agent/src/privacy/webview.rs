//! Página da janela do cliente, no WebView2 que já vem no Windows.
//!
//! Ela só mostra o estado e devolve cliques: não acessa a internet, não navega, e quem decide
//! continua sendo o [`ConsentGate`](super::ConsentGate). Moldura, aviso no topo e o botão de lá
//! são do Windows e não dependem dela.

use rand_core::{OsRng, RngCore};
use serde::Deserialize;
use std::ffi::c_void;
use std::os::windows::ffi::OsStringExt;
use std::path::{Path, PathBuf};
use webview2_com::Microsoft::Web::WebView2::Win32::*;
use webview2_com::{
    CoTaskMemPWSTR, CoreWebView2EnvironmentOptions, CreateCoreWebView2ControllerCompletedHandler,
    CreateCoreWebView2EnvironmentCompletedHandler, NavigationStartingEventHandler,
    NewWindowRequestedEventHandler, ProcessFailedEventHandler, WebMessageReceivedEventHandler,
};
use windows::core::{s, w, Error, Interface, Result, HRESULT, HSTRING, PCWSTR, PWSTR};
use windows::Win32::Foundation::{ERROR_FILE_NOT_FOUND, HWND, RECT};
use windows::Win32::System::LibraryLoader::*;
use windows::Win32::System::Registry::*;
use windows::Win32::UI::WindowsAndMessaging::GetClientRect;

const PAGE: &str = include_str!("window.html");
/// Nenhum endereço existe para esta página: mesmo com uma falha nela, nada sai pela rede
// O diagnóstico do próprio WebView2 vai à Microsoft por outro caminho, que o Windows não deixa desligar aqui.
const OFFLINE: &str = "--host-resolver-rules=\"MAP * ~NOTFOUND\" --no-proxy-server \
    --disable-background-networking --disable-component-update";

/// O que a página pode pedir; qualquer outra mensagem é descartada
#[derive(Debug, Deserialize, PartialEq, Eq)]
#[serde(tag = "do", rename_all = "lowercase")]
pub enum Action {
    /// A página carregou e espera o estado
    Ready,
    Allow,
    /// Cancela a permissão ou encerra o atendimento
    Close,
    Install,
    /// Usar sem instalar
    UseHere,
    /// A pessoa leu o aviso da primeira vez
    Understood,
    /// Retirar o VeloDesk deste computador
    Remove,
    Support {
        text: String,
    },
}

/// Para onde vão os eventos. São chamados na thread da janela.
#[derive(Clone, Copy)]
pub struct Events {
    pub opened: fn(Page),
    pub action: fn(Action),
    /// A página não abriu ou parou de funcionar
    pub failed: fn(),
}

/// Use na thread que a abriu
pub struct Page {
    controller: ICoreWebView2Controller,
    view: ICoreWebView2,
}

impl Page {
    /// Entrega à página o estado, em JSON
    pub fn post(&self, state: &str) -> Result<()> {
        // SAFETY: objeto COM desta thread.
        unsafe { self.view.PostWebMessageAsJson(&HSTRING::from(state)) }
    }

    pub fn show(&self) -> Result<()> {
        // SAFETY: objeto COM desta thread.
        unsafe { self.controller.SetIsVisible(true) }
    }

    /// Leva o teclado para dentro da página
    pub fn focus(&self) {
        // SAFETY: objeto COM desta thread.
        let _ = unsafe {
            self.controller
                .MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC)
        };
    }

    pub fn close(self) {
        // SAFETY: objeto COM desta thread.
        let _ = unsafe { self.controller.Close() };
    }
}

/// Abre a página em `window`, escondida, com os arquivos dela em `folder`, e avisa por `events`. O
/// erro diz por que nem começou.
pub fn open(window: HWND, folder: &Path, events: Events) -> Result<()> {
    type CreateEnvironment =
        unsafe extern "system" fn(bool, i32, PCWSTR, *mut c_void, *mut c_void) -> HRESULT;

    let runtime = runtime().ok_or_else(|| Error::from(ERROR_FILE_NOT_FOUND.to_hresult()))?;
    let profile = HSTRING::from(folder.join("webview").as_os_str());
    // Outro programa poderia ligar por aqui a depuração remota da página.
    std::env::remove_var("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS");

    let created = CreateCoreWebView2EnvironmentCompletedHandler::create(Box::new(
        move |result, environment| {
            let opening = result.and(match environment {
                // SAFETY: a janela existe enquanto esta thread recebe eventos.
                Some(environment) => unsafe { create_view(&environment, window, events) },
                None => Err(Error::empty()),
            });
            opening.inspect_err(|_| (events.failed)())
        },
    ));
    let options = CoreWebView2EnvironmentOptions::default();
    // SAFETY: a biblioteca vem da pasta da Microsoft, que só administradores alteram, e a função
    // mantém referências próprias aos objetos que recebe.
    unsafe {
        options.set_additional_browser_arguments(OFFLINE.into());
        options.set_is_custom_crash_reporting_enabled(true); // relatório de falha não sai do computador
        let options: ICoreWebView2EnvironmentOptions = options.into();
        let flags = LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_SYSTEM32;
        let library = LoadLibraryExW(&HSTRING::from(runtime.as_os_str()), None, flags)?;
        // O carregador oficial é uma DLL à parte; este é o ponto de entrada que ele chama.
        let create = GetProcAddress(library, s!("CreateWebViewEnvironmentWithOptionsInternal"))
            .ok_or_else(Error::from_thread)?;
        let create: CreateEnvironment = std::mem::transmute(create);
        create(
            true,
            0,
            PCWSTR(profile.as_ptr()),
            options.as_raw(),
            created.as_raw(),
        )
        .ok()
    }
}

/// O WebView2 instalado para a máquina toda. O instalado por um usuário não serve: ele pode ser
/// trocado sem permissão de administrador.
fn runtime() -> Option<PathBuf> {
    let mut path = [0u16; 512];
    let mut size = size_of_val(&path) as u32;
    // SAFETY: `size` é o tamanho do destino em bytes.
    let found = unsafe {
        RegGetValueW(
            HKEY_LOCAL_MACHINE,
            w!("SOFTWARE\\Microsoft\\EdgeUpdate\\ClientState\\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"),
            w!("EBWebView"),
            RRF_RT_REG_SZ | RRF_SUBKEY_WOW6432KEY,
            None,
            Some(path.as_mut_ptr().cast()),
            Some(&mut size),
        )
    };
    found.ok().ok()?;
    let length = path.iter().position(|c| *c == 0)?;
    let folder = PathBuf::from(std::ffi::OsString::from_wide(&path[..length]));
    let library = folder.join("EBWebView\\x64\\EmbeddedBrowserWebView.dll");
    (folder.is_absolute() && library.is_file()).then_some(library)
}

unsafe fn create_view(
    environment: &ICoreWebView2Environment,
    window: HWND,
    events: Events,
) -> Result<()> {
    let created = CreateCoreWebView2ControllerCompletedHandler::create(Box::new(
        move |result, controller| {
            let opening = result.and(match controller {
                Some(controller) => load(controller, window, events),
                None => Err(Error::empty()),
            });
            opening.inspect_err(|_| (events.failed)())
        },
    ));
    environment.CreateCoreWebView2Controller(window, &created)
}

unsafe fn load(controller: ICoreWebView2Controller, window: HWND, events: Events) -> Result<()> {
    let mut area = RECT::default();
    GetClientRect(window, &mut area)?;
    controller.SetIsVisible(false)?;
    controller.SetBounds(area)?;
    let view = controller.CoreWebView2()?;

    let settings: ICoreWebView2Settings4 = view.Settings()?.cast()?;
    settings.SetAreDevToolsEnabled(false)?;
    settings.SetAreDefaultContextMenusEnabled(false)?;
    settings.SetAreDefaultScriptDialogsEnabled(false)?;
    settings.SetAreHostObjectsAllowed(false)?;
    settings.SetAreBrowserAcceleratorKeysEnabled(false)?;
    settings.SetIsBuiltInErrorPageEnabled(false)?;
    settings.SetIsStatusBarEnabled(false)?;
    settings.SetIsZoomControlEnabled(false)?;
    settings.SetIsGeneralAutofillEnabled(false)?;
    settings.SetIsPasswordAutosaveEnabled(false)?;
    // A página nunca navega: consultar a reputação dela na Microsoft só abriria conexões à toa.
    if let Ok(settings) = settings.cast::<ICoreWebView2Settings8>() {
        settings.SetIsReputationCheckingRequired(false)?;
    }

    let mut token = 0;
    let mut loaded = false;
    view.add_NavigationStarting(
        &NavigationStartingEventHandler::create(Box::new(move |_, args| {
            // Só a página embutida carrega, e uma vez.
            match args {
                Some(args) if std::mem::replace(&mut loaded, true) => args.SetCancel(true),
                _ => Ok(()),
            }
        })),
        &mut token,
    )?;
    view.add_NewWindowRequested(
        &NewWindowRequestedEventHandler::create(Box::new(|_, args| {
            args.map_or(Ok(()), |args| args.SetHandled(true))
        })),
        &mut token,
    )?;
    view.add_ProcessFailed(
        &ProcessFailedEventHandler::create(Box::new(move |_, args| {
            let mut kind = COREWEBVIEW2_PROCESS_FAILED_KIND::default();
            if let Some(args) = args {
                args.ProcessFailedKind(&mut kind)?;
            }
            // Os demais processos o WebView2 recupera sozinho.
            if [
                COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED,
                COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED,
                COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE,
            ]
            .contains(&kind)
            {
                (events.failed)();
            }
            Ok(())
        })),
        &mut token,
    )?;
    view.add_WebMessageReceived(
        &WebMessageReceivedEventHandler::create(Box::new(move |_, args| {
            let mut json = PWSTR::null();
            if let Some(args) = args {
                args.WebMessageAsJson(&mut json)?;
            }
            let json = CoTaskMemPWSTR::from(json).to_string();
            match serde_json::from_str(&json) {
                Ok(action) => (events.action)(action),
                Err(e) => log::warn!("[Janela] Mensagem da página descartada: {e}"),
            }
            Ok(())
        })),
        &mut token,
    )?;

    // O número sorteado só autoriza o estilo e o script que estão no executável.
    let nonce = format!("{:016x}{:016x}", OsRng.next_u64(), OsRng.next_u64());
    view.NavigateToString(&HSTRING::from(PAGE.replace("{{NONCE}}", &nonce)))?;
    (events.opened)(Page { controller, view });
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::RefCell;
    use std::time::{Duration, Instant};
    use windows::Win32::System::Com::{CoInitializeEx, COINIT_APARTMENTTHREADED};
    use windows::Win32::UI::WindowsAndMessaging::*;

    #[test]
    fn only_known_requests_are_understood() {
        let parse = |json| serde_json::from_str::<Action>(json).ok();
        assert_eq!(parse(r#"{"do":"allow"}"#), Some(Action::Allow));
        let text = "\"><script>".to_string();
        let support = r#"{"do":"support","text":"\"><script>"}"#;
        assert_eq!(parse(support), Some(Action::Support { text }));
        for bad in [
            "null",
            "\"allow\"",
            r#"{"do":"run"}"#,
            r#"{"do":"support"}"#,
        ] {
            assert_eq!(parse(bad), None, "{bad}");
        }
    }

    #[test]
    fn the_page_loads_nothing_from_outside() {
        assert!(PAGE.contains("default-src 'none'"));
        for outside in ["http:", "https:", "//cdn", "@import", "innerHTML", "eval("] {
            assert!(!PAGE.contains(outside), "{outside}");
        }
    }

    thread_local! {
        static SEEN: RefCell<(Option<Page>, Vec<String>)> = const { RefCell::new((None, Vec::new())) };
    }

    #[test]
    fn the_page_opens_and_answers() {
        // Sem o WebView2 (servidor de integração), a janela simples é usada.
        if runtime().is_none() {
            return;
        }
        let note = |text: String| SEEN.with(|seen| seen.borrow_mut().1.push(text));
        // SAFETY: janela e mensagens desta thread.
        unsafe {
            let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED);
            let (class, style) = (w!("STATIC"), WS_POPUP);
            let window = CreateWindowExW(
                WINDOW_EX_STYLE::default(),
                class,
                None,
                style,
                0,
                0,
                400,
                480,
                None,
                None,
                None,
                None,
            )
            .unwrap();
            let events = Events {
                opened: |page| SEEN.with(|seen| seen.borrow_mut().0 = Some(page)),
                action: |action| {
                    SEEN.with(|seen| seen.borrow_mut().1.push(format!("{action:?}")));
                },
                failed: || SEEN.with(|seen| seen.borrow_mut().1.push("falhou".into())),
            };
            if let Err(e) = open(window, &std::env::temp_dir().join("velodesk-teste"), events) {
                note(e.to_string());
            }
            let start = Instant::now();
            let mut msg = MSG::default();
            while SEEN.with(|seen| seen.borrow().1.is_empty())
                && start.elapsed() < Duration::from_secs(20)
            {
                while PeekMessageW(&mut msg, None, 0, 0, PM_REMOVE).as_bool() {
                    DispatchMessageW(&msg);
                }
                std::thread::sleep(Duration::from_millis(5));
            }
            let (page, seen) = SEEN.with(|seen| seen.take());
            assert_eq!(seen, ["Ready"]);
            page.unwrap().close();
            let _ = DestroyWindow(window);
        }
    }
}
