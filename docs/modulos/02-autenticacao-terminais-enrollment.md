# Módulo 02: Identidade, Provisionamento e Autenticação de Terminais

> **Leia antes:** [Decisões de arquitetura](../DECISOES.md) prevalecem sobre este documento.

> **Navegação:** [← Voltar para Arquitetura Principal (`ARQUITETURA_VELODESK.md`)](../ARQUITETURA_VELODESK.md)  
> **Etapa do Roadmap:** Etapa 2 — Autenticação de Terminais, Enrollment e Presença  
> **Tag Git Alvo:** `v2.2.0-phase2`  
> **Posição no DAG:** Depende de: [Módulo 01](./01-identidade-tenancy-carteira.md) → Desbloqueia: [Módulo 03](./03-autorizacao-baixo-nivel-terminal.md), [Módulo 04](./04-sinalizacao-webrtc-sessoes.md), [Módulo 05](./05-auditoria-monitoramento-corporativo.md), [Módulo 06](./06-interface-portais-viewer.md), [Módulo 07](./07-infraestrutura-deploy-observabilidade.md)

---

## 1. Cabeçalho & Navegação

| Atributo | Especificação |
| :--- | :--- |
| **Identificador** | M2 (`02-autenticacao-terminais-enrollment`) |
| **Componentes Afetados** | `agent/` (`config.rs`, `overlay.rs`, `signaling/client.rs`, `service/unattended.rs`) e `server/` (`database/`, `api/`, `auth/`, `handler/websocket.go`, `signaling/hub.go`) |
| **Dependências Anteriores no DAG** | [Módulo 01 — Identidade, Multi-Tenancy, RBAC e Carteira](./01-identidade-tenancy-carteira.md) |
| **Módulos Dependentes** | [M3 — Autorização em Baixo Nível](./03-autorizacao-baixo-nivel-terminal.md), [M4 — Sinalização WebRTC](./04-sinalizacao-webrtc-sessoes.md), [M5 — Auditoria & Monitoramento](./05-auditoria-monitoramento-corporativo.md), [M6 — Interface & Portais](./06-interface-portais-viewer.md), [M7 — Infraestrutura & Deploy](./07-infraestrutura-deploy-observabilidade.md) |
| **Marco de Versionamento** | Etapa 2 — Tag `v2.2.0-phase2` (`.agents/rules/velodesk-standards.md`) |

---

## 2. Escopo e Objetivos

O Módulo 02 estabelece a **identidade criptográfica forte, o provisionamento (enrollment) e a autenticação contínua dos terminais Windows (`velodesk-agent`)** junto ao `velodesk-server`. Ele elimina os identificadores previsíveis baseados em relógio e o risco de colisão global entre tenants, define fluxos distintos de provisionamento para terminais **sob demanda de cliente (`CLIENT_ON_DEMAND`)** e **corporativos gerenciados (`CORPORATE_MANAGED`)**, protege os metadados embarcados via PE Overlay e garante sincronização fidedigna do status `ONLINE`/`OFFLINE`/`BUSY` na tabela `devices`.

Objetivos concretos deste módulo:
1. Substituir `generate_default_agent_id()` por timestamp (`agent/src/config.rs:97-108`) por identidade criptográfica de terminal emitida no enrollment (UUID de dispositivo + chave/segredo de máquina + `display_code` de 9 dígitos único no escopo seguro).
2. Eliminar a constraint global `UNIQUE(agent_id)` em `schema.sql:58` e o `ON CONFLICT (agent_id) DO UPDATE` em `postgres.go:411`, impedindo sequestro ou sobrescrita de dispositivo entre tenants.
3. Diferenciar o provisionamento de `CLIENT_ON_DEMAND` (vinculado a `(tenant_id, client_company_id)`) e `CORPORATE_MANAGED` (vinculado a `(tenant_id, assigned_employee_user_id)`).
4. Evoluir o PE Overlay (`agent/src/overlay.rs`) para incluir verificação de integridade **SHA-256 (32 bytes)** e assinatura **Ed25519 (64 bytes)** conforme `.agents/skills/remote-access-dev/references/compliance_and_security.md` §4 e [Módulo 07](./07-infraestrutura-deploy-observabilidade.md).
5. Autenticar o `velodesk-agent` no handshake WebSocket `/ws` (`agent/src/signaling/client.rs` <-> `server/internal/handler/websocket.go`), preservando as credenciais de dispositivo em `%ProgramData%\VeloDesk\service.json` (`agent/src/service/unattended.rs`) com ACL restrita.
6. Sincronizar presença em tempo real (`ONLINE`, `OFFLINE`, `BUSY`) no banco `devices` e no `/ws/hub` respeitando o filtro por carteira do [Módulo 01](./01-identidade-tenancy-carteira.md).

