//! Ícone ao lado do relógio: diz que o programa está aberto e traz a janela de volta.

use windows::core::{Result, HSTRING, PCWSTR};
use windows::Win32::Foundation::{HWND, POINT};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Shell::*;
use windows::Win32::UI::WindowsAndMessaging::*;

/// Mensagem que o ícone manda à janela; o que aconteceu vem em `lParam`
pub const WM_TRAY: u32 = WM_APP + 1;
pub const OPEN: usize = 1;
pub const QUIT: usize = 2;

/// Instalado, o programa não se fecha por aqui: retirar é em Configurações > Aplicativos
fn items(installed: bool) -> &'static [(usize, &'static str)] {
    const ALL: [(usize, &str); 2] = [(OPEN, "Abrir"), (QUIT, "Sair")];
    &ALL[..if installed { 1 } else { 2 }]
}

/// Identificado por janela e número: com um GUID, o Windows o prenderia ao caminho do executável,
/// que muda a cada versão.
fn icon(window: HWND) -> NOTIFYICONDATAW {
    NOTIFYICONDATAW {
        cbSize: size_of::<NOTIFYICONDATAW>() as u32,
        hWnd: window,
        uID: 1,
        ..Default::default()
    }
}

fn copy(text: &str, to: &mut [u16]) {
    for (to, unit) in to.iter_mut().zip(text.encode_utf16()) {
        *to = unit;
    }
}

/// Mostra o ícone. Chamar de novo quando o Explorer reinicia: ele esquece todos.
pub fn show(window: HWND) {
    let mut data = icon(window);
    data.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP;
    data.uCallbackMessage = WM_TRAY;
    copy("VeloDesk", &mut data.szTip);
    // SAFETY: a estrutura vive durante as chamadas; o ícone vem do próprio executável.
    unsafe {
        let small = |metric| GetSystemMetrics(metric);
        data.hIcon = GetModuleHandleW(None)
            .and_then(|instance| {
                LoadImageW(
                    Some(instance.into()),
                    PCWSTR(1 as _), // assets/velodesk.rc
                    IMAGE_ICON,
                    small(SM_CXSMICON),
                    small(SM_CYSMICON),
                    LR_DEFAULTCOLOR,
                )
            })
            .map(|image| HICON(image.0))
            .unwrap_or_default();
        if !Shell_NotifyIconW(NIM_ADD, &data).as_bool() {
            log::info!("[Janela] O Explorer ainda não aceitou o ícone");
        }
        let _ = DestroyIcon(data.hIcon); // o Explorer guarda uma cópia
    }
}

pub fn hide(window: HWND) {
    // SAFETY: a estrutura vive durante a chamada.
    let _ = unsafe { Shell_NotifyIconW(NIM_DELETE, &icon(window)) };
}

/// Aviso curto, ao lado do ícone
pub fn balloon(window: HWND, text: &str) {
    let mut data = icon(window);
    data.uFlags = NIF_INFO;
    data.dwInfoFlags = NIIF_INFO;
    copy("VeloDesk", &mut data.szInfoTitle);
    copy(text, &mut data.szInfo);
    // SAFETY: a estrutura vive durante a chamada.
    let _ = unsafe { Shell_NotifyIconW(NIM_MODIFY, &data) };
}

/// Abre o menu junto ao ponteiro e devolve a escolha, ou 0
pub fn menu(window: HWND, installed: bool) -> Result<usize> {
    // SAFETY: o menu é desta thread e destruído em seguida.
    unsafe {
        let menu = CreatePopupMenu()?;
        for (id, text) in items(installed) {
            AppendMenuW(menu, MF_STRING, *id, &HSTRING::from(*text))?;
        }
        let mut at = POINT::default();
        GetCursorPos(&mut at)?;
        // Sem isto, o menu não some quando a pessoa clica fora dele.
        let _ = SetForegroundWindow(window);
        let flags = TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON;
        let chosen = TrackPopupMenu(menu, flags, at.x, at.y, None, window, None);
        let _ = DestroyMenu(menu);
        Ok(chosen.0 as usize)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_menu_only_offers_to_quit_when_not_installed() {
        assert_eq!(items(false), [(OPEN, "Abrir"), (QUIT, "Sair")]);
        assert_eq!(items(true), [(OPEN, "Abrir")]);
    }
}
