package api

import "net/http"

// HandleMonitoringReserved impõe desde a Etapa 1 (M1) a barreira RBAC fail-closed
// sobre /api/v1/monitoring/* (403 para SUPPORT_AGENT, INTERNAL_IT_SUPPORT e
// PLATFORM_PROVIDER sem break-glass). Os endpoints de coleta e consulta serão
// implementados no Módulo 05 (v2.4.0-phase4).
func HandleMonitoringReserved(w http.ResponseWriter, r *http.Request) {
	JSONResponse(w, http.StatusNotImplemented, map[string]interface{}{
		"module":  "M5",
		"message": "Módulo de monitoramento corporativo agendado para a Etapa 4 (v2.4.0-phase4)",
	})
}