---

## 3. Responsabilidades e Fronteiras (O que faz vs. O que NÃO faz)

### O que ESTE módulo FAZ
- Define o ciclo de vida de enrollment (`POST /api/v1/devices/enroll`) e renovação de token do agente (`POST /api/v1/devices/token`).
- Define o formato seguro do PE Overlay (`VD_OVERLAY_V2\0` + checksum SHA-256 + assinatura Ed25519) e o armazenamento seguro de credenciais do terminal em `%ProgramData%\VeloDesk\service.json`.
- Garante que o `SignalingClient::run` (`agent/src/signaling/client.rs`) envie credencial JWT/token de dispositivo no handshake `/ws`, e que `Handler.HandleWebSocket` (`server/internal/handler/websocket.go`) anexe as `claims` ao `signaling.Client` (eliminando o atual `_ = claims` na linha 85).
- Mantém o estado de presença `ONLINE`/`OFFLINE`/`BUSY` na tabela `devices` a partir do registro e desconexão no `signaling.Hub`, propagando eventos `device_status` ao `/ws/hub` com `tenant_id`, `terminal_profile` e `client_company_id`.

### O que este módulo NÃO FAZ
- **Não** define políticas de usuário, papéis RBAC ou atribuição de carteira — consome esses contratos do [Módulo 01](./01-identidade-tenancy-carteira.md).
- **Não** decide localmente se uma sessão remota entrante deve ser aceita ou recusada (código temporário, switch local ou `CorporatePolicy`) — apenas entrega identidade autenticada do dispositivo para o [Módulo 03](./03-autorizacao-baixo-nivel-terminal.md).
- **Não** realiza o handshake WebRTC SDP/ICE nem o fluxo pré-consentimento de TURN — responsabilidade do [Módulo 04](./04-sinalizacao-webrtc-sessoes.md).
- **Não** coleta nem envia telemetria de processos/janelas corporativas — responsabilidade do [Módulo 05](./05-auditoria-monitoramento-corporativo.md).
- **Não** constrói a UI de geração de instaladores nem o pipeline CI/CD de assinatura Authenticode — tratados nos Módulos [06](./06-interface-portais-viewer.md) e [07](./07-infraestrutura-deploy-observabilidade.md).

---

## 4. Entidades, Estados e Contratos de Interface/Dados

### 4.1 Identidade Criptográfica do Terminal e Resolução do `UNIQUE(agent_id)`

