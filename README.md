# VeloDesk

Sistema proprietário de acesso e suporte remoto de alta performance (WebRTC P2P com fallback TURN Relay), multi-tenant, helpdesk integrado e auditoria forense.

Para a especificação técnica e histórico completo de fases, consulte [macro.md](macro.md).

---

## 1. Topologia do Repositório

O projeto é dividido em **4 subprojetos independentes** mais uma **camada de adaptação para StayCloud PaaS** na raiz:

```text
VeloDesk/
├── agent/              # Host Agent (Rust v1.0.0) — captura DXGI, encoder H.264 MFT, SendInput, UAC/Service
├── server/             # Enterprise Hub & Signaling Server (Go 1.26) — API REST, RLS, WS Signaling, Hub
│   └── web/            # Bundle estático sincronizado a partir de viewer/dist (servido pelo binário Go)
├── viewer/             # Client Viewer & Dashboard (React/Vite v2.0.0 + Tauri v2.0.0)
│   └── src-tauri/      # Empacotamento desktop nativo (Tauri v2)
├── infra/              # Deploy canônico VPS (Docker Compose: Postgres, Coturn, Signaling)
│
├── server.js           # Proxy reverso Node (StayCloud PaaS): serve dist/ em :8080 e sobe Go em :8081
├── bin/                # Binário Go Linux pré-compilado (velodesk-server-linux) para StayCloud PaaS
├── dist/               # Bundle estático sincronizado a partir de viewer/dist (servido por server.js)
├── scripts/
│   └── copy-dist.js    # Fonte única de distribuição: copia viewer/dist -> dist/ e server/web/
├── Dockerfile          # Entrypoint Docker da raiz (build context ".", espelha server/Dockerfile)
├── docker-compose.yml  # Compose de conveniência da raiz (inclui infra/docker-compose.yml)
└── macro.md            # Documento mestre de arquitetura e roteiro de fases
```

### Versões Atuais

| Componente | Versão | Stack |
| :--- | :--- | :--- |
| `velodesk-agent` | `1.0.0` | Rust (Windows DXGI, MFT H.264, WebRTC, Windows Service) |
| `velodesk-server` | `2.0.0` | Go `1.26+` (HTTP/WS, PostgreSQL RLS, JWT, Argon2id, Audit HMAC) |
| `velodesk-viewer` | `2.0.0` | React 18, TypeScript, Vite 6, Tailwind, Tauri v2 (`2.0.0`) |
| `infra` | `v2.0` | Docker Compose (PostgreSQL 16, Coturn STUN/TURN) |

---

## 2. Arquitetura de Runtime e Modos de Deploy

O VeloDesk suporta dois modos de execução sincronizados pelo mesmo código-fonte:

### Modo A — VPS / Docker (Canônico)
* Arquivo: [infra/docker-compose.yml](infra/docker-compose.yml) (ou [docker-compose.yml](docker-compose.yml) na raiz, que o inclui).
* O binário Go (`velodesk-server`) escuta diretamente em `:8080`, serve `server/web/`, `/api/*`, `/ws` e `/ws/hub`.
* Serviços auxiliares: `postgres` (só na rede interna) e `coturn` (`3478/tcp+udp`, `50000-50999/udp`). Roteiro em [infra/README.md](infra/README.md).

### Modo B — StayCloud PaaS (Node + Binário Go)
* Arquivo: [server.js](server.js) + [package.json](package.json) raiz (`npm start`).
* O Node escuta em `$PORT` (padrão `:8080`), serve `dist/`, executa `bin/velodesk-server-linux` em `:8081` e faz proxy reverso de `/api/*` e `/ws*`.
* **Nota:** `bin/velodesk-server-linux`, `dist/` e `server/web/` são mantidos versionados para este ambiente.

---

## 3. Pipeline Único de Build

O código-fonte do frontend vive apenas em `viewer/`. Ao compilar:

```powershell
# Gera viewer/dist e sincroniza automaticamente dist/ e server/web/
npm run build
```

Ao atualizar código Go em `server/` para deploy na StayCloud PaaS, recompile também o binário Linux:

```powershell
cd server
$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-w -s" -o ../bin/velodesk-server-linux ./cmd/server/main.go
```

---

## 4. Variáveis de Ambiente Principais

Veja o template completo em [infra/.env.example](infra/.env.example).

* `PORT` — Porta HTTP/WS pública (padrão `8080`).
* `DATABASE_URL` — URL do PostgreSQL com RLS (se vazia, opera com `MemoryStore`).
* `JWT_SECRET` / `AUDIT_MASTER_KEY` / `TURN_SECRET` — Obrigatórias, sem valor padrão: o servidor não inicia sem elas. Gere com `openssl rand -hex 32`.
* `AGENT_BINARY` — Executável entregue pelos links de cadastro (padrão `./agent/velodesk-agent.exe`).
* `ADMIN_INITIAL_PASSWORD` — Senha de `admin@velodesk.com`, exigida apenas quando ainda não há usuários.
* `TURN_REALM`, `STUN_URL`, `TURN_URL`, `TURN_TTL_SECONDS` — Configuração STUN/TURN efêmera (HMAC-SHA1).

---

## 5. Validação e Testes

```powershell
# Host Agent (Rust)
cd agent
cargo check; cargo fmt --check; cargo clippy --all-targets --all-features -- -D warnings; cargo test

# Server (Go)
cd server
gofmt -l -w .; go vet ./...; go test -v -race -cover ./...
# Isolamento entre tenants em Postgres real (use um banco descartável)
$env:TEST_DATABASE_URL="postgres://..."; go test -run TestPostgres ./internal/database

# Viewer (React/Vitest)
npm test
```
