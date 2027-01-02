//! Versões novas: conferir a oferta e baixar. O servidor só oferece; quem decide é este programa,
//! porque o servidor pode ter sido invadido.

use crate::identity::{self, Authentication};
use crate::install::{self, exe_name};
use crate::privacy::ConsentGate;
use crate::service::manager::Service;
use crate::signaling::client::open;
use futures_util::StreamExt;
use ring::signature::{UnparsedPublicKey, ED25519};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs::File;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
use tokio::task::JoinHandle;
use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
use tokio_tungstenite::tungstenite::Message;

/// Chave pública de quem publica, em hexadecimal, embutida na compilação (`VELODESK_UPDATE_KEY`). Sem
/// ela, nenhuma oferta é aceita.
const UPDATE_KEY: &str = match option_env!("VELODESK_UPDATE_KEY") {
    Some(key) => key,
    None => "",
};
const MAX_SIZE: u64 = 100_000_000;
/// Tempo sem receber nada até desistir
const SILENCE: Duration = Duration::from_secs(60);
/// Arquivo trocado, ou versão que não funcionou aqui
const BAD: Duration = Duration::from_secs(6 * 3600);
/// Conexão cortada no meio
const CUT: Duration = Duration::from_secs(15 * 60);
const REFUSED: &str = "recusada";
const PARTIAL: &str = "parte";
/// Recado do motor ao serviço: troque para esta versão
const SWAP: &str = "troca";
/// Última versão que o servidor registrou
const CONNECTED: &str = "conectou";
/// Dois minutos, de meio em meio segundo, para a versão nova se conectar
const CONNECT_PAUSES: u32 = 240;
/// Tentativas de trazer a antiga de volta, a cada cinco segundos
const TRIES: u32 = 60;
/// Intervalo para ver se a pessoa já não está usando
const ASK_AGAIN: Duration = Duration::from_secs(15);

/// O que o servidor oferece
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Offer {
    pub version: String,
    pub sha256: String,
    pub signature: String,
}

/// Uma versão que não deu certo aqui, para o servidor não a empurrar a cada 15 segundos
#[derive(Debug, PartialEq, Serialize, Deserialize)]
struct Refusal {
    version: String,
    /// Vazio se o arquivo sumiu antes de ser lido: vale para qualquer um com este número
    sha256: String,
    /// Segundos desde 1970
    until: u64,
}

fn seconds(now: SystemTime) -> u64 {
    now.duration_since(UNIX_EPOCH).unwrap_or_default().as_secs()
}

/// Aceita só `N.N.N`, escrito de um jeito só: o texto vira nome de arquivo
pub fn parse(version: &str) -> Option<[u32; 3]> {
    let mut parts = version.split('.').map(|part| part.parse().ok());
    let parsed = [parts.next()??, parts.next()??, parts.next()??];
    (parsed.map(|n: u32| n.to_string()).join(".") == version).then_some(parsed)
}

fn bytes<const N: usize>(hex: &str) -> Option<[u8; N]> {
    let mut bytes = [0; N];
    if hex.len() != 2 * N || !hex.is_ascii() {
        return None;
    }
    for (i, byte) in bytes.iter_mut().enumerate() {
        *byte = u8::from_str_radix(&hex[2 * i..2 * i + 2], 16).ok()?;
    }
    Some(bytes)
}

/// Só uma versão maior, assinada por quem tem a chave, e que não esteja de castigo
fn acceptable(
    key: &str,
    offer: &Offer,
    current: &str,
    refused: Option<&Refusal>,
    now: SystemTime,
) -> bool {
    let (Some(new), Some(current)) = (parse(&offer.version), parse(current)) else {
        return false;
    };
    let rests = refused.is_some_and(|refused| {
        // Mais que o maior castigo à frente: o relógio estava errado quando ela foi gravada.
        let left = refused.until.saturating_sub(seconds(now));
        (1..=BAD.as_secs()).contains(&left)
            && refused.version == offer.version
            && (refused.sha256.is_empty() || refused.sha256 == offer.sha256)
    });
    new > current && !rests && signed(key, offer)
}

