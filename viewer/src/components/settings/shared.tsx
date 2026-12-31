import React, { useState } from 'react';
import { ClientCompany, CompanyLink, SupportButton, UserInfo } from '../../services/api';

export interface SettingsData {
  companies: ClientCompany[];
  buttons: SupportButton[];
  team: UserInfo[];
  links: CompanyLink[];
}

/** Uma mudança por linha: enquanto ela não termina, só aquela linha trava. */
export function useRowAction(reload: () => Promise<void>) {
  const [busy, setBusy] = useState<string[]>([]);
  const [error, setError] = useState<{ row: string; text: string } | null>(null);

  const run = async (row: string, action: () => Promise<unknown>) => {
    setBusy((rows) => [...rows, row]);
    setError(null);
    try {
      await action();
    } catch (err: any) {
      setError({ row, text: err.message });
    }
    // Mesmo com erro: a mudança pode ter valido em parte.
    await reload();
    setBusy((rows) => rows.filter((r) => r !== row));
  };
  return { busy, error, run };
}

export const Section: React.FC<{ title: string; text: string; children: React.ReactNode }> = ({ title, text, children }) => (
  <section className="bg-slate-900 border border-slate-800 rounded-2xl p-4 sm:p-5 space-y-4 text-xs text-slate-300">
    <div className="space-y-1">
      <h2 className="text-sm font-bold text-slate-100">{title}</h2>
      <p className="text-slate-400 leading-relaxed">{text}</p>
    </div>
    {children}
  </section>
);

export const Notice: React.FC<{ kind?: 'error' | 'warning'; children: React.ReactNode }> = ({ kind = 'error', children }) => (
  <p
    role={kind === 'error' ? 'alert' : 'note'}
    className={`p-3 rounded-xl border leading-relaxed ${
      kind === 'error' ? 'bg-rose-500/10 border-rose-500/30 text-rose-300' : 'bg-amber-500/10 border-amber-500/30 text-amber-200'
    }`}
  >
    {children}
  </p>
);

export const fieldClass =
  'w-full bg-slate-950 border border-slate-700 rounded-xl px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-blue-500 disabled:opacity-50';
export const buttonClass =
  'px-3 py-1.5 rounded-lg font-semibold bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 transition disabled:opacity-50';
