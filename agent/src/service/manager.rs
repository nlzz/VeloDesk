//! O serviço no Windows: criar, apontar para outra versão, iniciar, parar e apagar.

use anyhow::bail;
use std::path::Path;
use std::time::{Duration, Instant};
use windows::core::Owned;
use windows::Win32::Foundation::{
    ERROR_SERVICE_ALREADY_RUNNING, ERROR_SERVICE_DOES_NOT_EXIST, WIN32_ERROR,
};
use windows::Win32::System::Services::{
    QueryServiceStatusEx, SC_HANDLE, SC_STATUS_PROCESS_INFO, SERVICE_STATUS_PROCESS,
};
use windows::Win32::System::Threading::{OpenProcess, TerminateProcess, PROCESS_TERMINATE};
use windows_service::service::{Service as Handle, *};
use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};
use windows_service::Error;

pub const SERVICE_NAME: &str = "VeloDeskAgent";
/// Quanto esperar o serviço iniciar ou parar
const PATIENCE: Duration = Duration::from_secs(10);
/// Se o serviço cair, o Windows o abre de novo depois disto
const RESTART_AFTER: Duration = Duration::from_secs(5);

/// O VeloDesk está instalado neste computador. Qualquer conta pode perguntar.
pub fn installed() -> bool {
    matches!(open(ServiceAccess::QUERY_STATUS), Ok(Some(_)))
}

fn open(access: ServiceAccess) -> anyhow::Result<Option<Handle>> {
    let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)?;
    match manager.open_service(SERVICE_NAME, access) {
        Ok(service) => Ok(Some(service)),
        Err(Error::Winapi(e)) if is(&e, ERROR_SERVICE_DOES_NOT_EXIST) => Ok(None),
        Err(e) => Err(e.into()),
    }
}

fn is(error: &std::io::Error, code: WIN32_ERROR) -> bool {
    error.raw_os_error() == Some(code.0 as i32)
}

fn info(exe: &Path) -> ServiceInfo {
    ServiceInfo {
        name: SERVICE_NAME.into(),
        display_name: "VeloDesk".into(),
        service_type: ServiceType::OWN_PROCESS,
        start_type: ServiceStartType::AutoStart,
        error_control: ServiceErrorControl::Normal,
        executable_path: exe.into(),
        launch_arguments: vec!["--service".into()],
        dependencies: vec![],
        account_name: None, // conta do sistema
        account_password: None,
    }
}

/// O serviço instalado, aberto por um administrador
pub struct Service(Handle);

impl Service {
    /// `None` se não está instalado
    pub fn open() -> anyhow::Result<Option<Self>> {
        Ok(open(ServiceAccess::ALL_ACCESS)?.map(Self))
    }

    /// Cria o serviço, parado, para abrir com o Windows
    pub fn create(exe: &Path) -> anyhow::Result<Self> {
        let access = ServiceManagerAccess::CONNECT | ServiceManagerAccess::CREATE_SERVICE;
        let manager = ServiceManager::local_computer(None::<&str>, access)?;
        let service = manager.create_service(&info(exe), ServiceAccess::ALL_ACCESS)?;
        service.set_description("Suporte remoto com a permissão de quem usa o computador.")?;
        let restart = ServiceAction {
            action_type: ServiceActionType::Restart,
            delay: RESTART_AFTER,
        };
        service.update_failure_actions(ServiceFailureActions {
            reset_period: ServiceFailureResetPeriod::After(Duration::from_secs(3600)),
            reboot_msg: None,
            command: None,
            actions: Some(vec![restart; 3]),
        })?;
        Ok(Self(service))
    }

    /// Passa a abrir `exe`; vale a partir do próximo início
    pub fn point_at(&self, exe: &Path) -> anyhow::Result<()> {
        Ok(self.0.change_config(&info(exe))?)
    }

    /// Inicia e só volta com o serviço em execução
    pub fn start(&self) -> anyhow::Result<()> {
        match self.0.start::<&str>(&[]) {
            Err(Error::Winapi(e)) if is(&e, ERROR_SERVICE_ALREADY_RUNNING) => {}
            started => started?,
        }
        if !self.reaches(ServiceState::Running)? {
            bail!("o serviço não ficou em execução");
        }
        Ok(())
    }

    /// Para e só volta com o serviço parado. Se ele não obedecer, encerra o processo dele.
    pub fn stop(&self) -> anyhow::Result<()> {
        if let Err(e) = self.0.stop() {
            log::info!("[Serviço] Pedido de parada: {e}");
        }
        if self.reaches(ServiceState::Stopped)? {
            return Ok(());
        }
        let id = process_id(&self.0)?;
        if id != 0 {
            log::warn!("[Serviço] Não parou a tempo; encerrando o processo dele");
            // SAFETY: o número acabou de vir do Windows, com o processo do serviço ainda aberto.
            unsafe {
                let process = Owned::new(OpenProcess(PROCESS_TERMINATE, false, id)?);
                TerminateProcess(*process, 1)?;
            }
        }
        if !self.reaches(ServiceState::Stopped)? {
            bail!("o serviço não parou");
        }
        Ok(())
    }

    /// Ele some quando parar e quando ninguém mais o tiver aberto
    pub fn delete(&self) -> anyhow::Result<()> {
        Ok(self.0.delete()?)
    }

    fn reaches(&self, state: ServiceState) -> anyhow::Result<bool> {
        let start = Instant::now();
        loop {
            let now = self.0.query_status()?.current_state;
            if now == state {
                return Ok(true);
            }
            // Parado logo depois de iniciar: ele caiu, e esperar não adianta.
            let fell = state == ServiceState::Running && now == ServiceState::Stopped;
            if fell || start.elapsed() > PATIENCE {
                return Ok(false);
            }
            std::thread::sleep(Duration::from_millis(200));
        }
    }
}

/// Número do processo do serviço, ou zero. A biblioteca só o informa em execução, e quem precisa ser
/// encerrado é justamente o que travou ao iniciar ou ao parar.
fn process_id(service: &Handle) -> anyhow::Result<u32> {
    let mut status = SERVICE_STATUS_PROCESS::default();
    // SAFETY: a fatia cobre só a estrutura local e vive durante a chamada.
    unsafe {
        let bytes = std::slice::from_raw_parts_mut(
            (&raw mut status).cast(),
            size_of::<SERVICE_STATUS_PROCESS>(),
        );
        let handle = SC_HANDLE(service.raw_handle());
        QueryServiceStatusEx(handle, SC_STATUS_PROCESS_INFO, Some(bytes), &mut 0)?;
    }
    Ok(status.dwProcessId)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_process_of_a_service_is_known() {
        // O registro de eventos está sempre em execução, e qualquer conta pode perguntar.
        let manager =
            ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT).unwrap();
        let events = manager
            .open_service("EventLog", ServiceAccess::QUERY_STATUS)
            .unwrap();
        let known = events.query_status().unwrap().process_id;
        assert_eq!(Some(process_id(&events).unwrap()), known);
    }
}
