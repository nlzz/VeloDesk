//! Instalar, manter e retirar. O que mexe no computador roda com administrador ou com a conta do
//! sistema, e por isso nada é lido de pasta que uma pessoa comum altera, menos o cadastro dela, que é
//! conferido.

use crate::identity::{self, DeviceIdentity};
use crate::service::manager::{Service, SERVICE_NAME};
use anyhow::{bail, Context};
use std::fs::File;
use std::io::Read;
use std::os::windows::fs::OpenOptionsExt;
use std::os::windows::process::CommandExt;
use std::path::{Component, Path, PathBuf, Prefix};
use std::process::Command;
use std::time::{Duration, Instant};
use windows::core::{w, Interface, Owned, GUID, HSTRING, PCWSTR};
use windows::Win32::Foundation::{
    LocalFree, ERROR_ALREADY_EXISTS, ERROR_CANCELLED, ERROR_SHARING_VIOLATION, HLOCAL, HWND,
};
use windows::Win32::Security::Authorization::*;
use windows::Win32::Security::{PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES};
use windows::Win32::Storage::FileSystem::{
    CreateDirectoryW, MoveFileExW, MOVEFILE_DELAY_UNTIL_REBOOT,
};
use windows::Win32::System::Com::*;
use windows::Win32::System::Registry::*;
use windows::Win32::System::Threading::{
    GetExitCodeProcess, WaitForSingleObject, CREATE_NO_WINDOW, INFINITE,
};
use windows::Win32::UI::Shell::*;
use windows::Win32::UI::WindowsAndMessaging::*;

/// Só a conta do sistema e os administradores, sem herdar nada da pasta de cima
const PRIVATE: PCWSTR = w!("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)");
/// Enquanto outra instalação, troca ou retirada trabalha, esta espera
const TURN: Duration = Duration::from_secs(180);
/// Não pode ser só "VeloDesk": é o nome que o Windows dá às regras que ele mesmo cria para o programa
const RULE: &str = SERVICE_NAME;
const UNINSTALL_KEY: PCWSTR =
    w!("SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\VeloDesk");

/// O que já existe neste computador
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Found {
    Nothing,
    /// Instalado, com outro link, que o servidor nunca aceitou
    Waiting,
    Enrolled,
}

#[derive(Debug, PartialEq)]
pub enum Plan {
    Install,
    /// Troca o link que nunca funcionou pelo novo
    ReplaceToken,
    Nothing,
}

/// Instalado, `--install` não troca a versão nem o cadastro: cada link renovado tem outro token, e
/// aceitá-lo duplicaria no painel todos os computadores de um domínio.
fn plan(found: Found, token: Option<&str>) -> Plan {
    match (found, token) {
        (Found::Nothing, _) => Plan::Install,
        (Found::Waiting, Some(_)) => Plan::ReplaceToken,
        _ => Plan::Nothing,
    }
}

/// Pasta da instalação. Vem do Windows, e não de uma variável que a pessoa pudesse mudar.
pub fn folder() -> anyhow::Result<PathBuf> {
    Ok(known_folder(&FOLDERID_ProgramFiles)?.join("VeloDesk"))
}

/// Cadastro, registro e recados entre os processos
pub fn data() -> anyhow::Result<PathBuf> {
    Ok(folder()?.join("dados"))
}

/// O que a janela instalada guarda de cada pessoa; não tem credencial
pub fn person_folder() -> anyhow::Result<PathBuf> {
    Ok(identity::person_folder()?.join("instalado"))
}

fn known_folder(id: &GUID) -> anyhow::Result<PathBuf> {
    // SAFETY: o texto devolvido é copiado e solto em seguida.
    unsafe {
        let path = SHGetKnownFolderPath(id, KF_FLAG_DEFAULT, None)?;
        let copied = path.to_string();
        CoTaskMemFree(Some(path.0.cast()));
        Ok(copied?.into())
    }
}

pub fn exe_name(version: &str) -> String {
    format!("velodesk-{version}.exe")
}

