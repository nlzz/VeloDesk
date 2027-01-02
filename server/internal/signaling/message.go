package signaling

import (
	"encoding/json"
	"velodesk-server/internal/auth"
)

// Tipos de Mensagem do Protocolo VeloDesk
const (
	TypeRegister           = "register"
	TypeRegisterAck        = "register_ack"
	TypeConnectRequest     = "connect_request"
	TypeIncomingConnection = "incoming_connection"
	TypeConsentApproved    = "consent_approved"
	TypeConsentDenied      = "consent_denied"
	TypeConnectAck         = "connect_ack"
	TypeConnectError       = "connect_error"
	TypeWebRTCOffer        = "webrtc_offer"
	TypeWebRTCAnswer       = "webrtc_answer"
	TypeICECandidate       = "ice_candidate"
	TypeDisconnect         = "disconnect"
	TypeAssistRequest      = "assist_request"
	TypeAssistReport       = "assist_report"
	TypeSupportRequest     = "support_request"
	TypeSupportAck         = "support_ack"
	TypeSupportPolicy      = "support_policy"
	TypeWatch              = "watch"
	TypeChanged            = "changed"
	TypeGoodbye            = "goodbye"
	TypeUpdateAvailable    = "update_available"
	TypePing               = "ping"
	TypePong               = "pong"
)

// goodbyeReasons são os motivos de saída que o painel sabe mostrar
var goodbyeReasons = []string{"shutdown", "suspend", "logoff", "closed"}

// Envelope base para parsing polimórfico de mensagens
type MessageEnvelope struct {
	Type string `json:"type"`
}

// RegisterMessage enviada pelo Host Agent para registrar presença
type RegisterMessage struct {
	Type     string `json:"type"`
	Version  string `json:"version,omitempty"`
	Hostname string `json:"hostname,omitempty"`
}

// RegisterAckMessage resposta do servidor confirmando registro e entregando credenciais TURN
type RegisterAckMessage struct {
	Type            string                        `json:"type"`
	Status          string                        `json:"status"`
	AgentID         string                        `json:"agent_id"`
	Credential      string                        `json:"credential,omitempty"` // só na resposta ao cadastro
	TURNCredentials *auth.TURNCredentialsResponse `json:"turn_credentials,omitempty"`
	Message         string                        `json:"message,omitempty"`
	SupportEnabled  bool                          `json:"support_enabled,omitempty"` // mostrar o botão "Chamar o suporte"
	SupportCompany  string                        `json:"support_company,omitempty"` // empresa que dá o suporte
}

// ConnectRequestMessage enviada pelo Operador (Viewer) para iniciar sessão com um agente
type ConnectRequestMessage struct {
	Type     string `json:"type"`
	TargetID string `json:"target_id"`
	Code     string `json:"code"` // informado pelo cliente; só repassado, nunca gravado nem logado
}

// IncomingConnectionMessage leva ao terminal um pedido de acesso, que só ele pode aprovar
type IncomingConnectionMessage struct {
	Type         string `json:"type"`
	SessionID    string `json:"session_id"`
	OperatorName string `json:"operator_name"`
	Code         string `json:"code"`
}

// ConsentMessage é a resposta do terminal a um pedido de acesso
type ConsentMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Reason    string `json:"reason,omitempty"` // closed, invalid_code ou busy
}

// ConnectAckMessage enviada pelo servidor ao Viewer confirmando início da sessão
type ConnectAckMessage struct {
	Type            string                        `json:"type"`
	SessionID       string                        `json:"session_id"`
	TargetID        string                        `json:"target_id"`
	TURNCredentials *auth.TURNCredentialsResponse `json:"turn_credentials,omitempty"`
}

// ConnectErrorMessage resposta de erro caso o terminal esteja offline ou recuse o acesso
type ConnectErrorMessage struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// WebRTCOfferMessage transporte de SDP Offer (Host -> Viewer)
type WebRTCOfferMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	SDP       string `json:"sdp"`
}

// WebRTCAnswerMessage transporte de SDP Answer (Viewer -> Host)
type WebRTCAnswerMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	SDP       string `json:"sdp"`
}

// ICECandidateMessage transporte de candidatos ICE bidirecional
type ICECandidateMessage struct {
	Type      string          `json:"type"`
	SessionID string          `json:"session_id"`
	Candidate json.RawMessage `json:"candidate"`
}

// DisconnectMessage encerramento de sessão
type DisconnectMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Reason    string `json:"reason,omitempty"`
}

// AssistRequestMessage pede ao terminal o diagnóstico que o provedor leva ao Claude
type AssistRequestMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
}

// AssistReportMessage traz o diagnóstico, só repassado e nunca gravado, ou o motivo de não haver um
type AssistReportMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Report    string `json:"report,omitempty"`
	Error     string `json:"error,omitempty"`
}

// SupportRequestMessage é o pedido de ajuda que o cliente escreveu no terminal
type SupportRequestMessage struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// SupportAckMessage confirma que o pedido entrou na fila, ou diz por que não entrou
type SupportAckMessage struct {
	Type  string `json:"type"`
	Error string `json:"error,omitempty"`
}

// SupportPolicyMessage avisa o terminal conectado de que a empresa ligou ou desligou o botão
type SupportPolicyMessage struct {
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

// WatchMessage inscreve um painel nos avisos de mudança; a resposta é só "changed", sem dizer o que mudou
type WatchMessage struct {
	Type     string `json:"type"`
	TenantID string `json:"tenant_id,omitempty"` // só vale para o master, que não tem empresa no login
}

// GoodbyeMessage é a última mensagem de um terminal: por que ele vai sumir
type GoodbyeMessage struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// UpdateAvailableMessage oferece ao terminal a versão publicada; o agente confere a assinatura antes de aceitar
type UpdateAvailableMessage struct {
	Type      string `json:"type"`
	Version   string `json:"version"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// HeartbeatMessage para manter conexão viva através de proxies e firewalls
type HeartbeatMessage struct {
	Type string `json:"type"`
}
