# VeloDesk Enterprise Hub & Signaling Server (Go)

Backend unificado do VeloDesk v2.0: API REST multi-tenant com PostgreSQL RLS, autenticação JWT/Argon2id, helpdesk, auditoria forense com hash chaining, hub em tempo real, sinalização WebRTC e geração de credenciais efêmeras TURN (HMAC-SHA1).

---

## 1. Estrutura do Projeto

* `cmd/server/main.go`: Ponto de entrada, seed inicial de Super-Admin, migrações, rotas e graceful shutdown.
* `internal/config/`: Carregamento de variáveis de ambiente (incluindo fallback unificado entre `ADMIN_INITIAL_PASSWORD` e `SUPER_ADMIN_PASSWORD`).
* `internal/api/`: Rotas REST (`auth`, `admin`, `tenants`, `devices`, `tickets`, `sessions`, `audit`), middlewares (CORS, JWT, Tenant, RBAC) e WebSocket `/ws/hub`.
* `internal/database/`: Modelos, schema SQL com Row-Level Security (RLS), `PostgresStore` e `MemoryStore` (fallback standalone).
* `internal/audit/`: Trilha de auditoria forense com HMAC e hash chaining SHA-256.
* `internal/auth/`: JWT, hashing Argon2id e credenciais efêmeras STUN/TURN (RFC 5766).
* `internal/hub/`: Broadcast em tempo real por tenant e por ticket.
* `internal/signaling/`: Hub de conexões WebRTC, gerenciamento de sessões e roteamento de `offer`, `answer`, `candidate`, `disconnect`.
* `internal/handler/`: Handlers HTTP de diagnóstico (`/api/v1/health`, `/api/v1/turn-credentials`) e Upgrader de WebSocket (`/ws`).
* `web/`: Bundle estático do frontend sincronizado a partir de `viewer/dist` via `scripts/copy-dist.js`.

---

## 2. Como Executar Localmente

### Pré-requisitos
* Go `1.26+` (conforme [go.mod](go.mod))

### Comandos

```powershell
# Baixar/validar dependências
go mod tidy

# Análise estática e testes unitários
gofmt -l -w .
go vet ./...
go test -v -race -cover ./...

# Iniciar o servidor de desenvolvimento (usa MemoryStore se DATABASE_URL não estiver definida)
go run cmd/server/main.go
```

O servidor iniciará em `http://localhost:8080`.
