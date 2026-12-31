import React, { useState, useRef, useEffect, useCallback } from 'react';
import { useNavigate } from 'react-router-dom';
import { TenantNavbar, DashboardTab } from './TenantNavbar';
import { DevicesView } from './DevicesView';
import { HelpdeskView } from './HelpdeskView';
import { AuditView } from './AuditView';
import { ConnectionModal } from '../ConnectionModal';
import { RemoteSession } from '../RemoteSession';
import { InSessionChat, ChatMessage } from '../InSessionChat';
import { FileTransferModal } from '../FileTransferModal';
import { AssistantModal } from '../AssistantModal';
import { SignalingClient } from '../../services/signaling';
import { WebRTCClient } from '../../services/webrtc';
import { InputMessage } from '../../protocol/input';
import { AssistReportMessage } from '../../protocol/signaling';
import { WebRTCStatsSummary } from '../../services/stats';
import {
  api,
  TenantInfo,
  UserInfo,
  RemoteDevice,
  DeviceGroup,
  DeviceTag,
  HelpdeskTicket,
} from '../../services/api';
import { canManageCompany, canViewAudit, isPlatformProviderRole } from '../../utils/roles';
import { SettingsView } from '../settings/SettingsView';

const END_REASONS: Record<string, string> = {
  client_ended: 'O cliente encerrou o acesso.',
  peer_disconnected: 'O computador do cliente se desconectou.',
  agent_error: 'O computador do cliente não conseguiu transmitir a tela.',
  access_revoked: 'O seu acesso foi encerrado: a sua senha, o seu papel ou a sua liberação mudou.',
};

interface OfficeDashboardProps {
  defaultTab?: DashboardTab;
}

