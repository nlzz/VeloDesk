import React, { useCallback, useEffect, useState } from 'react';
import { api, SupportGrant } from '../../services/api';
import { buttonClass, fieldClass, Notice, Section } from './shared';

/** O administrador da empresa libera, por tempo limitado, o usuário master da plataforma. */
export const GrantSection: React.FC = () => {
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

  return (
    <Section
      title="Suporte master"
      text="Enquanto durar a liberação, o usuário master da plataforma vê os computadores desta empresa e pode pedir acesso a eles. Cada acesso ainda depende do código do cliente e fica na auditoria."
    >
      {error && <Notice>{error}</Notice>}
      <form
        className="grid gap-3 sm:grid-cols-3 sm:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          run(() => api.createSupportGrant(email, reason, minutes));
        }}
      >
        <label className="block space-y-1.5 font-semibold">
          <span>E-mail do usuário master</span>
          <input id="grant-email" type="email" required value={email} onChange={(e) => setEmail(e.target.value)} className={fieldClass} />
        </label>
        <label className="block space-y-1.5 font-semibold">
          <span>Motivo</span>
          <input id="grant-reason" required maxLength={200} value={reason} onChange={(e) => setReason(e.target.value)} className={fieldClass} />
        </label>
        <label className="block space-y-1.5 font-semibold">
          <span>Duração</span>
          <select value={minutes} onChange={(e) => setMinutes(Number(e.target.value))} className={fieldClass}>
            <option value={60}>1 hora</option>
            <option value={120}>2 horas</option>
            <option value={240}>4 horas</option>
          </select>
        </label>
        <button
          type="submit"
          disabled={isSubmitting}
          className="sm:col-span-3 sm:justify-self-end px-5 py-2 rounded-xl bg-blue-600 hover:bg-blue-500 disabled:opacity-50 font-bold text-white transition"
        >
          Liberar
        </button>
      </form>

      {grants.map((grant) => (
        <div key={grant.id} className="flex items-center justify-between gap-3 border-t border-slate-800 pt-3">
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
            className={buttonClass}
          >
            Revogar
          </button>
        </div>
      ))}
      <p className="text-slate-400">Revogar encerra na hora o que o master estiver fazendo aqui.</p>
    </Section>
  );
};