| Campo / Conceito | Estado Atual no Repositório | Contrato Alvo (M2) |
| :--- | :--- | :--- |
| **Identificador Primário (`device_id`)** | `devices.id UUID` existe em `schema.sql:55`, mas o agente desconhece esse UUID e usa `agent_id` gerado localmente por relógio (`config.rs:97`). | `device_id UUID` gerado no servidor durante o enrollment (ou derivado de certificado/credencial única), persistido em `service.json`. |
| **Código de Exibição (`agent_id` / `display_code`)** | String `123-456-789` gerada em `config.rs:97-108` via `subsec_nanos` (`SystemTime::now()`), vulnerável a colisão e enumeração; `schema.sql:58` impõe `agent_id VARCHAR(64) UNIQUE NOT NULL` global. | Emitido autoritativamente pelo servidor via CSPRNG (`crypto/rand`) no enrollment, **único dentro do escopo `(tenant_id, agent_id)`** (removendo `UNIQUE` global e substituindo `ON CONFLICT (agent_id)` em `postgres.go:411` por `ON CONFLICT (tenant_id, id)` / `UNIQUE(tenant_id, agent_id)`). |
| **Credencial de Máquina (`device_secret` / `device_jwt`)** | Inexistente para conexão `/ws`; `service.json` guarda apenas `password_hash_argon2` e `auth_token_sha256` da senha de acesso remoto (`unattended.rs:26-29`). | Segredo criptográfico CSPRNG de 256 bits (`device_secret_hash` em Argon2id/SHA-256 no banco) usado para trocar por **JWT de dispositivo** (`role = CLIENT_ENDPOINT` ou `CORPORATE_ENDPOINT`, `device_id`, `tenant_id`, `terminal_profile`, `client_company_id`). |

### 4.2 Fluxo de Provisionamento (Enrollment) Distinto por Perfil

