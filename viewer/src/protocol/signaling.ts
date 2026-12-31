/**
 * Tipos de Mensagem do Protocolo de Sinalização VeloDesk (WebSocket).
 */

export interface TURNCredentials {
  ice_servers: RTCIceServer[];
  ttl: number;
  expires_at: number;
}

export interface ConnectRequestMessage {
  type: 'connect_request';
  target_id: string;
  code: string;
}

export interface ConnectAckMessage {
  type: 'connect_ack';
  session_id: string;
  target_id: string;
  turn_credentials?: TURNCredentials;
}

export interface ConnectErrorMessage {
  type: 'connect_error';
  message: string;
}

export interface WebRTCOfferMessage {
  type: 'webrtc_offer';
  session_id: string;
  sdp: string;
}

export interface WebRTCAnswerMessage {
  type: 'webrtc_answer';
  session_id: string;
  sdp: string;
}

export interface ICECandidateMessage {
  type: 'ice_candidate';
  session_id: string;
  candidate: RTCIceCandidateInit;
}

export interface DisconnectMessage {
  type: 'disconnect';
  session_id: string;
  reason?: string;
}

export interface AssistRequestMessage {
  type: 'assist_request';
  session_id: string;
}

/** Diagnóstico do computador do cliente, ou o motivo de não haver um */
export interface AssistReportMessage {
  type: 'assist_report';
  session_id: string;
  report?: string;
  error?: string;
}

export interface HeartbeatMessage {
  type: 'ping' | 'pong';
}

export type SignalingMessage =
  | ConnectRequestMessage
  | ConnectAckMessage
  | ConnectErrorMessage
  | WebRTCOfferMessage
  | WebRTCAnswerMessage
  | ICECandidateMessage
  | DisconnectMessage
  | AssistRequestMessage
  | AssistReportMessage
  | HeartbeatMessage;
