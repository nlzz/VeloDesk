//! O executável de verdade, como o Windows e a ferramenta que assina o abrem.

use std::process::Command;

const AGENT: &str = env!("CARGO_BIN_EXE_velodesk-agent");

#[test]
fn the_signing_tool_reads_the_version() {
    let output = Command::new(AGENT).arg("--version").output().unwrap();
    assert_eq!(
        String::from_utf8_lossy(&output.stdout).trim(),
        env!("CARGO_PKG_VERSION")
    );
    // Aberto com dois cliques, um programa de console pisca uma janela preta.
    let program = std::fs::read(AGENT).unwrap();
    let header = u32::from_le_bytes(program[0x3c..0x40].try_into().unwrap()) as usize;
    let subsystem = u16::from_le_bytes(program[header + 92..header + 94].try_into().unwrap());
    assert_eq!(subsystem, 2, "2 é programa de janela; 3, de console");
}

/// Um programa de Downloads carrega as DLLs que estiverem ao lado dele. Uma plantada ali rodaria com
/// administrador na hora de instalar.
#[test]
fn a_planted_dll_is_not_loaded() {
    extern "system" {
        fn SetErrorMode(mode: u32) -> u32;
    }
    // SAFETY: só evita a caixa de erro do Windows, que o processo aberto herda.
    unsafe { SetErrorMode(0x8003) };
    let folder = std::env::temp_dir().join(format!("velodesk-dll-{}", std::process::id()));
    std::fs::create_dir_all(&folder).unwrap();
    let program = folder.join("velodesk.exe");
    std::fs::copy(AGENT, &program).unwrap();
    // Se o Windows tentar usá-la, o programa nem abre: isto não é uma DLL.
    std::fs::write(folder.join("dwmapi.dll"), "plantada").unwrap();
    let output = Command::new(&program).arg("--version").output().unwrap();
    std::fs::remove_dir_all(&folder).unwrap();
    assert!(output.status.success(), "{}", output.status);
}