fn signed(key: &str, offer: &Offer) -> bool {
    let (Some(key), Some(signature)) = (bytes::<32>(key), bytes::<64>(&offer.signature)) else {
        return false;
    };
    let text = format!("velodesk-agent\n{}\n{}", offer.version, offer.sha256);
    UnparsedPublicKey::new(&ED25519, key)
        .verify(text.as_bytes(), &signature)
        .is_ok()
}

enum Problem {
    Bad(&'static str),
    Cut(String),
}

fn cut(error: impl std::fmt::Display) -> Problem {
    Problem::Cut(error.to_string())
}

/// Recebe as ofertas do servidor; só existe no programa instalado
pub struct Updater {
    key: String,
    folder: PathBuf,
    data: PathBuf,
    gate: Arc<ConsentGate>,
    limit: u64,
    running: Option<JoinHandle<()>>,
}

impl Updater {
    /// `folder` é a pasta da instalação e `data`, a dos recados, dentro dela
    pub fn new(folder: PathBuf, data: PathBuf, gate: Arc<ConsentGate>) -> Self {
        // Sobras de um download que a queda do programa interrompeu.
        for file in std::fs::read_dir(&folder).into_iter().flatten().flatten() {
            if file.path().extension().is_some_and(|end| end == PARTIAL) {
                let _ = std::fs::remove_file(file.path());
            }
        }
        Self {
            key: UPDATE_KEY.into(),
            folder,
            data,
            gate,
            limit: MAX_SIZE,
            running: None,
        }
    }

    /// O servidor registrou esta versão: para quem está trocando, ela funciona
    pub fn registered(&self) {
        let version = env!("CARGO_PKG_VERSION");
        if let Err(e) = identity::write_safely(&self.data.join(CONNECTED), version.as_bytes()) {
            log::error!("[Versão] O registro não foi anotado: {e}");
        }
    }

