import React, { useCallback, useEffect, useState } from 'react';
import { Shield, X } from 'lucide-react';
import { api, SupportGrant } from '../../services/api';

/** O administrador da empresa libera, por tempo limitado, o usuário master da plataforma. */
export const GrantModal: React.FC<{ onClose: () => void }> = ({ onClose }) => {
  const [grants, setGrants] = useState<SupportGrant[]>([]);
  const [email, setEmail] = useState('');
  const [reason, setReason] = useState('');
  const [minutes, setMinutes] = useState(60);
  const [error, setError] = useState<string | null>(null);
  const [isSubmitting, setIsSubmitting] = useState(false);

  const load = useCallback(async () => setGrants(await api.listSupportGrants()), []);

  const run = async (action: () => Promise<unknown>) => {
    setIsSubmitting(true);
    setError(null);
    try {
      await action();
      await load();
    } catch (err: any) {
      setError(err.message || 'Não foi possível concluir.');
    } finally {
      setIsSubmitting(false);
    }
  };

  useEffect(() => {
    load().catch((err) => setError(err.message || 'Erro ao carregar as liberações.'));
  }, [load]);

  const field =
    'w-full bg-slate-950 border border-slate-800 rounded-xl px-3 py-2.5 text-xs text-slate-100 placeholder-slate-600 focus:outline-none focus:border-blue-500';

  return (
    <div className="fixed inset-0 z-50 bg-black/75 backdrop-blur-sm flex items-center justify-center p-4">
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="grant-title"
        className="bg-slate-900 border border-slate-800 rounded-3xl max-w-md w-full p-6 space-y-4 shadow-2xl"
      >
        <div className="flex items-center justify-between border-b border-slate-800 pb-3">
          <div className="flex items-center gap-2">
            <Shield className="w-5 h-5 text-amber-400" />
            <h3 id="grant-title" className="font-bold text-sm text-slate-100">
              Liberar o suporte master
            </h3>
          </div>
          <button type="button" onClick={onClose} aria-label="Fechar" className="p-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white">
            <X className="w-5 h-5" />
          </button>
        </div>

        <p className="text-xs text-slate-400">
          Enquanto durar a liberação, o usuário master da plataforma vê os computadores desta empresa e pode pedir acesso a eles.
          Cada acesso ainda depende do código do cliente e fica na auditoria.
        </p>

        {error && (
          <p role="alert" className="p-3 bg-rose-500/10 border border-rose-500/30 rounded-xl text-xs text-rose-300">
            {error}
          </p>
        )}

        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            run(() => api.createSupportGrant(email, reason, minutes));
          }}
        >
          <label className="block space-y-1.5 text-xs font-semibold text-slate-300">
            <span>E-mail do usuário master</span>
            <input id="grant-email" type="email" required value={email} onChange={(e) => setEmail(e.target.value)} className={field} />
          </label>
          <label className="block space-y-1.5 text-xs font-semibold text-slate-300">
            <span>Motivo</span>
            <input id="grant-reason" required maxLength={200} value={reason} onChange={(e) => setReason(e.target.value)} className={field} />
          </label>
          <label className="block space-y-1.5 text-xs font-semibold text-slate-300">
            <span>Duração</span>
            <select value={minutes} onChange={(e) => setMinutes(Number(e.target.value))} className={field}>
              <option value={60}>1 hora</option>
              <option value={120}>2 horas</option>
              <option value={240}>4 horas</option>
            </select>
          </label>
          <button
            type="submit"
            disabled={isSubmitting}
            className="w-full py-2.5 rounded-xl bg-blue-600 hover:bg-blue-500 disabled:opacity-40 text-xs font-bold text-white shadow"
          >
            Liberar
          </button>
        </form>

        {grants.map((grant) => (
          <div key={grant.id} className="flex items-center justify-between gap-3 bg-slate-800/60 border border-slate-700/60 rounded-xl p-3 text-xs">
            <div className="min-w-0">
              <div className="font-semibold text-slate-100 truncate">{grant.reason}</div>
              <div className="text-slate-400">
                Até {new Date(grant.expires_at).toLocaleTimeString('pt-BR', { hour: '2-digit', minute: '2-digit' })}
              </div>
            </div>
            <button
              type="button"
              disabled={isSubmitting}
              onClick={() => run(() => api.revokeSupportGrant(grant.id))}
              className="px-3 py-1.5 rounded-lg bg-rose-500/20 hover:bg-rose-500/30 text-rose-300 border border-rose-500/30 font-semibold"
            >
              Revogar
            </button>
          </div>
        ))}
      </div>
    </div>
  );
};
