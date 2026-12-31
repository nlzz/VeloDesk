import React, { useEffect, useState } from 'react';
import { LifeBuoy } from 'lucide-react';
import { api, SupportButton } from '../../services/api';

/** Escolhe em quais empresas o programa do cliente mostra o botão "Chamar o suporte". */
export const SupportButtonModal: React.FC<{ onClose: () => void }> = ({ onClose }) => {
  const [companies, setCompanies] = useState<SupportButton[] | null>(null);
  const [saving, setSaving] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    api
      .listSupportButtons()
      .then(setCompanies)
      .catch((err) => setError(err.message || 'Erro ao carregar as empresas.'));
  }, []);

  const handleToggle = async (company: SupportButton) => {
    const changed = { ...company, enabled: !company.enabled };
    setSaving(company.client_company_id);
    setError(null);
    try {
      await api.setSupportButton(changed);
      setCompanies((prev) => prev?.map((c) => (c === company ? changed : c)) ?? null);
    } catch (err: any) {
      setError(err.message || 'Erro ao salvar a opção.');
    } finally {
      setSaving(null);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-slate-950/80 backdrop-blur-sm animate-fadeIn">
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="support-button-title"
        className="bg-slate-900 border border-slate-800 rounded-3xl max-w-lg w-full p-6 shadow-2xl space-y-4 max-h-[90vh] overflow-y-auto"
      >
        <div className="flex items-center justify-between border-b border-slate-800 pb-3">
          <h2 id="support-button-title" className="text-sm font-bold text-slate-100 flex items-center gap-2">
            <LifeBuoy className="w-4 h-4 text-blue-400" />
            Quem pode chamar o suporte
          </h2>
          <button type="button" onClick={onClose} aria-label="Fechar" className="text-slate-500 hover:text-slate-300 text-sm">
            ✕
          </button>
        </div>

        <p className="text-xs text-slate-400">
          Desmarque as empresas que já têm canal próprio. O botão "Chamar o suporte" some na hora dos computadores delas; o
          acesso com permissão e código continua igual.
        </p>

        {error && (
          <p role="alert" className="p-3 bg-red-500/10 border border-red-500/30 rounded-xl text-red-400 text-xs">
            {error}
          </p>
        )}
        {!companies && !error && <p className="text-xs text-slate-500">Carregando empresas...</p>}

        <div className="space-y-2">
          {companies?.map((company) => (
            <label
              key={company.client_company_id}
              className="flex items-center gap-3 p-3 bg-slate-950 border border-slate-800 rounded-xl text-xs text-slate-200 cursor-pointer"
            >
              <input
                type="checkbox"
                checked={company.enabled}
                disabled={saving !== null}
                onChange={() => handleToggle(company)}
                className="w-4 h-4 shrink-0 accent-blue-600"
              />
              {company.name || 'Computadores internos da minha empresa'}
            </label>
          ))}
        </div>
      </div>
    </div>
  );
};
