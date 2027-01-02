//! Abre processos na tela em uso: o motor, com a conta do sistema, e a janela, com a da pessoa.

use std::ffi::c_void;
use std::fs::File;
use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
use std::os::windows::process::CommandExt;
use std::process::Command;
use std::time::Duration;
use windows::core::{Owned, Result, PWSTR};
use windows::Win32::Foundation::*;
use windows::Win32::Security::*;
use windows::Win32::System::Environment::{CreateEnvironmentBlock, DestroyEnvironmentBlock};
use windows::Win32::System::JobObjects::*;
use windows::Win32::System::Pipes::CreatePipe;
use windows::Win32::System::RemoteDesktop::WTSQueryUserToken;
use windows::Win32::System::Threading::*;

/// Processo aberto aqui
pub struct Child {
    process: OwnedHandle,
    /// Fechar o grupo, mesmo porque este programa caiu, encerra tudo o que está nele
    _group: Option<OwnedHandle>,
}

impl Child {
    /// Código de saída; `None` enquanto ele está aberto
    pub fn exit_code(&self) -> Option<u32> {
        self.wait(Duration::ZERO).then(|| {
            let mut code = 0;
            // SAFETY: o identificador é deste objeto, e o destino é local.
            let _ = unsafe { GetExitCodeProcess(HANDLE(self.process.as_raw_handle()), &mut code) };
            code
        })
    }

    /// Espera terminar por até `limit` e diz se terminou
    pub fn wait(&self, limit: Duration) -> bool {
        // SAFETY: o identificador é deste objeto.
        let ended = unsafe {
            WaitForSingleObject(
                HANDLE(self.process.as_raw_handle()),
                limit.as_millis() as u32,
            )
        };
        ended == WAIT_OBJECT_0
    }

    pub fn kill(&self) {
        // SAFETY: o identificador é deste objeto. Se já terminou, só devolve erro.
        let _ = unsafe { TerminateProcess(HANDLE(self.process.as_raw_handle()), 1) };
    }
}

/// Linha de comando que abre este mesmo programa
fn own(option: &str) -> std::io::Result<String> {
    Ok(format!(
        "\"{}\" {option}",
        std::env::current_exe()?.display()
    ))
}

/// Abre o motor na sessão pedida, com a conta do sistema. Só o serviço consegue.
pub fn start_engine(session: u32) -> anyhow::Result<Child> {
    // SAFETY: todos os identificadores são criados aqui e soltos por quem os guarda.
    unsafe {
        let (mut mine, mut token) = (Owned::<HANDLE>::default(), Owned::<HANDLE>::default());
        OpenProcessToken(GetCurrentProcess(), TOKEN_ALL_ACCESS, &mut *mine)?;
        DuplicateTokenEx(
            *mine,
            TOKEN_ALL_ACCESS,
            None,
            SecurityImpersonation,
            TokenPrimary,
            &mut *token,
        )?;
        SetTokenInformation(*token, TokenSessionId, (&raw const session).cast(), 4)?;

        // Um grupo por motor: o Windows prende cada grupo à sessão do primeiro processo dele.
        let group = new_group()?;
        let mut child = launch(*token, &own("--engine")?, None, None, |process| {
            AssignProcessToJobObject(HANDLE(group.as_raw_handle()), process)
        })?;
        child._group = Some(group);
        Ok(child)
    }
}

/// Grupo que, ao fechar, encerra tudo o que está nele, menos o que abriu com [`outside`]
fn new_group() -> Result<OwnedHandle> {
    // SAFETY: o grupo é criado aqui, e as regras vivem durante a chamada.
    unsafe {
        let group = CreateJobObjectW(None, None)?;
        let owned = OwnedHandle::from_raw_handle(group.0);
        let mut rules = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
        rules.BasicLimitInformation.LimitFlags =
            JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK;
        SetInformationJobObject(
            group,
            JobObjectExtendedLimitInformation,
            (&raw const rules).cast(),
            size_of_val(&rules) as u32,
        )?;
        Ok(owned)
    }
}

/// Faz `command` abrir fora do grupo do motor, para continuar quando o serviço parar
pub fn outside(command: &mut Command) -> &mut Command {
    command.creation_flags(CREATE_BREAKAWAY_FROM_JOB.0)
}