#### Perfil A: `CLIENT_ON_DEMAND` (Terminal de Cliente Final)
1. **Origem e Modos de Distribuição:** Executável para uma `client_company` específica do tenant, contendo no **PE Overlay V2** (`tenant_id`, `tenant_slug`, `server_url`, `terminal_profile = "CLIENT_ON_DEMAND"`, `client_company_id`, `enrollment_token` de escopo restrito à empresa-cliente), distribuído em dois modos operacionais explícitos no Windows:
   - **Modo Instalado (`Program Files` + Serviço `Session 0`):** binário instalado em diretório protegido do sistema (`%ProgramFiles%\VeloDesk\`), assinado com Authenticode + manifesto `uiAccess="true"` e registrado como serviço Windows (`VeloDeskAgent` em `Session 0`). Suporta transições UAC e desktop `Winlogon` durante sessões remotas autorizadas.
   - **Modo Portátil (Execução Sem Instalação):** binário executado diretamente pelo cliente em pasta de usuário sem instalação de serviço nem privilégio administrativo. Por restrição nativa de segurança do Windows (UIPI), binários fora de `%ProgramFiles%` ou sem assinatura `uiAccess="true"` **não** interagem com prompts UAC/`Winlogon`, operando estritamente no desktop `Default` e degradando de forma segura em prompts UAC (M3).
2. **Registro:** Na primeira execução, `velodesk-agent` valida a integridade e assinatura Ed25519 do PE Overlay e envia `POST /api/v1/devices/enroll` com `enrollment_token`, `hostname`, `os_info`, `machine_fingerprint_hash` (hash não-reversível de identificador de hardware para deduplicação dentro da mesma `client_company`).
3. **Resposta:** Servidor valida cota `max_devices` do tenant, cria/reutiliza o registro em `devices` com `terminal_profile = 'CLIENT_ON_DEMAND'` e `client_company_id` obrigatório (`assigned_employee_user_id = NULL`), e devolve `{ device_id, agent_id, device_secret, ws_jwt }`.
4. **Regra de Segurança:** O `enrollment_token` de `CLIENT_ON_DEMAND` **nunca** pode registrar dispositivos como `CORPORATE_MANAGED` nem vincular a outra `client_company_id`.

#### Perfil B: `CORPORATE_MANAGED` (Terminal Corporativo Interno)
1. **Origem:** Instalador corporativo provisionado exclusivamente por `COMPANY_ADMIN` (via PE Overlay assinado com `terminal_profile = "CORPORATE_MANAGED"` + token de enrollment corporativo com TTL e cota de usos, ou instalação silenciosa MSI/CLI administrativa com serviço Windows `VeloDeskAgent` em `Session 0`).
2. **Registro:** `velodesk-agent` executa `POST /api/v1/devices/enroll` apresentando o token corporativo e identificadores da estação. O servidor exige que o token tenha sido emitido por `COMPANY_ADMIN` e vincula `terminal_profile = 'CORPORATE_MANAGED'`, `client_company_id = NULL` e, quando aplicável, `assigned_employee_user_id`.
3. **Persistência & Imutabilidade de Perfil:** O agente grava `terminal_profile` e credenciais em `%ProgramData%\VeloDesk\service.json` (protegido por ACL `SYSTEM` + `Administrators`, sem permissão de escrita para usuários padrão). Um terminal `CLIENT_ON_DEMAND` **não** pode se autopromover a `CORPORATE_MANAGED` nem vice-versa sem re-enrollment autenticado pelo `COMPANY_ADMIN`.

### 4.3 Evolução do PE Overlay (`agent/src/overlay.rs`)

Em `agent/src/overlay.rs:13-28`, o formato atual contém apenas `OVERLAY_MAGIC` (`b"VD_OVERLAY_V1\0"`), 4 bytes de comprimento LE e o JSON `TenantOverlayMetadata` sem qualquer verificação de integridade — contrariando `.agents/skills/remote-access-dev/references/compliance_and_security.md` §4.

**Formato Alvo `VD_OVERLAY_V2` (com compatibilidade explícita de rejeição para V1 não-assinado em produção):**
```text
+-----------------------------------+-----------------------------------+
| Magic Header (14 bytes)           | "VD_OVERLAY_V2\0"                 |
+-----------------------------------+-----------------------------------+
| Payload Length (4 bytes LE)       | uint32 len(JSON)                  |
+-----------------------------------+-----------------------------------+
| JSON Metadata (len bytes, UTF-8)  | TenantOverlayMetadataV2           |
+-----------------------------------+-----------------------------------+
| SHA-256 Digest (32 bytes)         | SHA-256(Magic || Len || JSON)     |
+-----------------------------------+-----------------------------------+
| Signature (64 bytes, Ed25519)     | Assinatura Ed25519 do servidor    |
+-----------------------------------+-----------------------------------+
```
Campos adicionados em `TenantOverlayMetadataV2`:
- `tenant_id`, `tenant_slug`, `tenant_name`, `server_url`, `primary_color`, `group_id`, `preassigned_tags` (já existentes em `overlay.rs:17-28`)
- `terminal_profile`: `"CLIENT_ON_DEMAND"` | `"CORPORATE_MANAGED"`
- `client_company_id`: `Option<String>` (obrigatório para `CLIENT_ON_DEMAND`)
- `enrollment_token`: `String` (token de provisionamento escopado)
- `issued_at`: timestamp UTC + `key_id` da chave pública de verificação embutida no binário.

Se o checksum SHA-256 ou a assinatura Ed25519 falharem, `read_overlay_from_reader` **deve retornar erro explícito** e abortar o provisionamento (*fail-closed*), nunca aceitar metadados adulterados.

### 4.4 Armazenamento em `%ProgramData%\VeloDesk\service.json` (`unattended.rs`)

Evolução da struct `ServiceConfig` (`agent/src/service/unattended.rs:21-38`):
- Manter: `agent_id`, `server_url`, `auto_start`, `target_fps`, `target_bitrate`.
- Evoluir / Adicionar:
  - `device_id: String` (UUID canônico do banco `devices`).
  - `tenant_id: String` e `client_company_id: Option<String>`.
  - `terminal_profile: TerminalProfile` (`ClientOnDemand` | `CorporateManaged`).
  - `device_secret_protected: String` (protegido via Windows **DPAPI `CryptProtectData`** com escopo `CRYPTPROTECT_LOCAL_MACHINE` para o contexto `SYSTEM` em `%ProgramData%\VeloDesk\service.json`, impedindo leitura em texto puro por usuários comuns da máquina).
  - Separar claramente a credencial de identidade da máquina (`device_secret_protected`) da credencial opcional de acesso autônomo (`password_hash_argon2` no perfil corporativo, nunca usada como senha estática de bypass no cliente sob demanda).
- Endurecer ACL do diretório `%ProgramData%\VeloDesk\` durante `--install-service` / `save_service_config`: apenas `NT AUTHORITY\SYSTEM` e `BUILTIN\Administrators` possuem `GENERIC_ALL`; usuários locais padrão não possuem acesso de leitura/escrita ao `service.json`.

### 4.5 Autenticação no Handshake `/ws` e Ciclo de Presença (`ONLINE` / `OFFLINE` / `BUSY`)

1. **Handshake `/ws` (`agent/src/signaling/client.rs` <-> `server/internal/handler/websocket.go`):**
   - Antes de abrir o WebSocket (`connect_async`), `SignalingClient` obtém/renova um **JWT de Dispositivo** de curta duração (ex.: 1h, renovado automaticamente antes do vencimento) via `POST /api/v1/devices/token` usando `device_id` + `device_secret`.
   - O cliente envia o JWT no header `Authorization: Bearer <device_jwt>` (preferencial para clientes nativos, evitando exposição do token em query strings/logs de proxy).
   - `Handler.HandleWebSocket` (`websocket.go:65-86`) valida o JWT, extrai `claims` (eliminando `_ = claims`) e instancia `signaling.Client` com `TenantID`, `UserID`/`DeviceID`, `Role` (`CLIENT_ENDPOINT`/`CORPORATE_ENDPOINT`/`VIEWER`), `TerminalProfile` e `ClientCompanyID`.
2. **Registro e Presença no `signaling.Hub` (`server/internal/signaling/hub.go`):**
   - Em `handleRegister`, o servidor **ignora qualquer tentativa do agente de forjar `agent_id` ou `tenant_id` fora das claims do JWT**; se o `RegisterMessage.AgentID` divergir da identidade vinculada ao `device_id` autenticado, o registro é rejeitado.
   - Indexação interna do `Hub` passa a usar chave composta `(tenant_id, agent_id)` (ou `device_id`), eliminando colisão entre tenants no mapa `agents`.
   - **Máquina de Estados de Presença na Tabela `devices`:**
     - Ao concluir `handleRegister` com sucesso: `PostgresStore` atualiza `devices.status = 'ONLINE'` e `last_seen = NOW()`, e emite `device_status` no `RealtimeHub` (`/ws/hub`) com `{ device_id, agent_id, tenant_id, terminal_profile, client_company_id, status: "ONLINE" }`.
     - A cada `ping` / heartbeat (15s conforme `config.rs:50`): atualiza `last_seen` em janela amortizada (ex.: a cada 60s em banco, evitando sobrecarga no Postgres).
     - Ao iniciar sessão WebRTC autorizada (M4): atualiza `devices.status = 'BUSY'`.
     - Ao encerrar sessão WebRTC mantendo WebSocket ativo: retorna `devices.status = 'ONLINE'`.
     - Em `UnregisterClient` (`signaling/hub.go:70`) ou expiração de *pongWait* (60s): atualiza `devices.status = 'OFFLINE'` e publica `device_status: "OFFLINE"` no `/ws/hub` — visível **apenas** ao `COMPANY_ADMIN`, `CORPORATE_AUDITOR` e aos `SUPPORT_AGENT`s cuja carteira contenha o `client_company_id` daquele terminal `CLIENT_ON_DEMAND`.

---

## 5. Regras de Segurança, Bloqueio e Salvaguardas LGPD Aplicáveis

1. **Zero Registro Anônimo no `/ws`:** Agentes sem JWT válido de dispositivo são rejeitados no upgrade HTTP (`401 Unauthorized`) antes de qualquer troca de mensagens de sinalização.
2. **Proteção contra Sequestro de ID entre Tenants:** Remoção de `UNIQUE(agent_id)` global e chaveamento por `(tenant_id, device_id)` impedem que um agente malicioso ou colisão numérica assuma o `agent_id` de outro tenant.
3. **Integridade do Binário Distribuído (LGPD Art. 46º):** PE Overlay V2 com SHA-256 + assinatura digital impede que terceiros adulterem `server_url`, `tenant_id` ou `terminal_profile` após o download do instalador.
4. **Sigilo de Credenciais Locais no Host:** Uso de DPAPI (`CryptProtectData` com `CRYPTPROTECT_LOCAL_MACHINE`) + ACL restrita em `%ProgramData%\VeloDesk\service.json` impede que um usuário comum da máquina leia o `device_secret` e impersonifique o terminal.
5. **Auditoria de Provisionamento:** Eventos `DEVICE_ENROLLED`, `DEVICE_TOKEN_ROTATED` e `DEVICE_REVOKED` são gravados em `audit_events` do tenant com `terminal_profile` e `client_company_id`.

---

## 6. Dependências no DAG (Estritamente Acíclicas)

- **Depende de:** [Módulo 01 (`01-identidade-tenancy-carteira.md`)](./01-identidade-tenancy-carteira.md) — utiliza `tenants`, `client_companies`, `terminal_profile` e RBAC para autorizar emissão de tokens de enrollment e validar visibilidade de status `ONLINE`/`OFFLINE`.
- **É pré-requisito para:**
  - [Módulo 03 (`03-autorizacao-baixo-nivel-terminal.md`)](./03-autorizacao-baixo-nivel-terminal.md): o `AuthorizationGate` confia na identidade autenticada (`device_id`, `terminal_profile`) carregada por M2 para aplicar Fluxo 1 ou Fluxo 2.
  - [Módulo 04 (`04-sinalizacao-webrtc-sessoes.md`)](./04-sinalizacao-webrtc-sessoes.md): usa as `claims` preservadas no `signaling.Client` e o índice escopado por tenant em `signaling.Hub`.
  - [Módulo 05 (`05-auditoria-monitoramento-corporativo.md`)](./05-auditoria-monitoramento-corporativo.md): aceita ingestão de telemetria apenas de terminais autenticados com `terminal_profile = CORPORATE_MANAGED`.
  - [Módulo 06 (`06-interface-portais-viewer.md`)](./06-interface-portais-viewer.md): exibe lista e status em tempo real por carteira e dispara geração de tokens de enrollment.
  - [Módulo 07 (`07-infraestrutura-deploy-observabilidade.md`)](./07-infraestrutura-deploy-observabilidade.md): implementa o serviço empacotador PE Overlay V2 e rotação de chaves de assinatura.

---

## 7. Mapeamento Factual de Aderência e Lacunas no Código Atual (`d:\Code\VeloDesk`)

| Artefato Real no Repositório | O que Já Adere | Lacuna / Ponto de Evolução Identificado |
| :--- | :--- | :--- |
| `agent/src/config.rs` | Estrutura `AgentConfig` lê variáveis `VELODESK_*` e configura heartbeat de 15s (`config.rs:50`). | `generate_default_agent_id()` (`config.rs:97-108`) gera ID por `SystemTime::now().subsec_nanos()`, sujeito a colisões e previsível; faltam `device_id`, `terminal_profile` e credencial de enrollment. |
| `agent/src/overlay.rs` | Lê e injeta metadados JSON após seções PE usando `VD_OVERLAY_V1\0` e cálculo correto de `PointerToRawData + SizeOfRawData`. | Não possui checksum SHA-256 nem assinatura criptográfica (exigidos por `compliance_and_security.md` §4); faltam campos `terminal_profile`, `client_company_id` e `enrollment_token`. |
| `agent/src/signaling/client.rs` | Implementa loop com backoff exponencial (2s–30s), `RegisterMessage`, heartbeat `ping` e `register_ack`. | `connect_async(&self.config.server_url)` (`client.rs:66`) **não envia token JWT** no handshake, causando rejeição `401` em `Handler.HandleWebSocket`; não renova token de dispositivo. |
| `agent/src/service/unattended.rs` | Persiste `ServiceConfig` em `%ProgramData%\VeloDesk\service.json` com hash Argon2id (`hash_password_argon2`). | Não aplica proteção DPAPI nem ACL Win32 restritiva ao arquivo; não armazena `device_id`, `tenant_id`, `terminal_profile`, `client_company_id` nem `device_secret`. |
| `server/internal/database/schema.sql` & `postgres.go` | Possui tabela `devices` com RLS forçado por `tenant_id` e campos `status` (`ONLINE`/`OFFLINE`/`BUSY`) e `last_seen`. | `schema.sql:58` define `agent_id VARCHAR(64) UNIQUE NOT NULL` global e `postgres.go:411` usa `ON CONFLICT (agent_id) DO UPDATE`, permitindo colisão cross-tenant; falta suporte a `device_secret_hash` e `enrollment_tokens`. |
| `server/internal/handler/websocket.go` | Extrai JWT do query param, header `Authorization` ou `Sec-WebSocket-Protocol` e valida via `auth.ValidateToken`. | Linha 85 descarta as claims (`_ = claims`), deixando `signaling.Client` sem `TenantID`, `DeviceID`, `Role` ou perfil; `CheckOrigin` (linha 28) retorna `true` incondicionalmente. |
| `server/internal/signaling/hub.go` & `client.go` | `RegisterAckMessage` devolve `TURNCredentials` e `UnregisterClient` limpa mapa em memória. | `agents` (`hub.go:30`) é indexado globalmente apenas por `agent_id` string; `handleRegister` (`hub.go:155-167`) aceita qualquer `AgentID` ou gera um aleatório sem persistir na tabela `devices` nem publicar `device_status` no `RealtimeHub`. |

---

## 8. Critérios de Aceitação e Checklist de Validação (`.agents/rules/velodesk-standards.md`)

### Critérios de Aceitação Funcionais e de Segurança
1. `velodesk-agent` conecta no `/ws` enviando JWT válido de dispositivo no header `Authorization: Bearer`, autenticado com sucesso por `Handler.HandleWebSocket` com `claims` vinculadas ao `signaling.Client`.
2. Nenhum ID de agente é gerado por `SystemTime::now()` (`config.rs:97` removido); identidade vem do servidor no enrollment e é persistida com proteção DPAPI + ACL `SYSTEM`/Admin em `%ProgramData%\VeloDesk\service.json`.
3. Dois tenants distintos nunca sofrem colisão nem sobrescrita de `devices` (`UNIQUE(agent_id)` global substituído por unicidade escopada por tenant).
4. PE Overlay V2 rejeita qualquer payload com SHA-256 ou assinatura inválida (*fail-closed*).
5. Token de enrollment de `CLIENT_ON_DEMAND` é rejeitado (`403`) ao tentar registrar dispositivo como `CORPORATE_MANAGED` ou em outra `client_company`.
6. Status `ONLINE` / `OFFLINE` / `BUSY` em `devices` e no `/ws/hub` reflete em tempo real a conexão e desconexão do agente no `/ws`, visível apenas aos papéis e carteiras autorizados.

### Checklist Obrigatório de Validação ao Implementar (`.agents/rules/velodesk-standards.md` §3)
```powershell
# Rust (agent/)
cd d:\Code\VeloDesk\agent
cargo check
cargo fmt --check
cargo clippy --all-targets --all-features -- -D warnings
cargo test

# Go (server/)
cd d:\Code\VeloDesk\server
gofmt -l -w .
go vet ./...
go test -v -race -cover ./...
```
**Marco Git:** Commit atômico seguindo Conventional Commits (ex.: `feat(auth,agent): implementar enrollment criptográfico de terminais e presença no /ws`) e criação da tag `v2.2.0-phase2` somente após 100% de aprovação em Rust e Go sem warnings.
