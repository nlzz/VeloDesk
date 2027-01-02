package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"velodesk-server/internal/api"
	"velodesk-server/internal/audit"
	"velodesk-server/internal/auth"
	"velodesk-server/internal/config"
	"velodesk-server/internal/database"
	"velodesk-server/internal/handler"
	"velodesk-server/internal/signaling"
)

func main() {
	cfg := config.LoadConfig()
	if names := cfg.UnusableSecrets(); len(names) > 0 {
		log.Fatalf("[Config] Defina valores próprios para: %s (ex.: openssl rand -hex 32)", strings.Join(names, ", "))
	}

	// 1. Inicializa persistência (PostgreSQL com RLS ou MemoryStore para dev/standalone)
	var store database.Store
	if cfg.DatabaseURL != "" {
		log.Printf("[Database] Conectando ao PostgreSQL Enterprise...")
		pgStore, err := database.NewPostgresStore(cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("[Database] Falha crítica ao conectar no PostgreSQL: %v", err)
		}
		defer pgStore.Close()

		if len(os.Args) > 1 {
			runCommand(pgStore, os.Args[1:])
			return
		}

		log.Printf("[Database] Aplicando migrações com Row-Level Security forçado...")
		if err := pgStore.Migrate(context.Background(), database.SchemaSQL); err != nil {
			log.Fatalf("[Database] Falha ao aplicar migrações: %v", err)
		}
		store = pgStore
		log.Printf("[Database] PostgreSQL migrado e pronto com RLS.")
	} else {
		if len(os.Args) > 1 {
			log.Fatal("Os comandos precisam do banco: DATABASE_URL não configurada.")
		}
		log.Printf("[Database] DATABASE_URL não configurada; operando com MemoryStore isolado.")
		store = database.NewMemoryStore()
	}

	// 1.1. Seed Automático do Super-Admin Inicial
	seedSuperAdmin(store, cfg)

	// 2. Componentes de Auditoria Criptográfica e Hubs
	auditMgr := audit.NewManager([]byte(cfg.AuditMasterKey))
	sigHub := signaling.NewHub(cfg, store, auditMgr)
	h := handler.NewHandler(sigHub, cfg)

	mux := http.NewServeMux()

	// 3. Registra Rotas da API REST Enterprise (Multi-Tenancy, Helpdesk, Auditoria, Hub WS)
	api.SetupRouter(mux, store, cfg, auditMgr, sigHub)

	// 4. WebSocket de Sinalização WebRTC (P2P e TURN Relay)
	mux.HandleFunc("/ws", h.HandleWebSocket)
	mux.HandleFunc("/ws/agent-update", h.HandleAgentUpdate)

	// 5. Endpoint de Diagnóstico
	mux.HandleFunc("/api/v1/health", h.HandleHealth)

	// 6. Servidor de Arquivos Estáticos com Fallback SPA (Single Page Application)
	fs := http.FileServer(http.Dir(cfg.StaticDir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Não intercepta requisições de API ou WebSockets
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws") {
			http.NotFound(w, r)
			return
		}

		filePath := filepath.Join(cfg.StaticDir, filepath.Clean(r.URL.Path))
		if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}

		// Fallback SPA: qualquer rota desconhecida entrega o index.html
		indexPath := filepath.Join(cfg.StaticDir, "index.html")
		if _, err := os.Stat(indexPath); err == nil {
			http.ServeFile(w, r, indexPath)
			return
		}

		fs.ServeHTTP(w, r)
	})

	// Orquestra handler raiz com CORS
	rootHandler := api.CORSMiddleware(mux)

	server := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      rootHandler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Inicia servidor em goroutine
	go func() {
		log.Printf("==================================================")
		log.Printf("  VeloDesk v2.0 Enterprise Hub - High Performance")
		log.Printf("  Porta HTTP/WS  : %s", cfg.Port)
		log.Printf("  STUN URL       : %s", cfg.StunURL)
		log.Printf("  TURN URL       : %s", cfg.TurnURL)
		log.Printf("  Realm TURN     : %s", cfg.TurnRealm)
		log.Printf("  Static Dir     : %s", cfg.StaticDir)
		log.Printf("==================================================")

		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[Server] Erro fatal no servidor HTTP: %v", err)
		}
	}()

	// Graceful Shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	log.Println("[Server] Desligando servidor VeloDesk Enterprise...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("[Server] Erro ao encerrar servidor: %v", err)
	}

	fmt.Println("[Server] Servidor finalizado com sucesso.")
}

// runCommand atende "velodesk-server reset-master-password <e-mail>", para quem tem acesso ao servidor.
func runCommand(store database.Store, args []string) {
	if len(args) != 2 || args[0] != "reset-master-password" {
		log.Fatal("Uso: velodesk-server reset-master-password <e-mail>")
	}
	password, err := resetMasterPassword(context.Background(), store, args[1])
	if err != nil {
		log.Fatalf("Senha não redefinida: %v", err)
	}
	fmt.Printf("Senha provisória, válida por 72 horas: %s\n", password)
}

// resetMasterPassword dá uma senha provisória a um master e invalida os logins dele.
func resetMasterPassword(ctx context.Context, store database.Store, email string) (string, error) {
	user, err := store.GetUserByEmailGlobal(ctx, email)
	if err != nil {
		return "", err
	}
	if user.TenantID != uuid.Nil || !database.IsPlatformProviderRole(user.Role) {
		return "", errors.New("este e-mail não é de um master")
	}
	password, hash, until, err := auth.NewProvisionalPassword()
	if err != nil {
		return "", err
	}
	return password, store.ChangeUserAccess(ctx, database.AccessChange{TargetID: user.ID, PasswordHash: hash, ProvisionalUntil: &until})
}

func seedSuperAdmin(store database.Store, cfg *config.Config) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	count, err := store.CountUsers(ctx)
	if err != nil {
		log.Printf("[Seed] Aviso: erro ao verificar usuários existentes: %v", err)
		return
	}

	if count == 0 {
		if !config.IsUsableSecret(cfg.AdminInitialPassword) {
			log.Fatal("[Seed] Defina ADMIN_INITIAL_PASSWORD com um valor próprio para criar o primeiro administrador")
		}

		passHash, err := auth.HashPassword(cfg.AdminInitialPassword, auth.DefaultArgon2Params)
		if err != nil {
			log.Fatalf("[Seed] Erro crítico ao gerar hash da senha do super-admin: %v", err)
		}

		superAdmin := &database.User{
			ID:           uuid.New(),
			TenantID:     uuid.Nil,
			Name:         "Super Administrator",
			Email:        "admin@velodesk.com",
			PasswordHash: passHash,
			Role:         database.RoleSuperAdmin,
			Status:       database.UserStatusActive,
		}

		if err := store.CreateUser(ctx, superAdmin); err != nil {
			log.Fatalf("[Seed] Erro crítico ao criar Super-Admin inicial: %v", err)
		}

		log.Printf("==================================================")
		log.Printf("  [Seed] Super-Admin inicial criado com sucesso!")
		log.Printf("  E-mail : admin@velodesk.com")
		log.Printf("  Role   : %s", database.RoleSuperAdmin)
		log.Printf("==================================================")
	}
}
