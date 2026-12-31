import React, { useState } from 'react';
import { api, ClientCompany } from '../../services/api';
import { activeTechnicians } from '../../utils/settings';
import { ConfirmDialog, Question } from '../ConfirmDialog';
import { buttonClass, fieldClass, Notice, Section, SettingsData, useRowAction } from './shared';

export const CompaniesSection: React.FC<{ data: SettingsData; reload: () => Promise<void> }> = ({ data, reload }) => {
  const { busy, error, run } = useRowAction(reload);
  const [question, setQuestion] = useState<Question | null>(null);
  const [renaming, setRenaming] = useState<{ id: string; name: string } | null>(null);

  const suspend = (company: ClientCompany) =>
    setQuestion({
      title: `Suspender ${company.name}?`,
      text: 'Ninguém consegue abrir atendimento, chamado ou link novo para esta empresa, e o botão de suporte some dos computadores dela. O atendimento em andamento termina normalmente.',
      action: 'Suspender',
      onConfirm: () => run(company.id, () => api.updateClientCompany(company.id, { status: 'SUSPENDED' })),
    });

  const rename = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!renaming) return;
    const { id, name } = renaming;
    await run(id, async () => {
      await api.updateClientCompany(id, { name });
      setRenaming(null);
    });
  };

  // Os computadores internos vêm primeiro; o servidor os devolve sem nome.
  const rows = [...data.buttons].sort((a, b) => Number(!!a.name) - Number(!!b.name) || (a.name ?? '').localeCompare(b.name ?? '', 'pt-BR'));

  return (
    <Section
      title="Empresas e computadores"
      text='Desmarque o botão "Chamar o suporte" das empresas que já têm canal próprio: ele some na hora dos computadores delas. O acesso com permissão e código continua igual.'
    >
      <ul className="divide-y divide-slate-800">
        {rows.map((button) => {
          const company = data.companies.find((c) => c.id === button.client_company_id);
          const isBusy = busy.includes(button.client_company_id);
          const isSuspended = company?.status === 'SUSPENDED';
          const name = button.name || 'Computadores internos da minha empresa';
          const technicians = company && activeTechnicians(company.id, data.team, data.links);
          return (
            <li key={button.client_company_id} className="py-3 first:pt-0 last:pb-0 space-y-2">
              {renaming && renaming.id === company?.id ? (
                <form onSubmit={rename} className="flex flex-wrap gap-2">
                  <input
                    autoFocus
                    required
                    maxLength={120}
                    aria-label={`Novo nome de ${company.name}`}
                    value={renaming.name}
                    disabled={isBusy}
                    onChange={(e) => setRenaming({ ...renaming, name: e.target.value })}
                    className={`${fieldClass} flex-1 min-w-40`}
                  />
                  <button type="submit" disabled={isBusy} className={buttonClass}>
                    Salvar nome
                  </button>
                  <button type="button" onClick={() => setRenaming(null)} className={buttonClass}>
                    Cancelar
                  </button>
                </form>
              ) : (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="flex-1 min-w-40 font-semibold text-slate-100 break-words">
                    {name}
                    {isSuspended && <span className="ml-2 text-amber-300">Suspensa</span>}
                  </span>
                  {company && (
                    <div className="flex gap-2">
                      <button type="button" aria-label={`Renomear ${name}`} disabled={isBusy} onClick={() => setRenaming({ id: company.id, name })} className={buttonClass}>
                        Renomear
                      </button>
                      <button
                        type="button"
                        aria-label={`${isSuspended ? 'Reativar' : 'Suspender'} ${name}`}
                        disabled={isBusy}
                        onClick={() =>
                          isSuspended ? run(company.id, () => api.updateClientCompany(company.id, { status: 'ACTIVE' })) : suspend(company)
                        }
                        className={buttonClass}
                      >
                        {isSuspended ? 'Reativar' : 'Suspender'}
                      </button>
                    </div>
                  )}
                </div>
              )}
              {error?.row === button.client_company_id && <Notice>{error.text}</Notice>}
              <label className="flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  aria-label={`Mostrar o botão "Chamar o suporte": ${name}`}
                  checked={button.enabled}
                  disabled={isBusy}
                  onChange={() => run(button.client_company_id, () => api.setSupportButton({ ...button, enabled: !button.enabled }))}
                  className="w-4 h-4 shrink-0 accent-blue-600"
                />
                Mostrar o botão "Chamar o suporte"
                {isSuspended && button.enabled && <span className="text-slate-400">(volta a aparecer quando a empresa for reativada)</span>}
              </label>
              {technicians &&
                (technicians.length > 0 ? (
                  <p className="text-slate-400">Técnicos: {technicians.map((t) => t.name).join(', ')}</p>
                ) : (
                  <p className="text-amber-200">Sem técnico: só o gerente vê os chamados desta empresa.</p>
                ))}
            </li>
          );
        })}
      </ul>
      {data.companies.length === 0 && (
        <p className="text-slate-400">As empresas que você atende aparecem aqui. Para incluir uma, use "Conectar computador" em Dispositivos.</p>
      )}
      {question && <ConfirmDialog question={question} onClose={() => setQuestion(null)} />}
    </Section>
  );
};