    /// Baixa em segundo plano, uma versão por vez, e pede a troca quando a pessoa não estiver
    /// usando. O servidor repete a oferta a cada 15 segundos.
    pub fn offered(&mut self, offer: Offer, url: &str, auth: &Authentication) {
        let running = self.running.as_ref();
        // Com a troca já pedida, outro pedido seria lido pela versão seguinte.
        if running.is_some_and(|task| !task.is_finished()) || self.gate.updating(Instant::now()) {
            return;
        }
        let refused = std::fs::read(self.data.join(REFUSED)).ok();
        let refused = refused.and_then(|raw| serde_json::from_slice(&raw).ok());
        let (current, now) = (env!("CARGO_PKG_VERSION"), SystemTime::now());
        if !acceptable(&self.key, &offer, current, refused.as_ref(), now) {
            log::debug!("[Versão] Oferta ignorada: {}", offer.version);
            return;
        }
        log::info!("[Versão] Baixando a {}", offer.version);
        let (url, auth) = (format!("{url}/agent-update"), auth.clone());
        let (folder, data, limit) = (self.folder.clone(), self.data.clone(), self.limit);
        let gate = Arc::clone(&self.gate);
        self.running = Some(tokio::spawn(async move {
            let (time, problem) = match download(&offer, &url, &auth, &folder, limit).await {
                Ok(_) => {
                    log::info!("[Versão] {} pronta; esperando a vez", offer.version);
                    while !gate.begin_update(Instant::now()) {
                        tokio::time::sleep(ASK_AGAIN).await;
                    }
                    let version = offer.version.as_bytes();
                    if let Err(e) = identity::write_safely(&data.join(SWAP), version) {
                        log::error!("[Versão] A troca não foi pedida: {e}");
                    }
                    return;
                }
                Err(Problem::Bad(problem)) => (BAD, problem.to_string()),
                Err(Problem::Cut(problem)) => (CUT, problem),
            };
            log::warn!(
                "[Versão] {} recusada por {time:?}: {problem}",
                offer.version
            );
            refuse(&data, &offer.version, &offer.sha256, time);
        }));
    }
}

/// Não aceita de novo esta versão durante `time`
fn refuse(data: &Path, version: &str, sha256: &str, time: Duration) {
    let refusal = Refusal {
        version: version.into(),
        sha256: sha256.into(),
        until: seconds(SystemTime::now() + time),
    };
    let text = serde_json::to_vec(&refusal).expect("só textos e números");
    if let Err(e) = identity::write_safely(&data.join(REFUSED), &text) {
        log::error!("[Versão] A recusa não foi gravada: {e}");
    }
}

/// Deixa na pasta da instalação o executável da versão oferecida, já conferido
async fn download(
    offer: &Offer,
    url: &str,
    auth: &Authentication,
    folder: &Path,
    limit: u64,
) -> Result<PathBuf, Problem> {
    let ready = folder.join(exe_name(&offer.version));
    let matches = |program| format!("{:x}", Sha256::digest(program)) == offer.sha256;
    if std::fs::read(&ready).is_ok_and(matches) {
        return Ok(ready); // baixada antes de o programa reabrir
    }
    let partial = ready.with_extension(format!("exe.{PARTIAL}"));
    let received = receive(offer, url, auth, &partial, limit).await;
    let saved = received.and_then(|()| std::fs::rename(&partial, &ready).map_err(cut));
    if saved.is_err() {
        let _ = std::fs::remove_file(&partial);
    }
    saved.map(|()| ready)
}

async fn receive(
    offer: &Offer,
    url: &str,
    auth: &Authentication,
    partial: &Path,
    limit: u64,
) -> Result<(), Problem> {
    let mut server = open(url, auth).await.map_err(cut)?;
    let mut file = File::create(partial).map_err(cut)?;
    let (mut hash, mut size) = (Sha256::new(), 0);
    loop {
        let message = tokio::time::timeout(SILENCE, server.next()).await;
        match message.map_err(cut)? {
            Some(Ok(Message::Binary(block))) => {
                size += block.len() as u64;
                if size > limit {
                    return Err(Problem::Bad("arquivo grande demais"));
                }
                hash.update(&block);
                file.write_all(&block).map_err(cut)?;
            }
            Some(Ok(Message::Close(Some(end)))) if end.code == CloseCode::Normal => break,
            Some(Ok(Message::Close(_))) | None => return Err(cut("conexão cortada")),
            Some(Ok(_)) => {}
            Some(Err(e)) => return Err(cut(e)),
        }
    }
    if format!("{:x}", hash.finalize()) != offer.sha256 {
        return Err(Problem::Bad("o arquivo não é o que foi assinado"));
    }
    file.sync_all().map_err(cut)
}

/// O pedido de troca deixado pelo motor, uma vez só
pub fn requested(data: &Path) -> Option<String> {
    let path = data.join(SWAP);
    let version = std::fs::read_to_string(&path).ok()?;
    std::fs::remove_file(&path).ok()?;
    parse(&version).map(|_| version)
}

/// O que a troca faz no computador; nos testes, uma máquina de mentira
trait Machine {
    /// A versão está no disco
    fn has(&mut self, version: &str) -> bool;
    fn stop(&mut self) -> anyhow::Result<()>;
    /// O próximo início abre esta versão
    fn point_at(&mut self, version: &str) -> anyhow::Result<()>;
    /// Atalho, firewall e Aplicativos passam a mostrar esta versão
    fn align(&mut self, version: &str) -> anyhow::Result<()>;
    fn start(&mut self) -> anyhow::Result<()>;
    /// Versão que o servidor registrou desde o último início
    fn connected(&mut self) -> Option<String>;
    fn refuse(&mut self, version: &str);
    /// Meio segundo
    fn pause(&mut self);
}

#[derive(Debug, PartialEq)]
enum Outcome {
    Updated,
    /// A nova não funcionou e a antiga voltou
    Back,
    /// Nem começou
    Kept,
    /// A antiga não voltou a tempo; o Windows a abre quando o computador ligar
    Stuck,
}

fn swap(machine: &mut dyn Machine, old: &str, new: &str) -> Outcome {
    if parse(new) <= parse(old) {
        return Outcome::Kept; // pedido repetido: voltar para si mesma não é voltar
    }
    if !machine.has(new) {
        machine.refuse(new);
        return Outcome::Kept;
    }
    match advance(machine, new) {
        Ok(()) => return Outcome::Updated,
        Err(e) => log::error!("[Versão] A {new} não funcionou: {e:#}"),
    }
    machine.refuse(new); // antes de a antiga abrir, ou ela aceitaria a mesma oferta
    for _ in 0..TRIES {
        match go_back(machine, old) {
            Ok(()) => return Outcome::Back,
            Err(e) => log::error!("[Versão] A {old} ainda não voltou: {e:#}"),
        }
        for _ in 0..10 {
            machine.pause();
        }
    }
    Outcome::Stuck
}

fn advance(machine: &mut dyn Machine, new: &str) -> anyhow::Result<()> {
    machine.stop()?;
    machine.point_at(new)?;
    machine.align(new)?;
    machine.start()?;
    for _ in 0..CONNECT_PAUSES {
        if machine.connected().as_deref() == Some(new) {
            return Ok(());
        }
        machine.pause();
    }
    anyhow::bail!("não se conectou a tempo")
}

fn go_back(machine: &mut dyn Machine, old: &str) -> anyhow::Result<()> {
    // Apontar antes de parar: se o Windows reabrir o serviço sozinho, já reabre o antigo.
    machine.point_at(old)?;
    machine.stop()?;
    if let Err(e) = machine.align(old) {
        log::warn!("[Versão] O atalho ou o firewall ficou na versão nova: {e:#}");
    }
    machine.start()
}

struct Windows {
    service: Service,
    folder: PathBuf,
    data: PathBuf,
}

impl Machine for Windows {
    fn has(&mut self, version: &str) -> bool {
        self.folder.join(exe_name(version)).is_file()
    }