/// Instala, ou completa uma instalação interrompida. `person` é o cadastro de quem já usava sem
/// instalar.
pub fn install(token: Option<String>, person: Option<&Path>) -> anyhow::Result<()> {
    // Antes de tudo, e até o fim: ninguém troca este arquivo por outro enquanto ele é copiado.
    let mut own = File::options()
        .read(true)
        .share_mode(1) // só leitura
        .open(std::env::current_exe()?)?;

    let (folder, data) = (folder()?, data()?);
    std::fs::create_dir_all(&folder)?;
    create_private(&data)?;
    let _turn = take_turn(&data)?;

    let identity_path = data.join("device.json");
    let service = Service::open()?;
    let found = match (&service, identity::load(&identity_path)) {
        (None, _) => Found::Nothing,
        (Some(_), Ok(Some(stored)))
            if !stored.credential.is_empty()
                || Some(&stored.enrollment_token) == token.as_ref() =>
        {
            Found::Enrolled
        }
        (Some(_), _) => Found::Waiting,
    };
    let plan = plan(found, token.as_deref());
    log::info!("[Instalação] Encontrado: {found:?}. A fazer: {plan:?}");
    let new_identity = || {
        let token = token.context("sem link de cadastro; peça um ao seu técnico")?;
        let known = person.and_then(|path| person_identity(path, &token));
        anyhow::Ok(known.unwrap_or(DeviceIdentity {
            enrollment_token: token,
            credential: String::new(),
        }))
    };
    match (plan, service) {
        (Plan::Install, _) => {
            let identity = new_identity()?;
            let version = env!("CARGO_PKG_VERSION");
            let exe = folder.join(exe_name(version));
            let mut program = Vec::new();
            own.read_to_end(&mut program)?;
            identity::write_safely(&exe, &program)?;
            identity::save(&identity_path, &identity)?;
            align(version)?;
            // Por último: sem o serviço, a instalação não conta, e repetir a completa.
            Service::create(&exe)?.start()?;
        }
        (Plan::ReplaceToken, Some(service)) => {
            identity::save(&identity_path, &new_identity()?)?;
            service.stop()?;
            service.start()?;
        }
        (_, Some(service)) => service.start()?,
        (_, None) => bail!("o serviço sumiu no meio da instalação"),
    }
    Ok(())
}

/// Abre este programa com administrador e espera ele terminar. `None` se a pessoa não permitiu.
pub fn with_permission(window: HWND, options: &str) -> anyhow::Result<Option<u32>> {
    let program = HSTRING::from(std::env::current_exe()?.as_os_str());
    let options = HSTRING::from(options);
    let mut request = SHELLEXECUTEINFOW {
        cbSize: size_of::<SHELLEXECUTEINFOW>() as u32,
        fMask: SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC,
        hwnd: window, // a pergunta vem na frente desta janela, e não piscando na barra
        lpVerb: w!("runas"),
        lpFile: PCWSTR(program.as_ptr()),
        lpParameters: PCWSTR(options.as_ptr()),
        nShow: SW_SHOWNORMAL.0,
        ..Default::default()
    };
    // SAFETY: os textos vivem até o fim; o processo devolvido é solto ao sair.
    unsafe {
        let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED);
        match ShellExecuteExW(&mut request) {
            Err(e) if e.code() == ERROR_CANCELLED.to_hresult() => return Ok(None),
            opened => opened?,
        }
        let process = Owned::new(request.hProcess);
        WaitForSingleObject(*process, INFINITE);
        let mut code = 1;
        GetExitCodeProcess(*process, &mut code)?;
        Ok(Some(code))
    }
}

/// Mensagem do próprio Windows, para quando não há janela do VeloDesk
pub fn message(text: &str, kind: MESSAGEBOX_STYLE) -> MESSAGEBOX_RESULT {
    let kind = kind | MB_SETFOREGROUND | MB_TOPMOST;
    // SAFETY: o texto vive até a pessoa responder.
    unsafe { MessageBoxW(None, &HSTRING::from(text), w!("VeloDesk"), kind) }
}

/// Retira o VeloDesk. Sem administrador, confirma com a pessoa e pede a permissão ao Windows, que
/// não faz isso sozinho com um programa de 64 bits.
pub fn uninstall() -> anyhow::Result<()> {
    // SAFETY: só consulta a conta deste processo.
    if unsafe { IsUserAnAdmin() }.as_bool() {
        return remove();
    }
    let question = "Retirar o VeloDesk deste computador?\n\n\
        O suporte não poderá mais acessá-lo. Para voltar, será preciso um link do seu técnico.";
    if message(question, MB_YESNO | MB_ICONQUESTION) != IDYES {
        return Ok(());
    }
    let (text, icon) = match with_permission(HWND::default(), "--uninstall") {
        Ok(Some(0)) => {
            forget_person();
            (
                "O VeloDesk foi retirado deste computador.",
                MB_ICONINFORMATION,
            )
        }
        Ok(None) => (
            "O VeloDesk continua instalado: faltou a permissão de um administrador.",
            MB_ICONWARNING,
        ),
        _ => (
            "A retirada não terminou. Reinicie o computador e tente de novo.",
            MB_ICONERROR,
        ),
    };
    message(text, icon);
    Ok(())
}

