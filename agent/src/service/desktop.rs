//! A tela que recebe mouse e teclado. O Windows tem mais de uma, e cada thread trabalha em uma só.

use std::cell::RefCell;
use windows::Win32::Foundation::HANDLE;
use windows::Win32::System::StationsAndDesktops::*;

const GENERIC_ALL: u32 = 0x1000_0000;
const DESKTOP_READOBJECTS: u32 = 1;

/// Uma das telas do Windows: a normal ("Default") ou a segura ("Winlogon"), da pergunta do UAC e
/// da senha. Na segura, só a conta do sistema entra.
struct Desktop {
    handle: HDESK,
    name: String,
}

impl Drop for Desktop {
    fn drop(&mut self) {
        // SAFETY: aberta por `input`. Se ainda for a desta thread, o Windows recusa e a mantém.
        let _ = unsafe { CloseDesktop(self.handle) };
    }
}

/// A tela que recebe mouse e teclado agora
fn input(access: u32) -> windows::core::Result<Desktop> {
    let mut name = [0u16; 64];
    // SAFETY: destinos locais, com o tamanho informado.
    unsafe {
        let access = DESKTOP_ACCESS_FLAGS(access);
        let handle = OpenInputDesktop(DESKTOP_CONTROL_FLAGS(0), false, access)?;
        let mut desktop = Desktop {
            handle,
            name: String::new(),
        };
        GetUserObjectInformationW(
            HANDLE(handle.0),
            UOI_NAME,
            Some(name.as_mut_ptr().cast()),
            size_of_val(&name) as u32,
            None,
        )?;
        let end = name.iter().position(|c| *c == 0).unwrap_or(name.len());
        desktop.name = String::from_utf16_lossy(&name[..end]);
        Ok(desktop)
    }
}

thread_local! {
    /// A tela em que [`follow_input`] deixou esta thread
    static CURRENT: RefCell<Option<Desktop>> = const { RefCell::new(None) };
}

/// Passa esta thread para a tela em uso e diz se é a normal. A thread não pode ter janelas.
pub fn follow_input() -> windows::core::Result<bool> {
    let next = input(GENERIC_ALL)?;
    let default = next.name.eq_ignore_ascii_case("Default");
    CURRENT.with_borrow_mut(|current| {
        if current.as_ref().is_none_or(|old| old.name != next.name) {
            // SAFETY: a tela fica aberta enquanto for a desta thread.
            unsafe { SetThreadDesktop(next.handle)? };
            *current = Some(next);
        }
        Ok(default)
    })
}

/// A tela em uso ainda é aquela em que [`follow_input`] deixou esta thread
pub fn still_here() -> bool {
    input(DESKTOP_READOBJECTS).is_ok_and(|now| {
        CURRENT.with_borrow(|old| old.as_ref().is_some_and(|old| old.name == now.name))
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_thread_follows_the_normal_screen() {
        // Sem ninguém na tela (servidor de integração), não há o que seguir.
        let Ok(default) = follow_input() else { return };
        assert!(default);
        assert!(still_here());
        assert!(follow_input().unwrap(), "seguir de novo não muda nada");
    }
}