    fn stop(&mut self) -> anyhow::Result<()> {
        self.service.stop()
    }

    fn point_at(&mut self, version: &str) -> anyhow::Result<()> {
        self.service.point_at(&self.folder.join(exe_name(version)))
    }

    fn align(&mut self, version: &str) -> anyhow::Result<()> {
        install::align(version)
    }

    fn start(&mut self) -> anyhow::Result<()> {
        // O que a versão anterior deixou não vale para a que vai abrir.
        for message in [CONNECTED, SWAP] {
            let _ = std::fs::remove_file(self.data.join(message));
        }
        self.service.start()
    }

    fn connected(&mut self) -> Option<String> {
        std::fs::read_to_string(self.data.join(CONNECTED)).ok()
    }

    fn refuse(&mut self, version: &str) {
        // O antivírus pode ter levado o arquivo, e é justamente aí que insistir não adianta.
        let program = std::fs::read(self.folder.join(exe_name(version)));
        let sha256 = program.map(|program| format!("{:x}", Sha256::digest(program)));
        refuse(&self.data, version, &sha256.unwrap_or_default(), BAD);
    }

    fn pause(&mut self) {
        std::thread::sleep(Duration::from_millis(500));
    }
}

/// `--swap`: roda do executável antigo, com a conta do sistema
pub fn run_swap(new: &str) -> anyhow::Result<()> {
    anyhow::ensure!(parse(new).is_some(), "versão mal escrita");
    let (folder, data) = (install::folder()?, install::data()?);
    let _turn = install::take_turn(&data)?;
    let Some(service) = Service::open()? else {
        return Ok(()); // retirado enquanto esperava a vez
    };
    let old = env!("CARGO_PKG_VERSION");
    let mut machine = Windows {
        service,
        folder,
        data,
    };
    let outcome = swap(&mut machine, old, new);
    log::info!("[Versão] Troca da {old} para a {new}: {outcome:?}");
    if outcome == Outcome::Updated {
        forget_others(&machine.folder, [old, new]);
    }
    Ok(())
}

/// Apaga as versões anteriores a estas duas; a antiga fica até a próxima troca
fn forget_others(folder: &Path, keep: [&str; 2]) {
    let keep = keep.map(exe_name);
    for file in std::fs::read_dir(folder).into_iter().flatten().flatten() {
        let name = file.file_name().to_string_lossy().into_owned();
        if name.ends_with(".exe") && !keep.contains(&name) {
            let _ = std::fs::remove_file(file.path());
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::install::tests::Folder;
    use futures_util::SinkExt;
    use ring::signature::{Ed25519KeyPair, KeyPair};
    use tokio::net::TcpListener;
    use tokio_tungstenite::tungstenite::protocol::CloseFrame;

    /// Chave de teste e par assinado por ela com `server/cmd/assinar-agente`
    const GO_KEY: &str = "3c45a0c372ab92e0d20e7bcf41438e48a655776e0080faccadcac5cbe1223660";

    fn from_go() -> Offer {
        Offer {
            version: "1.1.0".into(),
            sha256: "ce8ddc1a5cf60288778351157a5a47b4e43fa8c7a69ee56866c118cd22da4b3b".into(),
            signature: "c8ee1372b3432b3166ffe9041dfda8e13c8570d62e8703ff49ecd13e787385\
                61b0897227496bf65f7569d8f6ece71d9b7dbeb3973d35544946e7265ed276d401"
                .into(),
        }
    }

    fn hex(bytes: &[u8]) -> String {
        bytes.iter().map(|b| format!("{b:02x}")).collect()
    }

    fn signer(seed: u8) -> Ed25519KeyPair {
        Ed25519KeyPair::from_seed_unchecked(&[seed; 32]).unwrap()
    }

    fn public(signer: &Ed25519KeyPair) -> String {
        hex(signer.public_key().as_ref())
    }

    fn signed(signer: &Ed25519KeyPair, version: &str, program: &[u8]) -> Offer {
        let sha256 = hex(&Sha256::digest(program));
        let text = format!("velodesk-agent\n{version}\n{sha256}");
        Offer {
            version: version.into(),
            sha256,
            signature: hex(signer.sign(text.as_bytes()).as_ref()),
        }
    }

    #[test]
    fn only_a_newer_signed_version_is_accepted() {
        let now = SystemTime::now();
        let go = from_go();
        assert!(acceptable(GO_KEY, &go, "1.0.9", None, now));
        assert!(!acceptable(GO_KEY, &go, "1.1.0", None, now), "igual");
        assert!(!acceptable(GO_KEY, &go, "1.2.0", None, now), "anterior");
        assert!(!acceptable(GO_KEY, &go, "1.10.0", None, now), "anterior");
        assert!(!acceptable("", &go, "1.0.9", None, now), "sem chave");

        let (ours, other) = (signer(1), signer(2));
        let key = public(&ours);
        let offer = signed(&ours, "1.1.1", b"programa");
        assert!(acceptable(&key, &offer, "1.1.0", None, now));
        let other = signed(&other, "1.1.1", b"programa");
        assert!(!acceptable(&key, &other, "1.1.0", None, now), "outra chave");
        let mut renamed = offer.clone();
        renamed.version = "1.1.2".into();
        assert!(!acceptable(&key, &renamed, "1.1.0", None, now));
        for strange in [
            "1.2",
            "1.1.1/../x",
            "1.1.1.1",
            "+1.2.0",
            "01.2.0",
            "1.2.0 ",
            "",
        ] {
            let strange = signed(&ours, strange, b"programa");
            assert!(
                !acceptable(&key, &strange, "1.1.0", None, now),
                "{strange:?}"
            );
        }
    }

    #[test]
    fn a_refused_version_rests_for_six_hours() {
        let (now, signer) = (SystemTime::now(), signer(1));
        let offer = signed(&signer, "1.1.1", b"programa");
        let accepted = |offer: &Offer, until: u64| {
            let refusal = Refusal {
                version: "1.1.1".into(),
                sha256: hex(&Sha256::digest(b"programa")),
                until,
            };
            acceptable(&public(&signer), offer, "1.1.0", Some(&refusal), now)
        };
        let hour = 3600;
        assert!(!accepted(&offer, seconds(now) + hour), "há 5 horas");
        assert!(accepted(&offer, seconds(now) - hour), "há 7 horas");
        // O relógio estava errado quando a recusa foi gravada.
        assert!(accepted(&offer, seconds(now) + 7 * hour));
        // O antivírus levou o arquivo, e não se sabe qual era.
        let gone = Refusal {
            version: "1.1.1".into(),
            sha256: String::new(),
            until: seconds(now) + hour,
        };
        let key = public(&signer);
        assert!(!acceptable(&key, &offer, "1.1.0", Some(&gone), now));
        let next = self::signed(&signer, "1.1.2", b"programa");
        assert!(acceptable(&key, &next, "1.1.0", Some(&gone), now));
        // Corrigida e publicada de novo com o mesmo número.
        let fixed = signed(&signer, "1.1.1", b"corrigido");
        assert!(accepted(&fixed, seconds(now) + hour));
    }

    /// O servidor entrega estes blocos, e fecha direito ou corta a conexão
    async fn deliver(listener: &TcpListener, blocks: &[&[u8]], whole: bool) {
        let (stream, _) = listener.accept().await.unwrap();
        let mut ws = tokio_tungstenite::accept_async(stream).await.unwrap();
        for block in blocks {
            ws.send(Message::Binary(block.to_vec().into()))
                .await
                .unwrap();
        }
        if whole {
            let normal = CloseFrame {
                code: CloseCode::Normal,
                reason: "".into(),
            };
            let _ = ws.close(Some(normal)).await;
            while let Some(Ok(_)) = ws.next().await {}
        }
    }

    struct Computer {
        folder: Folder,
        updater: Updater,
        listener: TcpListener,
        url: String,
    }

    impl Computer {
        async fn new(name: &str) -> Self {
            let folder = Folder::new(name);
            let data = folder.0.join("dados");
            std::fs::create_dir_all(&data).unwrap();
            let old = folder.0.join("velodesk-9.9.0.exe.parte");
            std::fs::write(&old, "sobra").unwrap();
            let mut updater = Updater::new(folder.0.clone(), data, Arc::default());
            assert!(!old.exists(), "a sobra de um download cortado ficou");
            (updater.key, updater.limit) = (public(&signer(1)), 20);
            let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
            let url = format!("ws://{}/ws", listener.local_addr().unwrap());
            Self {
                folder,
                updater,
                listener,
                url,
            }
        }

        fn offer(&mut self, offer: &Offer) {
            let auth = Authentication::Credential("id.segredo".into());
            self.updater.offered(offer.clone(), &self.url, &auth);
        }

        async fn finished(&mut self) {
            if let Some(task) = self.updater.running.take() {
                task.await.unwrap();
            }
        }

        fn files(&self) -> Vec<String> {
            let names = std::fs::read_dir(&self.folder.0).unwrap();
            names
                .map(|file| file.unwrap().file_name().into_string().unwrap())
                .filter(|name| name != "dados")
                .collect()
        }

        async fn asks_again(&self) -> bool {
            let again = self.listener.accept();
            tokio::time::timeout(Duration::from_millis(300), again)
                .await
                .is_ok()
        }
    }

    #[tokio::test]
    async fn a_good_download_is_kept_and_not_repeated() {
        let mut computer = Computer::new("baixa").await;
        let offer = signed(&signer(1), "9.9.1", b"programa novo");
        computer.offer(&offer);
        deliver(&computer.listener, &[b"programa", b" novo"], true).await;
        computer.finished().await;
        assert_eq!(computer.files(), ["velodesk-9.9.1.exe"]);
        let saved = std::fs::read(computer.folder.0.join("velodesk-9.9.1.exe")).unwrap();
        assert_eq!(saved, b"programa novo");
        let data = computer.folder.0.join("dados");
        assert_eq!(requested(&data).as_deref(), Some("9.9.1"));
        assert_eq!(requested(&data), None, "o pedido vale uma vez");
        std::fs::write(data.join(SWAP), "..\\x").unwrap();
        assert_eq!(requested(&data), None);

        // O servidor repete a oferta enquanto a troca não acontece.
        computer.offer(&offer);
        assert!(!computer.asks_again().await, "baixou de novo");
        computer.finished().await;
        assert_eq!(requested(&data), None, "a troca foi pedida duas vezes");
    }

    #[tokio::test]
    async fn a_bad_download_leaves_nothing_and_rests() {
        let long = [b'x'; 21];
        let cases = [
            ("trocado", &b"programa"[..], &b"progrbma"[..], true, BAD),
            ("cortado", b"programa", b"prog", false, CUT),
            ("grande", &long, &long, true, BAD),
        ];
        for (name, program, sent, whole, rest) in cases {
            let mut computer = Computer::new(name).await;
            let offer = signed(&signer(1), "9.9.1", program);
            computer.offer(&offer);
            let blocks = [sent];
            let delivering = deliver(&computer.listener, &blocks, whole);
            tokio::time::timeout(Duration::from_secs(5), delivering)
                .await
                .expect("não pediu o arquivo");
            computer.finished().await;
            assert!(
                computer.files().is_empty(),
                "{name}: {:?}",
                computer.files()
            );

            let raw = std::fs::read(computer.folder.0.join("dados").join(REFUSED)).unwrap();
            let refusal: Refusal = serde_json::from_slice(&raw).unwrap();
            let left = refusal.until - seconds(SystemTime::now());
            assert!(left.abs_diff(rest.as_secs()) < 10, "{name}: {left} s");
            computer.offer(&offer);
            assert!(!computer.asks_again().await, "{name}: pediu de novo");
        }
    }

    #[derive(Clone, Copy, Debug, PartialEq)]
    enum Fault {
        None,
        /// O arquivo sumiu antes de começar
        Missing,
        DoesNotPoint,
        DoesNotStart,
        DoesNotConnect,
        SaysOtherVersion,
        /// Não conecta, e só obedece à terceira ordem de parar
        DoesNotStop(u32),
    }

    /// Como o Windows, recusa iniciar um serviço que já está em execução
    struct Fake {
        fault: Fault,
        pointed: String,
        running: Option<String>,
        aligned: String,
        refused: Option<String>,
    }

    impl Fake {
        fn new(fault: Fault) -> Self {
            Self {
                fault,
                pointed: "1.1.0".into(),
                running: Some("1.1.0".into()),
                aligned: "1.1.0".into(),
                refused: None,
            }
        }
    }

    impl Machine for Fake {
        fn has(&mut self, _: &str) -> bool {
            self.fault != Fault::Missing
        }

        fn stop(&mut self) -> anyhow::Result<()> {
            if let (Fault::DoesNotStop(left @ 1..), Some("1.1.1")) =
                (&mut self.fault, self.running.as_deref())
            {
                *left -= 1;
                anyhow::bail!("não parou");
            }
            self.running = None;
            Ok(())
        }

        fn point_at(&mut self, version: &str) -> anyhow::Result<()> {
            let broken = self.fault == Fault::DoesNotPoint && version == "1.1.1";
            anyhow::ensure!(!broken, "não apontou");
            self.pointed = version.into();
            Ok(())
        }

        fn align(&mut self, version: &str) -> anyhow::Result<()> {
            self.aligned = version.into();
            Ok(())
        }

        fn start(&mut self) -> anyhow::Result<()> {
            anyhow::ensure!(self.running.is_none(), "já está em execução");
            let broken = self.fault == Fault::DoesNotStart && self.pointed == "1.1.1";
            anyhow::ensure!(!broken, "não iniciou");
            self.running = Some(self.pointed.clone());
            Ok(())
        }

        fn connected(&mut self) -> Option<String> {
            match self.fault {
                Fault::None => self.running.clone(),
                Fault::SaysOtherVersion => Some("1.1.0".into()),
                _ => None,
            }
        }

        fn refuse(&mut self, version: &str) {
            let old_is_open = self.running.as_deref() == Some("1.1.0");
            assert!(
                !old_is_open || self.fault == Fault::Missing,
                "aberta antes da recusa, a antiga aceitaria a mesma versão"
            );
            self.refused = Some(version.into());
        }

        fn pause(&mut self) {}
    }

    #[test]
    fn only_the_last_two_versions_stay_on_disk() {
        let folder = Folder::new("antigas");
        for version in ["1.0.9", "1.1.0", "1.1.1"] {
            std::fs::write(folder.0.join(exe_name(version)), "").unwrap();
        }
        forget_others(&folder.0, ["1.1.0", "1.1.1"]);
        let left = |version| folder.0.join(exe_name(version)).exists();
        assert_eq!(["1.0.9", "1.1.0", "1.1.1"].map(left), [false, true, true]);
    }

    #[test]
    fn a_good_version_stays() {
        let mut machine = Fake::new(Fault::None);
        assert_eq!(swap(&mut machine, "1.1.0", "1.1.1"), Outcome::Updated);
        assert_eq!(machine.running.as_deref(), Some("1.1.1"));
        assert_eq!((&*machine.pointed, &*machine.aligned), ("1.1.1", "1.1.1"));
        assert_eq!(machine.refused, None);
    }

    #[test]
    fn a_late_second_request_changes_nothing() {
        // O pedido repetido é lido pela versão nova, e a antiga já voltou quando chega a vez dele.
        for new in ["1.1.1", "1.1.0"] {
            let mut machine = Fake::new(Fault::DoesNotConnect);
            assert_eq!(swap(&mut machine, "1.1.1", new), Outcome::Kept);
            assert_eq!(machine.running.as_deref(), Some("1.1.0"));
            assert_eq!((&*machine.pointed, machine.refused), ("1.1.0", None));
        }
    }

    #[test]
    fn a_bad_version_gives_the_place_back() {
        for fault in [
            Fault::Missing,
            Fault::DoesNotPoint,
            Fault::DoesNotStart,
            Fault::DoesNotConnect,
            Fault::SaysOtherVersion,
            Fault::DoesNotStop(2),
        ] {
            let mut machine = Fake::new(fault);
            let outcome = swap(&mut machine, "1.1.0", "1.1.1");
            let expected = match fault {
                Fault::Missing => Outcome::Kept,
                _ => Outcome::Back,
            };
            assert_eq!(outcome, expected, "{fault:?}");
            assert_eq!(machine.running.as_deref(), Some("1.1.0"), "{fault:?}");
            let now = (&*machine.pointed, &*machine.aligned);
            assert_eq!(now, ("1.1.0", "1.1.0"), "{fault:?}");
            assert_eq!(machine.refused.as_deref(), Some("1.1.1"), "{fault:?}");
        }
    }
}