/// Apaga a pasta desta pessoa. A página pode levar um instante para soltar os arquivos.
fn forget_person() {
    let Ok(folder) = person_folder() else { return };
    for _ in 0..10 {
        if std::fs::remove_dir_all(&folder).is_ok() || !folder.exists() {
            return;
        }
        std::thread::sleep(Duration::from_millis(300));
    }
}

fn remove() -> anyhow::Result<()> {
    let (folder, data) = (folder()?, data()?);
    let turn = data.is_dir().then(|| take_turn(&data)).transpose()?;
    if let Some(service) = Service::open()? {
        service.stop()?; // o motor se despede antes
        service.delete()?;
    }
    remove_firewall_rule();
    let _ = std::fs::remove_file(shortcut()?);
    drop(turn);
    if folder.is_dir() {
        if data.is_dir() {
            std::fs::remove_dir_all(&data)?;
        }
        for file in std::fs::read_dir(&folder)? {
            discard(&file?.path())?;
        }
        let _ = std::fs::remove_dir(&folder); // já vazia: um terminal aberto nela não desfaz a retirada
    }
    // Por último: se algo falhou antes, dá para tentar de novo por Aplicativos.
    // SAFETY: só apaga a entrada que `align` criou.
    let _ = unsafe { RegDeleteTreeW(HKEY_LOCAL_MACHINE, UNINSTALL_KEY) };
    Ok(())
}

/// Apaga um arquivo. Um programa em execução não se apaga, mas se move: ele vai para a pasta
/// temporária do Windows e some na próxima vez que o computador ligar.
fn discard(file: &Path) -> anyhow::Result<()> {
    if std::fs::remove_file(file).is_ok() {
        return Ok(());
    }
    let name = file.file_name().context("arquivo sem nome")?;
    let name = format!("{}-{}", std::process::id(), name.to_string_lossy());
    let gone = known_folder(&FOLDERID_Windows)?.join("Temp").join(name);
    std::fs::rename(file, &gone)?;
    let gone = HSTRING::from(gone.as_os_str());
    // SAFETY: o caminho vive durante a chamada.
    Ok(unsafe { MoveFileExW(&gone, None, MOVEFILE_DELAY_UNTIL_REBOOT) }?)
}

/// Refaz o que aponta para o executável: regra de firewall, atalho e Aplicativos instalados
pub fn align(version: &str) -> anyhow::Result<()> {
    let exe = &folder()?.join(exe_name(version));
    remove_firewall_rule();
    // Sem ela, o Windows perguntaria à pessoa no primeiro atendimento.
    let program = format!("program={}", exe.display());
    let rule = ["add", "rule", &format!("name={RULE}"), &program];
    let what = ["dir=in", "action=allow", "protocol=udp", "profile=any"];
    if !netsh(rule.iter().chain(&what))? {
        log::warn!("[Instalação] O Windows não aceitou a regra de firewall");
    }
    create_shortcut(&shortcut()?, exe)?;

    let uninstall = format!("\"{}\" --uninstall", exe.display());
    let size = std::fs::metadata(exe)?.len() as u32 / 1024;
    for (name, value) in [
        (w!("DisplayName"), "VeloDesk"),
        (w!("DisplayVersion"), version),
        (w!("Publisher"), "VeloDesk"),
        (w!("DisplayIcon"), &exe.display().to_string()),
        (w!("UninstallString"), &uninstall),
    ] {
        let value: Vec<u16> = value.encode_utf16().chain([0]).collect();
        set_value(name, REG_SZ, &value)?;
    }
    for (name, value) in [
        (w!("EstimatedSize"), size),
        (w!("NoModify"), 1),
        (w!("NoRepair"), 1),
    ] {
        set_value(name, REG_DWORD, &[value])?;
    }
    Ok(())
}

fn set_value<T>(name: PCWSTR, kind: REG_VALUE_TYPE, value: &[T]) -> windows::core::Result<()> {
    let size = size_of_val(value) as u32;
    // SAFETY: a fatia vive durante a chamada, com o tamanho informado.
    unsafe {
        RegSetKeyValueW(
            HKEY_LOCAL_MACHINE,
            UNINSTALL_KEY,
            name,
            kind.0,
            Some(value.as_ptr().cast()),
            size,
        )
    }
    .ok()
}

