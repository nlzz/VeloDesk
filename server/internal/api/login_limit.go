package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxLoginFailures = 10
	loginWindow      = 15 * time.Minute
)

// loginLimiter conta logins sem sucesso por endereço, em janelas fixas.
// shortcut: conta em memória e por endereço IPv6 inteiro; rever se houver mais de um servidor ou registro AAAA.
type loginLimiter struct {
	mu      sync.Mutex
	resetAt time.Time
	used    map[string]int
}

// take reserva a tentativa antes de conferir a senha: em paralelo, cada conferência ocuparia 64 MB.
func (l *loginLimiter) take(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.After(l.resetAt) {
		l.used, l.resetAt = map[string]int{}, now.Add(loginWindow)
	}
	if l.used[ip] >= maxLoginFailures {
		return false
	}
	l.used[ip]++
	return true
}

// giveBack devolve a tentativa de quem acertou a senha.
func (l *loginLimiter) giveBack(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used[ip] > 0 {
		l.used[ip]--
	}
}

// clientIP usa o último endereço de X-Forwarded-For, o único escrito pelo nosso proxy.
func clientIP(r *http.Request) string {
	forwarded := r.Header.Get("X-Forwarded-For")
	if ip := strings.TrimSpace(forwarded[strings.LastIndex(forwarded, ",")+1:]); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
