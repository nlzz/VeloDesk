import React, { useEffect, useState } from 'react';
import { Check, Copy, Download } from 'lucide-react';
import { api, ClientCompany, TenantInfo } from '../../services/api';
import { enrollmentLink, slugify } from '../../utils/enrollment';
import { normalizeRole } from '../../utils/roles';

const NEW_COMPANY = 'new';
const INTERNAL = 'internal';

interface EnrollmentModalProps {
  tenant?: TenantInfo | null;
  role?: string;
  onClose: () => void;
}

/** Gera o link que cadastra um computador na empresa-cliente escolhida. */
export const EnrollmentModal: React.FC<EnrollmentModalProps> = ({ tenant, role, onClose }) => {
  const isAdmin = normalizeRole(role) === 'COMPANY_ADMIN';
  const [companies, setCompanies] = useState<ClientCompany[] | null>(null);
  const [owner, setOwner] = useState('');
  const [newName, setNewName] = useState('');
  const [link, setLink] = useState<{ url: string; expiresAt: string } | null>(null);
  const [copied, setCopied] = useState(false);
  const [isNewCompany, setIsNewCompany] = useState(false);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    api
      .listClientCompanies()
      .then((list) => {
        const active = list.filter((c) => c.status !== 'SUSPENDED');
        setCompanies(active);
        setOwner(active[0]?.id ?? (isAdmin ? NEW_COMPANY : ''));
      })
      .catch((err) => setError(err.message || 'Erro ao carregar empresas-clientes.'));
  }, [isAdmin]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setIsSubmitting(true);
    setError(null);
    try {
      let companyId = owner === INTERNAL ? undefined : owner;
      if (owner === NEW_COMPANY) {
        const created = await api.createClientCompany(newName.trim(), slugify(newName));
        setCompanies((prev) => [...(prev ?? []), created]);
        setOwner(created.id);
        setIsNewCompany(true);
        companyId = created.id;
      }
      const { token, expires_at } = await api.createEnrollmentLink(companyId);
      setLink({ url: enrollmentLink(window.location.origin, token), expiresAt: expires_at });
    } catch (err: any) {
      setError(err.message || 'Erro ao gerar o link.');
    } finally {
      setIsSubmitting(false);
    }
  };

  const handleCopy = async () => {
    if (!link) return;
    try {
      await navigator.clipboard.writeText(link.url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2500);
    } catch {
      setError('Não foi possível copiar. Selecione o link e copie manualmente.');
    }
  };

  const fieldClass =
    'w-full bg-slate-950 border border-slate-800 rounded-xl px-3 py-2.5 text-xs text-slate-200 focus:outline-none focus:border-blue-500';

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-slate-950/80 backdrop-blur-sm animate-fadeIn">
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="enrollment-title"
        className="bg-slate-900 border border-slate-800 rounded-3xl max-w-lg w-full p-6 shadow-2xl space-y-4 max-h-[90vh] overflow-y-auto"
      >
        <div className="flex items-center justify-between border-b border-slate-800 pb-3">
          <h2 id="enrollment-title" className="text-sm font-bold text-slate-100 flex items-center gap-2">
            <Download className="w-4 h-4 text-blue-400" />
            Conectar computador
          </h2>
          <button type="button" onClick={onClose} aria-label="Fechar" className="text-slate-500 hover:text-slate-300 text-sm">
            ✕
          </button>
        </div>

        {error && (
          <p role="alert" className="p-3 bg-red-500/10 border border-red-500/30 rounded-xl text-red-400 text-xs">
            {error}
          </p>
        )}

        {link ? (
          <div className="space-y-3 text-xs text-slate-300">
            <p>Envie este link para quem está no computador. A pessoa abre o arquivo, clica em Instalar e responde Sim ao Windows.</p>
            <input
              readOnly
              aria-label="Link de cadastro"
              value={link.url}
              onFocus={(e) => e.target.select()}
              className={`${fieldClass} font-mono`}
            />
            <p className="text-slate-400">
              Válido até {new Date(link.expiresAt).toLocaleString('pt-BR')}. O arquivo não pode ser renomeado. Quem tiver o
              link pode cadastrar computadores nesta empresa.
            </p>
            {isNewCompany && (
              <p className="text-amber-200">
                Sem técnico: só o gerente vê os chamados desta empresa. Marque quem vai atendê-la em Configurações, na parte Equipe.
              </p>
            )}
            <div className="pt-2 flex justify-end gap-2 border-t border-slate-800">
              <button
                type="button"
                onClick={onClose}
                className="px-4 py-2 rounded-xl text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition"
              >
                Concluir
              </button>
              <button
                type="button"
                onClick={handleCopy}
                className="px-5 py-2 bg-blue-600 hover:bg-blue-500 text-white font-bold rounded-xl transition flex items-center gap-2"
              >
                {copied ? <Check className="w-4 h-4" /> : <Copy className="w-4 h-4" />}
                {copied ? 'Copiado' : 'Copiar link'}
              </button>
            </div>
          </div>
        ) : companies?.length === 0 && !isAdmin ? (
          <p className="text-xs text-slate-300">
            Você ainda não atende nenhuma empresa. Peça ao gerente para incluir uma na sua carteira.
          </p>
        ) : (
          <form onSubmit={handleSubmit} className="space-y-3 text-xs">
            <label className="block space-y-1.5 text-slate-300">
              <span>De quem é o computador?</span>
              <select
                value={owner}
                onChange={(e) => setOwner(e.target.value)}
                disabled={!companies}
                className={fieldClass}
              >
                {companies?.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
                {isAdmin && <option value={NEW_COMPANY}>Nova empresa-cliente…</option>}
                {isAdmin && <option value={INTERNAL}>Computador interno de {tenant?.name || 'nossa empresa'}</option>}
              </select>
            </label>
            {owner === INTERNAL && (
              <p className="text-amber-200">
                Só para computadores da sua própria empresa. Os de clientes precisam estar na empresa deles, e isso não muda depois do cadastro.
              </p>
            )}
            {owner === NEW_COMPANY && (
              <label className="block space-y-1.5 text-slate-300">
                <span>Nome da empresa-cliente</span>
                <input value={newName} onChange={(e) => setNewName(e.target.value)} maxLength={120} className={fieldClass} />
              </label>
            )}
            <div className="pt-2 flex justify-end gap-2 border-t border-slate-800">
              <button
                type="button"
                onClick={onClose}
                className="px-4 py-2 rounded-xl text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition"
              >
                Cancelar
              </button>
              <button
                type="submit"
                disabled={isSubmitting || !owner || (owner === NEW_COMPANY && !slugify(newName))}
                className="px-5 py-2 bg-blue-600 hover:bg-blue-500 text-white font-bold rounded-xl transition disabled:opacity-50"
              >
                {isSubmitting ? 'Gerando...' : 'Gerar link'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
};
