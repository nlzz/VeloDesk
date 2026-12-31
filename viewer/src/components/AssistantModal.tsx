import React, { useEffect, useRef, useState } from 'react';
import { Check, Copy, Loader2, Sparkles, X } from 'lucide-react';
import { AssistReportMessage } from '../protocol/signaling';
import { assistantText } from '../utils/assistant';

const TIMEOUT_MS = 40_000; // o agente desiste em 30 s

interface AssistantModalProps {
  /** Resposta do computador do cliente; `null` enquanto coleta */
  answer: AssistReportMessage | null;
  onClose: () => void;
}

/** Tela e diagnóstico do atendimento, prontos para colar em uma conversa com o Claude. */
export const AssistantModal: React.FC<AssistantModalProps> = ({ answer, onClose }) => {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [router, setRouter] = useState('');
  const [copied, setCopied] = useState<'screen' | 'text' | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (answer) {
      setError(answer.error ?? null);
      return;
    }
    const timer = setTimeout(() => setError('O computador do cliente não respondeu. A versão instalada pode ser antiga.'), TIMEOUT_MS);
    return () => clearTimeout(timer);
  }, [answer]);

  // A imagem é de depois do aviso ao cliente, nunca de antes
  const report = answer?.report;
  useEffect(() => {
    const video = document.querySelector('video');
    const canvas = canvasRef.current;
    if (!report || !video || !canvas) return;
    canvas.width = video.videoWidth;
    canvas.height = video.videoHeight;
    canvas.getContext('2d')?.drawImage(video, 0, 0);
  }, [report]);

  const text = report ? assistantText(report, router) : '';

  const copy = async (what: 'screen' | 'text') => {
    try {
      if (what === 'text') {
        await navigator.clipboard.writeText(text);
      } else {
        const png = new Promise<Blob>((resolve, reject) =>
          canvasRef.current?.toBlob((blob) => (blob ? resolve(blob) : reject(new Error('imagem vazia'))), 'image/png')
        );
        await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })]);
      }
      setCopied(what);
      setError(null);
    } catch (err) {
      console.warn('[Assistente] Falha ao copiar:', err);
      setError('O navegador não deixou copiar. Clique na página e tente de novo.');
    }
  };

  const copyButton = (what: 'screen' | 'text', label: string) => (
    <button
      type="button"
      onClick={() => copy(what)}
      className="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-500 text-xs font-bold text-white shadow flex items-center gap-2"
    >
      {copied === what ? <Check className="w-4 h-4" /> : <Copy className="w-4 h-4" />}
      <span>{copied === what ? 'Copiado' : label}</span>
    </button>
  );

  return (
    <div className="fixed inset-0 z-50 bg-black/75 backdrop-blur-sm flex items-center justify-center p-4">
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="assistant-title"
        className="bg-slate-900 border border-slate-800 rounded-3xl max-w-2xl w-full max-h-[90vh] overflow-y-auto p-6 space-y-4 shadow-2xl select-text"
      >
        <div className="flex items-center justify-between border-b border-slate-800 pb-3">
          <div className="flex items-center gap-2">
            <Sparkles className="w-5 h-5 text-blue-400" />
            <h3 id="assistant-title" className="font-bold text-sm text-slate-100">
              Levar para o Claude
            </h3>
          </div>
          <button type="button" onClick={onClose} aria-label="Fechar" className="p-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white">
            <X className="w-5 h-5" />
          </button>
        </div>

        {error && (
          <p role="alert" className="p-3 bg-rose-500/10 border border-rose-500/30 rounded-xl text-xs text-rose-300">
            {error}
          </p>
        )}

        {!report && !error && (
          <p className="flex items-center gap-2 text-xs text-slate-300">
            <Loader2 className="w-4 h-4 animate-spin text-blue-400" />
            Avisando o cliente e coletando o diagnóstico...
          </p>
        )}

        {report && (
          <>
            <p className="text-xs text-slate-400">
              Copie e cole na conversa, uma parte de cada vez. O cliente foi avisado e o envio está na auditoria.
            </p>

            <canvas ref={canvasRef} aria-label="Tela do cliente" className="max-h-48 max-w-full mx-auto rounded-xl border border-slate-800" />
            {copyButton('screen', '1. Copiar a tela')}

            <label className="block space-y-1.5 text-xs font-semibold text-slate-300">
              <span>Configuração do roteador (opcional)</span>
              <textarea
                id="router-config"
                value={router}
                onChange={(e) => {
                  setRouter(e.target.value);
                  setCopied(null);
                }}
                rows={3}
                spellCheck={false}
                placeholder="No MikroTik, cole aqui o resultado de /export"
                className="w-full bg-slate-950 border border-slate-800 rounded-xl p-3 text-[11px] font-mono font-normal text-slate-200 placeholder-slate-600 focus:outline-none focus:border-blue-500"
              />
            </label>

            <div className="space-y-1.5">
              <p className="text-xs text-slate-400">
                Senhas e chaves saem como <code>[removido]</code>. Confira antes de copiar: uma senha escrita em um comentário pode passar.
              </p>
              <pre
                id="assistant-text"
                className="max-h-56 overflow-auto whitespace-pre-wrap break-words bg-slate-950 border border-slate-800 rounded-xl p-3 text-[11px] text-slate-300"
              >
                {text}
              </pre>
            </div>
            {copyButton('text', '2. Copiar o texto')}
          </>
        )}
      </div>
    </div>
  );
};