fn remove_firewall_rule() {
    let _ = netsh(["delete", "rule", &format!("name={RULE}")].iter());
}

/// Regra de firewall pela ferramenta do próprio Windows. Devolve se ela deu certo.
fn netsh<'a>(options: impl Iterator<Item = &'a &'a str>) -> anyhow::Result<bool> {
    let tool = known_folder(&FOLDERID_System)?.join("netsh.exe");
    let output = Command::new(tool)
        .args(["advfirewall", "firewall"])
        .args(options)
        .creation_flags(CREATE_NO_WINDOW.0)
        .output()?;
    Ok(output.status.success())
}

fn shortcut() -> anyhow::Result<PathBuf> {
    Ok(known_folder(&FOLDERID_CommonPrograms)?.join("VeloDesk.lnk"))
}

fn create_shortcut(at: &Path, exe: &Path) -> anyhow::Result<()> {
    // SAFETY: objetos COM criados e usados nesta thread.
    unsafe {
        let _ = CoInitializeEx(None, COINIT_APARTMENTTHREADED);
        let link: IShellLinkW = CoCreateInstance(&ShellLink, None, CLSCTX_INPROC_SERVER)?;
        link.SetPath(&HSTRING::from(exe.as_os_str()))?;
        link.SetDescription(w!("Suporte remoto"))?;
        let file: IPersistFile = link.cast()?;
        file.Save(&HSTRING::from(at.as_os_str()), true)?;
    }
    Ok(())
}

/// Cria a pasta já fechada: ela nunca existe com o acesso da pasta de cima
fn create_private(path: &Path) -> anyhow::Result<()> {
    let mut access = PSECURITY_DESCRIPTOR::default();
    // SAFETY: a descrição vive até a pasta ser criada e é solta em seguida.
    let created = unsafe {
        ConvertStringSecurityDescriptorToSecurityDescriptorW(
            PRIVATE,
            SDDL_REVISION_1,
            &mut access,
            None,
        )?;
        let security = SECURITY_ATTRIBUTES {
            nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
            lpSecurityDescriptor: access.0,
            ..Default::default()
        };
        let created = CreateDirectoryW(&HSTRING::from(path.as_os_str()), Some(&security));
        LocalFree(Some(HLOCAL(access.0)));
        created
    };
    match created {
        Err(e) if e.code() == ERROR_ALREADY_EXISTS.to_hresult() => Ok(()),
        created => created.with_context(|| format!("sem criar {}", path.display())),
    }
}

/// Espera a vez e a segura enquanto o arquivo devolvido existir
pub fn take_turn(data: &Path) -> anyhow::Result<File> {
    take_turn_within(data, TURN)
}

fn take_turn_within(data: &Path, limit: Duration) -> anyhow::Result<File> {
    let start = Instant::now();
    loop {
        // Ninguém mais o abre enquanto estiver aberto aqui; se este programa cair, o Windows solta.
        let mut turn = File::options();
        turn.write(true).create(true).truncate(true).share_mode(0);
        match turn.open(data.join("trava")) {
            Ok(turn) => return Ok(turn),
            Err(e) if e.raw_os_error() != Some(ERROR_SHARING_VIOLATION.0 as i32) => {
                return Err(e.into());
            }
            Err(_) if start.elapsed() >= limit => bail!("outra instalação não terminou a tempo"),
            Err(_) => std::thread::sleep(Duration::from_millis(100)),
        }
    }
}

/// Cadastro de quem já usava sem instalar, para continuar o mesmo computador no painel. O arquivo é
/// da pessoa, então só vale se for o cadastro deste mesmo link.
fn person_identity(path: &Path, token: &str) -> Option<DeviceIdentity> {
    // Num caminho de rede, o administrador se apresentaria a outro computador.
    let Some(Component::Prefix(prefix)) = path.components().next() else {
        return None;
    };
    if !matches!(prefix.kind(), Prefix::Disk(_)) {
        return None;
    }
    let identity = identity::load(path).ok()??;
    (identity.enrollment_token == token && !identity.credential.is_empty()).then_some(identity)
}

/// Apaga o cadastro da pessoa que a instalação levou para a pasta protegida. O de outro link não foi
/// levado, e fica.
pub fn forget_carried(path: &Path, token: &str) {
    if person_identity(path, token).is_some() {
        if let Err(e) = std::fs::remove_file(path) {
            log::warn!("[Instalação] O cadastro antigo não foi apagado: {e}");
        }
    }
}