/// Abre a janela com a conta de quem está na sessão. Devolve, com ela, por onde o motor fala e por
/// onde ouve. `None` se não há ninguém, como na tela de login.
pub fn start_window(session: u32) -> anyhow::Result<Option<(Child, File, File)>> {
    let Some(person) = person(session) else {
        return Ok(None);
    };
    let command = own("--window-installed")?;
    // SAFETY: o ambiente é solto logo depois de usado.
    unsafe {
        let mut environment = std::ptr::null_mut();
        CreateEnvironmentBlock(&mut environment, Some(*person), false)?;
        let opened = launch_piped(*person, &command, Some(environment));
        let _ = DestroyEnvironmentBlock(environment);
        Ok(Some(opened?))
    }
}

/// Há alguém nesta sessão
pub fn someone_in(session: u32) -> bool {
    person(session).is_some()
}

fn person(session: u32) -> Option<Owned<HANDLE>> {
    let mut token = Owned::<HANDLE>::default();
    // SAFETY: destino local. Só a conta do sistema pode perguntar.
    unsafe { WTSQueryUserToken(session, &mut *token) }.ok()?;
    Some(token)
}

/// Abre `command` e devolve por onde escrever na entrada dele e por onde ler a saída
unsafe fn launch_piped(
    token: HANDLE,
    command: &str,
    environment: Option<*const c_void>,
) -> Result<(Child, File, File)> {
    let inheritable = SECURITY_ATTRIBUTES {
        nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
        bInheritHandle: true.into(),
        ..Default::default()
    };
    let (mut input, mut to) = (Owned::<HANDLE>::default(), Owned::<HANDLE>::default());
    let (mut from, mut output) = (Owned::<HANDLE>::default(), Owned::<HANDLE>::default());
    CreatePipe(&mut *input, &mut *to, Some(&inheritable), 0)?;
    CreatePipe(&mut *from, &mut *output, Some(&inheritable), 0)?;
    let child = launch(token, command, Some([*input, *output]), environment, |_| {
        Ok(())
    })?;
    let file = |mut handle: Owned<HANDLE>| {
        let raw = std::mem::take(&mut *handle);
        File::from_raw_handle(raw.0)
    };
    Ok((child, file(to), file(from)))
}