export const OfficeDashboard: React.FC<OfficeDashboardProps> = ({ defaultTab = 'devices' }) => {
  const navigate = useNavigate();

  // Estados de Autenticação e Entidades
  const [tenant, setTenant] = useState<TenantInfo | null>(api.getTenant());
  const [user, setUser] = useState<UserInfo | null>(null);
  const [activeTab, setActiveTab] = useState<DashboardTab>(defaultTab);

  // Dados do Escritório
  const [devices, setDevices] = useState<RemoteDevice[]>([]);
  const [groups, setGroups] = useState<DeviceGroup[]>([]);
  const [tags, setTags] = useState<DeviceTag[]>([]);
  const [tickets, setTickets] = useState<HelpdeskTicket[]>([]);
  const [isLoadingDashboard, setIsLoadingDashboard] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);

  // Sessão WebRTC & Viewer Integrado
  const [sessionState, setSessionState] = useState<'idle' | 'connecting' | 'connected'>('idle');
  const [targetId, setTargetId] = useState('');
  const [statusText, setStatusText] = useState('');
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [stream, setStream] = useState<MediaStream | null>(null);
  const [stats, setStats] = useState<WebRTCStatsSummary | null>(null);

  // Ferramentas em Sessão (Chat & Transferência de Arquivos)
  const [isChatOpen, setIsChatOpen] = useState(false);
  const [isFileTransferOpen, setIsFileTransferOpen] = useState(false);
  const [isAssistantOpen, setIsAssistantOpen] = useState(false);
  const [assistAnswer, setAssistAnswer] = useState<AssistReportMessage | null>(null);
  const [sessionChatMessages, setSessionChatMessages] = useState<ChatMessage[]>([]);

  const signalingRef = useRef<SignalingClient | null>(null);
  const webrtcRef = useRef<WebRTCClient | null>(null);
  const currentSessionIdRef = useRef<string | null>(null);

  // Carrega informações do usuário autenticado e tenant
  const loadUser = useCallback(() => {
    api
      .getMe()
      .then((res) => {
        setUser(res.user);
        if (res.tenant) {
          setTenant(res.tenant);
        } else {
          // Se for superadmin sem tenant fixo
          setTenant(
            (current) =>
              current ?? {
                id: 'global',
                name: 'VeloDesk Global',
                slug: 'global',
                logo_url: '',
                primary_color: '#2563EB',
                max_devices: 1000,
              }
          );
        }
      })
      .catch((err) => setLoadError(err.message));
  }, []);

  useEffect(loadUser, [loadUser]);

  // Carrega Dispositivos, Grupos e Tickets do Tenant
  const loadDashboardData = useCallback(async () => {
    if (!api.getToken()) return;
    setIsLoadingDashboard(true);
    setLoadError(null);
    try {
      const [devs, grps, tgs, tcks] = await Promise.all([
        api.listDevices(),
        api.listGroups(),
        api.listTags(),
        api.listTickets(),
      ]);
      setDevices(devs);
      setGroups(grps);
      setTags(tgs);
      setTickets(tcks);
    } catch (err: any) {
      setLoadError(err.message);
    } finally {
      setIsLoadingDashboard(false);
    }
  }, []);

  useEffect(() => {
    if (api.getToken()) {
      loadDashboardData();
    }
  }, [loadDashboardData]);

  // Chamados e computadores online mudam sem ninguém clicar aqui.
  useEffect(() => {
    const timer = window.setInterval(async () => {
      if (document.hidden || !api.getToken()) return;
      try {
        const [devs, tcks] = await Promise.all([api.listDevices(), api.listTickets()]);
        setDevices(devs);
        setTickets(tcks);
      } catch (err) {
        console.warn('[Dashboard] Fila não atualizada:', err);
      }
    }, 15000);
    return () => window.clearInterval(timer);
  }, []);

  // Inicializa clientes de Sinalização e WebRTC
  useEffect(() => {
    const signaling = new SignalingClient({
      onConnectAck: async (ack) => {
        console.log('[Dashboard] Sessão autorizada pelo Host. SessionID:', ack.session_id);
        currentSessionIdRef.current = ack.session_id;
        setStatusText('Host localizado. Negociando stream H.264...');

        if (webrtcRef.current) {
          await webrtcRef.current.initializePeerConnection(ack.session_id, ack.turn_credentials);
        }
      },
      onConnectError: (err) => {
        console.warn('[Dashboard] Erro na conexão:', err.message);
        setErrorMessage(err.message);
        disconnectSession();
      },
      onWebRTCOffer: async (offer) => {
        setStatusText('Conectando via túnel WebRTC seguro...');
        if (webrtcRef.current) {
          try {
            await webrtcRef.current.handleRemoteOffer(offer.session_id, offer.sdp);
          } catch (e) {
            console.error('[Dashboard] Falha ao processar oferta SDP:', e);
            setErrorMessage('Falha na negociação WebRTC com o host.');
            disconnectSession();
          }
        }
      },
      onIceCandidate: async (candidate) => {
        if (webrtcRef.current) {
          await webrtcRef.current.addIceCandidate(candidate.candidate);
        }
      },
      onDisconnect: (msg) => {
        setErrorMessage(END_REASONS[msg.reason ?? ''] ?? 'A sessão foi encerrada.');
        disconnectSession();
      },
      onAssistReport: setAssistAnswer,
      onError: () => {
        setErrorMessage('Não foi possível conectar ao servidor de sinalização.');
        disconnectSession();
      },
    });

    const webrtc = new WebRTCClient(signaling, {
      onStream: (remoteStream) => {
        setStream(remoteStream);
        setSessionState('connected');
        setStatusText('');
        setErrorMessage(null);
      },
      onStats: (newStats) => {
        setStats(newStats);
      },
      onConnectionStateChange: (state) => {
        if (state === 'failed') {
          setErrorMessage('Falha na conexão WebRTC com o host remoto.');
          disconnectSession();
        } else if (state === 'disconnected') {
          setStatusText('Reconectando...');
        }
      },
      onDataChannelStateChange: (channel, state) => {
        console.log(`[Dashboard] DataChannel ${channel} estado:`, state);
      },
      onError: (err) => {
        setErrorMessage(`Erro WebRTC: ${err.message}`);
      },
    });

    signalingRef.current = signaling;
    webrtcRef.current = webrtc;

    return () => {
      webrtc.close();
      signaling.disconnect();
    };
  }, []);

  // [ Conectar ] Abre a tela que pede o código gerado pelo cliente
  const askForCode = (agentId: string) => {
    setErrorMessage(null);
    setTargetId(agentId);
    setActiveTab('direct');
  };

  const handleConnect = async (agentId: string, code: string, targetWsUrl: string) => {
    setErrorMessage(null);
    setTargetId(agentId);
    setSessionState('connecting');
    setStatusText('Conectando ao servidor de sinalização...');

    try {
      const signaling = signalingRef.current;
      if (!signaling) return;

      await signaling.connect(targetWsUrl);
      setStatusText(`Solicitando controle remoto ao Host ${agentId}...`);
      signaling.sendConnectRequest(agentId, code);
    } catch (err) {
      console.error('[Dashboard] Falha ao iniciar conexão:', err);
      setErrorMessage('Falha ao conectar no servidor. Verifique a rede e o token.');
      setSessionState('idle');
    }
  };

  // Encerramento da Sessão
  const disconnectSession = useCallback(() => {
    if (signalingRef.current && currentSessionIdRef.current) {
      signalingRef.current.sendDisconnect(currentSessionIdRef.current, 'operator_closed');
    }
    if (webrtcRef.current) {
      webrtcRef.current.close();
    }
    if (signalingRef.current) {
      signalingRef.current.disconnect();
    }
    currentSessionIdRef.current = null;
    setStream(null);
    setStats(null);
    setSessionState('idle');
    setIsChatOpen(false);
    setIsFileTransferOpen(false);
    setIsAssistantOpen(false);
  }, []);

  // Handlers de Input e Teclado
  const handleSendInput = useCallback((input: InputMessage) => {
    if (webrtcRef.current) {
      webrtcRef.current.sendInput(input);
    }
  }, []);

  const handleSendShortcut = useCallback((shortcut: string) => {
    if (webrtcRef.current) {
      webrtcRef.current.sendSpecialShortcut(shortcut as any);
    }
  }, []);

  // Cada abertura pede um diagnóstico novo: o cliente é avisado e o envio, auditado
  const handleOpenAssistant = () => {
    if (!currentSessionIdRef.current) return;
    setAssistAnswer(null);
    setIsAssistantOpen(true);
    signalingRef.current?.sendAssistRequest(currentSessionIdRef.current);
  };

  // Chat em Sessão
  const handleSendChatMessage = (text: string) => {
    const newMsg: ChatMessage = {
      id: Math.random().toString(),
      sender: 'tech',
      text,
      time: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
    };
    setSessionChatMessages((prev) => [...prev, newMsg]);
    if (webrtcRef.current) {
      webrtcRef.current.sendControl({ type: 'chat', text });
    }
  };

  // Transferência de Arquivo
  const handleSendFile = async (file: File, sha256: string) => {
    if (currentSessionIdRef.current) {
      await api.logFileTransfer(currentSessionIdRef.current, {
        filename: file.name,
        file_size: file.size,
        sha256_hash: sha256,
        direction: 'VIEWER_TO_AGENT',
        status: 'COMPLETED',
      });
    }
    if (webrtcRef.current) {
      webrtcRef.current.sendControl({
        type: 'file_start',
        filename: file.name,
        size: file.size,
        sha256,
      });
    }
  };

  const handleLogout = () => {
    api.logout();
    navigate('/login', { replace: true });
  };

  // =========================================================================
  // VIEW: SESSÃO REMOTA CONECTADA EM TELA CHEIA (VIEWER INTEGRADO)
  // =========================================================================
  if (sessionState === 'connected') {
    return (
      <div className="w-screen h-screen bg-black text-slate-100 flex flex-col overflow-hidden select-none">
        <RemoteSession
          targetId={targetId}
          stream={stream}
          stats={stats}
          onSendInput={handleSendInput}
          onSendShortcut={handleSendShortcut}
          onDisconnect={disconnectSession}
          onOpenChat={() => setIsChatOpen(!isChatOpen)}
          onOpenFileTransfer={() => setIsFileTransferOpen(true)}
          onOpenAssistant={isPlatformProviderRole(user?.role) ? handleOpenAssistant : undefined}
        />

        <InSessionChat
          isOpen={isChatOpen}
          onClose={() => setIsChatOpen(false)}
          messages={sessionChatMessages}
          onSendMessage={handleSendChatMessage}
        />

        <FileTransferModal
          isOpen={isFileTransferOpen}
          onClose={() => setIsFileTransferOpen(false)}
          onSendFile={handleSendFile}
        />

        {isAssistantOpen && <AssistantModal answer={assistAnswer} onClose={() => setIsAssistantOpen(false)} />}
      </div>
    );
  }

  // =========================================================================
  // VIEW: ESTADO DE CONEXÃO EM ANDAMENTO
  // =========================================================================
  if (sessionState === 'connecting') {
    return (
      <div className="w-screen h-screen bg-slate-950 flex flex-col items-center justify-center p-4">
        <div className="bg-slate-900 border border-slate-800 rounded-3xl p-8 max-w-sm w-full text-center space-y-4 shadow-2xl">
          <div className="w-12 h-12 border-3 border-blue-500/20 border-t-blue-500 rounded-full animate-spin mx-auto" />
          <h2 className="text-base font-bold text-slate-100">Iniciando Controle Remoto</h2>
          <p className="text-xs text-slate-400 font-mono">{statusText || `Conectando ao Host ${targetId}...`}</p>
          <button
            type="button"
            onClick={disconnectSession}
            className="w-full py-2 bg-slate-800 hover:bg-slate-700 text-slate-300 rounded-xl text-xs font-semibold transition"
          >
            Cancelar Conexão
          </button>
        </div>
      </div>
    );
  }

  // =========================================================================
  // VIEW: PAINEL DO ESCRITÓRIO (DASHBOARD)
  // =========================================================================
  const pendingTickets = tickets.filter((t) => t.status === 'PENDING').length;

  return (
    <div className="h-screen overflow-y-auto bg-slate-950 text-slate-100 flex flex-col select-none">
      {tenant && (
        <TenantNavbar
          tenant={tenant}
          user={user || { id: '', name: 'Técnico Autorizado', email: '', role: 'TECHNICIAN' }}
          activeTab={activeTab}
          onTabChange={setActiveTab}
          onLogout={handleLogout}
          pendingTicketsCount={pendingTickets}
        />
      )}

      {errorMessage && (
        <div className="max-w-7xl w-full mx-auto px-4 sm:px-6 lg:px-8 mt-4">
          <div className="p-3 bg-rose-500/10 border border-rose-500/30 rounded-2xl flex items-center justify-between text-xs text-rose-300">
            <span>{errorMessage}</span>
            <button
              type="button"
              onClick={() => setErrorMessage(null)}
              className="text-rose-400 hover:text-rose-200 text-xs font-bold px-2 py-0.5"
            >
              ✕
            </button>
          </div>
        </div>
      )}

      {loadError && activeTab !== 'settings' && (
        <div className="max-w-7xl w-full mx-auto px-4 sm:px-6 lg:px-8 mt-4">
          <div role="alert" className="p-3 bg-amber-500/10 border border-amber-500/30 rounded-2xl flex items-center justify-between gap-3 text-xs text-amber-200">
            <span>{loadError}</span>
            <button
              type="button"
              onClick={() => {
                loadUser();
                loadDashboardData();
              }}
              className="shrink-0 px-3 py-1.5 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 font-bold"
            >
              Tentar de novo
            </button>
          </div>
        </div>
      )}

      <main className="flex-1 max-w-7xl w-full mx-auto p-4 sm:p-6 lg:p-8">
        {/* Aba de Computadores Cadastrados */}
        {activeTab === 'devices' && (
          <DevicesView
            devices={devices}
            groups={groups}
            tags={tags}
            onConnect={askForCode}
            isLoading={isLoadingDashboard}
            onRefresh={loadDashboardData}
            tenant={tenant}
            role={user?.role}
          />
        )}

        {/* Aba de Chamados / Helpdesk */}
        {activeTab === 'helpdesk' && (
          <HelpdeskView
            tickets={tickets}
            onConnectToTicket={askForCode}
            onRefresh={loadDashboardData}
            currentTechName={user?.name || 'Técnico'}
          />
        )}

        {/* Aba de Auditoria Criptográfica (oculta para atendimento e suporte interno) */}
        {activeTab === 'audit' && canViewAudit(user?.role) && <AuditView />}

        {activeTab === 'settings' && user && canManageCompany(user.role) && <SettingsView user={user} />}

        {/* Aba de Conexão Direta Standalone */}
        {activeTab === 'direct' && (
          <div className="max-w-md mx-auto pt-8">
            <ConnectionModal
              initialTargetId={targetId}
              onConnect={handleConnect}
              onClose={() => {
                setErrorMessage(null);
                setActiveTab('devices');
              }}
              isConnecting={false}
              statusText={statusText}
              errorMessage={errorMessage}
            />
          </div>
        )}
      </main>
    </div>
  );
};