#[cfg(test)]
pub(crate) mod tests {
    use super::*;

    pub(crate) struct Folder(pub(crate) PathBuf);

    impl Folder {
        pub(crate) fn new(name: &str) -> Self {
            let name = format!("velodesk-{name}-{}", std::process::id());
            let path = std::env::temp_dir().join(name);
            std::fs::create_dir_all(&path).unwrap();
            Self(path)
        }
    }

    impl Drop for Folder {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    #[test]
    fn repeating_the_installation_changes_nothing() {
        assert_eq!(plan(Found::Nothing, Some("a")), Plan::Install);
        assert_eq!(plan(Found::Enrolled, Some("a")), Plan::Nothing);
        assert_eq!(plan(Found::Enrolled, None), Plan::Nothing);
    }

    #[test]
    fn a_renewed_domain_link_keeps_the_enrollment() {
        // O script do domínio roda a cada início, com o link que estiver nele.
        assert_eq!(plan(Found::Enrolled, Some("renovado")), Plan::Nothing);
    }

    #[test]
    fn an_unused_expired_link_is_replaced() {
        assert_eq!(plan(Found::Waiting, Some("novo")), Plan::ReplaceToken);
        assert_eq!(plan(Found::Waiting, None), Plan::Nothing);
    }

    #[test]
    fn the_credential_of_the_person_comes_along() {
        let folder = Folder::new("pessoa");
        let path = folder.0.join("device.json");
        let identity = DeviceIdentity {
            enrollment_token: "deste link".into(),
            credential: "id.segredo".into(),
        };
        identity::save(&path, &identity).unwrap();
        assert_eq!(person_identity(&path, "deste link"), Some(identity));
        assert_eq!(person_identity(&path, "de outro link"), None);
        // Um caminho de rede faria o administrador se apresentar a outro computador.
        let network = Path::new("\\\\127.0.0.1\\c$\\device.json");
        assert_eq!(person_identity(network, "deste link"), None);

        std::fs::write(&path, "{").unwrap();
        assert_eq!(person_identity(&path, "deste link"), None);
        assert_eq!(person_identity(&folder.0.join("nada"), "deste link"), None);
    }

    #[test]
    fn only_the_carried_enrollment_is_erased() {
        let folder = Folder::new("levado");
        let path = folder.0.join("device.json");
        let identity = DeviceIdentity {
            enrollment_token: "deste link".into(),
            credential: "id.segredo".into(),
        };
        identity::save(&path, &identity).unwrap();
        forget_carried(&path, "de outro link");
        assert!(path.exists(), "este cadastro não foi levado a lugar nenhum");
        forget_carried(&path, "deste link");
        assert!(
            !path.exists(),
            "a credencial ficou onde qualquer programa lê"
        );
        forget_carried(&path, "deste link"); // repetir não falha
    }

    #[test]
    fn the_data_folder_is_private() {
        let folder = Folder::new("dados");
        let data = folder.0.join("dados");
        create_private(&data).unwrap();
        create_private(&data).unwrap(); // repetir não falha
        let mut access = PSECURITY_DESCRIPTOR::default();
        // SAFETY: a descrição e o texto são lidos antes de sair.
        let text = unsafe {
            GetNamedSecurityInfoW(
                &HSTRING::from(data.as_os_str()),
                SE_FILE_OBJECT,
                windows::Win32::Security::DACL_SECURITY_INFORMATION,
                None,
                None,
                None,
                None,
                &mut access,
            )
            .ok()
            .unwrap();
            let mut text = windows::core::PWSTR::null();
            ConvertSecurityDescriptorToStringSecurityDescriptorW(
                access,
                SDDL_REVISION_1,
                windows::Win32::Security::DACL_SECURITY_INFORMATION,
                &mut text,
                None,
            )
            .unwrap();
            text.to_string().unwrap()
        };
        assert_eq!(text, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)");
    }

    #[test]
    fn a_second_installer_waits_its_turn() {
        let folder = Folder::new("vez");
        let first = take_turn_within(&folder.0, Duration::ZERO).unwrap();
        assert!(take_turn_within(&folder.0, Duration::from_millis(50)).is_err());
        let releasing = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(300));
            drop(first);
        });
        let waited = Instant::now();
        take_turn_within(&folder.0, Duration::from_secs(10)).unwrap();
        assert!(waited.elapsed() >= Duration::from_millis(250));
        releasing.join().unwrap();
    }
}
