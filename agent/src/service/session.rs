//! Sessões do Windows: cada pessoa que entra tem a sua, e a tela de login também.

use windows::Win32::System::RemoteDesktop::{ProcessIdToSessionId, WTSGetActiveConsoleSessionId};
use windows::Win32::System::Threading::GetCurrentProcessId;

/// Sessão que está na tela do próprio computador; `None` enquanto o Windows troca de uma para outra
pub fn console() -> Option<u32> {
    // SAFETY: consulta sem ponteiros.
    let session = unsafe { WTSGetActiveConsoleSessionId() };
    (session != u32::MAX).then_some(session)
}

/// Sessão em que este processo está
pub fn own() -> u32 {
    let mut session = 0;
    // SAFETY: destino local.
    let _ = unsafe { ProcessIdToSessionId(GetCurrentProcessId(), &mut session) };
    session
}