/// Abre `command` na tela normal, com a conta de `token`. Ele só começa a rodar se `prepare` der
/// certo; senão, é encerrado.
unsafe fn launch(
    token: HANDLE,
    command: &str,
    pipes: Option<[HANDLE; 2]>,
    environment: Option<*const c_void>,
    prepare: impl FnOnce(HANDLE) -> Result<()>,
) -> Result<Child> {
    let mut command: Vec<u16> = command.encode_utf16().chain([0]).collect();
    let mut desktop: Vec<u16> = "winsta0\\default\0".encode_utf16().collect();
    let mut start = STARTUPINFOEXW::default();
    start.StartupInfo.cb = size_of::<STARTUPINFOEXW>() as u32;
    start.StartupInfo.lpDesktop = PWSTR(desktop.as_mut_ptr());
    let flags = CREATE_SUSPENDED
        | CREATE_UNICODE_ENVIRONMENT
        | CREATE_NO_WINDOW
        | EXTENDED_STARTUPINFO_PRESENT;
    // Só os canais passam ao processo novo: o motor tem outros identificadores abertos.
    let (mut list, mut size) = (Vec::<usize>::new(), 0);
    if let Some(pipes) = &pipes {
        start.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
        (start.StartupInfo.hStdInput, start.StartupInfo.hStdOutput) = (pipes[0], pipes[1]);
        let _ = InitializeProcThreadAttributeList(None, 1, None, &mut size);
        list.resize(size.div_ceil(size_of::<usize>()), 0);
        start.lpAttributeList = LPPROC_THREAD_ATTRIBUTE_LIST(list.as_mut_ptr().cast());
        InitializeProcThreadAttributeList(Some(start.lpAttributeList), 1, None, &mut size)?;
        UpdateProcThreadAttribute(
            start.lpAttributeList,
            0,
            PROC_THREAD_ATTRIBUTE_HANDLE_LIST as usize,
            Some(pipes.as_ptr().cast()),
            size_of_val(pipes),
            None,
            None,
        )?;
    }
    let mut opened = PROCESS_INFORMATION::default();
    let created = CreateProcessAsUserW(
        Some(token),
        None,
        Some(PWSTR(command.as_mut_ptr())),
        None,
        None,
        pipes.is_some(),
        flags,
        environment,
        None,
        &start.StartupInfo,
        &mut opened,
    );
    if pipes.is_some() {
        DeleteProcThreadAttributeList(start.lpAttributeList);
    }
    created?;
    let thread = Owned::new(opened.hThread);
    let child = Child {
        process: OwnedHandle::from_raw_handle(opened.hProcess.0),
        _group: None,
    };
    if let Err(e) = prepare(opened.hProcess) {
        child.kill();
        return Err(e);
    }
    ResumeThread(*thread);
    Ok(child)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read, Write};
    use std::process::Stdio;
    use std::sync::mpsc;

    /// Faz o papel da janela instalada: dentro do grupo do motor, abre a retirada
    #[test]
    #[ignore = "aberto por the_removal_outlives_the_engine, num processo à parte"]
    fn inside_the_group() {
        std::io::stdin().read_line(&mut String::new()).unwrap();
        let mut removal = Command::new("C:\\Windows\\System32\\PING.EXE");
        removal
            .args(["-n", "20", "127.0.0.1"])
            .stdout(Stdio::null());
        println!("\naberto {}", outside(&mut removal).spawn().unwrap().id());
        std::thread::sleep(Duration::from_secs(20));
    }

    #[test]
    fn the_removal_outlives_the_engine() {
        let mut engine = Command::new(std::env::current_exe().unwrap())
            .args(["--ignored", "--exact", "--nocapture"])
            .arg("service::process::tests::inside_the_group")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .unwrap();
        let group = new_group().unwrap();
        // SAFETY: os dois identificadores são deste teste.
        unsafe {
            let engine = HANDLE(engine.as_raw_handle());
            AssignProcessToJobObject(HANDLE(group.as_raw_handle()), engine).unwrap();
        }
        engine.stdin.take().unwrap().write_all(b"\n").unwrap();
        let said = BufReader::new(engine.stdout.take().unwrap()).lines();
        let removal = said.map_while(std::result::Result::ok);
        let removal = removal
            .filter_map(|line| line.strip_prefix("aberto ")?.parse().ok())
            .next()
            .expect("a retirada não abriu");
        // SAFETY: o processo foi aberto por este teste e é encerrado por ele.
        unsafe {
            let access = PROCESS_SYNCHRONIZE | PROCESS_TERMINATE;
            let removal = Owned::new(OpenProcess(access, false, removal).unwrap());
            drop(group); // o serviço parou
            engine.wait().unwrap();
            let alive = WaitForSingleObject(*removal, 500) == WAIT_TIMEOUT;
            let _ = TerminateProcess(*removal, 1);
            assert!(alive, "parar o serviço encerrou a retirada no meio");
        }
    }

    #[test]
    fn a_window_gets_its_two_pipes_and_nothing_else() {
        // SAFETY: identificadores criados aqui.
        let (child, mut to, mut from, mut extra) = unsafe {
            let mut mine = Owned::<HANDLE>::default();
            let access = TOKEN_QUERY | TOKEN_DUPLICATE | TOKEN_ASSIGN_PRIMARY;
            OpenProcessToken(GetCurrentProcess(), access, &mut *mine).unwrap();
            // Um identificador do motor que qualquer processo aberto poderia herdar.
            let inheritable = SECURITY_ATTRIBUTES {
                nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
                bInheritHandle: true.into(),
                ..Default::default()
            };
            let (mut read, mut write) = (Owned::<HANDLE>::default(), Owned::<HANDLE>::default());
            CreatePipe(&mut *read, &mut *write, Some(&inheritable), 0).unwrap();
            let echo = "C:\\Windows\\System32\\findstr.exe \"^\"";
            let (child, to, from) = launch_piped(*mine, echo, None).unwrap();
            let extra = File::from_raw_handle(std::mem::take(&mut *read).0);
            (child, to, from, extra)
        };
        assert_eq!(child.exit_code(), None);

        // Nossa ponta de escrita já fechou: se o processo não a herdou, a leitura termina na hora.
        let (ended, waiting) = mpsc::channel();
        std::thread::spawn(move || {
            let _ = extra.read(&mut [0; 1]);
            let _ = ended.send(());
        });
        let leaked = waiting.recv_timeout(Duration::from_secs(2)).is_err();

        to.write_all(b"ol\xc3\xa1\r\n").unwrap();
        drop(to);
        let mut echoed = Vec::new();
        from.read_to_end(&mut echoed).unwrap();
        assert!(child.wait(Duration::from_secs(5)));
        assert_eq!(echoed, b"ol\xc3\xa1\r\n");
        assert_eq!(child.exit_code(), Some(0));
        assert!(
            !leaked,
            "o processo herdou um identificador que não era dele"
        );
    }
}
