import React, { useState } from 'react';
import { api, UserInfo } from '../../services/api';
import { normalizeRole, roleLabel } from '../../utils/roles';
import { accessState, readyManagers } from '../../utils/settings';
import { ConfirmDialog, Question } from '../ConfirmDialog';
import { ProvisionalPassword } from '../ProvisionalPassword';
import { buttonClass, fieldClass, Notice, Section, SettingsData, useRowAction } from './shared';

const TEAM_ROLES = ['SUPPORT_AGENT', 'INTERNAL_IT_SUPPORT', 'CORPORATE_AUDITOR', 'COMPANY_ADMIN'];
const ROLE_HINTS: Record<string, string> = {
  SUPPORT_AGENT: 'Atende só as empresas que você marcar.',
  INTERNAL_IT_SUPPORT: 'Atende só os computadores internos da sua empresa.',
  CORPORATE_AUDITOR: 'Lê a auditoria e não acessa computadores.',
  COMPANY_ADMIN: 'Faz tudo o que você faz, inclusive nesta página.',
};
const NEW_ROW = 'novo';
const EMPTY = { name: '', email: '', role: 'SUPPORT_AGENT' };
const CUT = 'Quem estiver usando esta conta sai na hora, e o atendimento em andamento termina.';

interface TeamSectionProps {
  data: SettingsData;
  reload: () => Promise<void>;
  me: string;
  canWrite: boolean;
}

export const TeamSection: React.FC<TeamSectionProps> = ({ data, reload, me, canWrite }) => {
  const { busy, error, run } = useRowAction(reload);
  const [question, setQuestion] = useState<Question | null>(null);
  const [form, setForm] = useState(EMPTY);
  const [provisional, setProvisional] = useState<{ name: string; email: string; password: string } | null>(null);
  const [picking, setPicking] = useState<string | null>(null);
  const ready = readyManagers(data.team);

  const create = (e: React.FormEvent) => {
    e.preventDefault();
    run(NEW_ROW, async () => {
      const created = await api.createTeamMember(form);
      setForm(EMPTY);
      setProvisional({ name: created.name, email: created.email, password: created.provisional_password });
      if (normalizeRole(created.role) === 'SUPPORT_AGENT') setPicking(created.id);
    });
  };

  const change = (user: UserInfo, what: Parameters<typeof api.changeTeamMember>[1]) =>
    run(user.id, async () => {
      const res = await api.changeTeamMember(user.id, what);
      if (res.provisional_password) setProvisional({ name: user.name, email: user.email, password: res.provisional_password });
      if (res.warning) throw new Error(res.warning);
    });

  const ask = (user: UserInfo, title: string, action: string, what: Parameters<typeof change>[1], extra = '') =>
    setQuestion({ title, action, text: `${CUT}${extra}`, onConfirm: () => change(user, what) });

  return (
    <Section title="Equipe" text="Quem trabalha na sua empresa. As mudanças valem na hora e ficam na auditoria com o nome de quem fez.">
      {canWrite && ready.length === 1 && (
        <Notice kind="warning">
          Só {ready[0].name} pode cuidar desta empresa. Cadastre outro gerente: se esta senha se perder, só o suporte da plataforma consegue
          redefini-la.
        </Notice>
      )}

      {canWrite && (
        <form onSubmit={create} className="space-y-2 bg-slate-950/60 border border-slate-800 rounded-xl p-3">
          <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto_auto]">
            <input
              required
              aria-label="Nome da pessoa"
              placeholder="Nome"
              maxLength={120}
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
              className={fieldClass}
            />
            <input
              required
              type="email"
              aria-label="E-mail da pessoa"
              placeholder="E-mail"
              value={form.email}
              onChange={(e) => setForm({ ...form, email: e.target.value })}
              className={fieldClass}
            />
            <select aria-label="Papel da pessoa" value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })} className={fieldClass}>
              {TEAM_ROLES.map((role) => (
                <option key={role} value={role}>
                  {roleLabel(role)}
                </option>
              ))}
            </select>
            <button
              type="submit"
              disabled={busy.includes(NEW_ROW)}
              className="px-4 py-2 bg-blue-600 hover:bg-blue-500 text-white font-bold rounded-xl transition disabled:opacity-50"
            >
              Criar acesso
            </button>
          </div>
          <p className="text-slate-400">{ROLE_HINTS[form.role]} O sistema cria uma senha provisória para você enviar.</p>
          {error?.row === NEW_ROW && <Notice>{error.text}</Notice>}
        </form>
      )}

      <ul className="divide-y divide-slate-800">
        {data.team.map((user) => {
          const role = normalizeRole(user.role);
          const state = accessState(user);
          const isBusy = busy.includes(user.id);
          const isBlocked = state === 'Bloqueado';
          const companies = data.links.filter((l) => l.user_id === user.id).length;
          return (
            <li key={user.id} className="py-3 first:pt-0 last:pb-0 space-y-3">
              <div className="flex flex-wrap items-center gap-2">
                <div className="flex-1 min-w-40">
                  <p className="font-semibold text-slate-100 break-words">
                    {user.name}
                    {user.id === me && <span className="ml-1 font-normal text-slate-400">(você)</span>}
                  </p>
                  <p className="text-slate-400 break-all select-text">{user.email}</p>
                  <p className={isBlocked ? 'text-rose-300' : state === 'Ativo' ? 'text-slate-400' : 'text-amber-200'}>
                    {roleLabel(user.role)} · {state}
                  </p>
                </div>
                {canWrite && user.id !== me && (
                  <>
                    {role === 'SUPPORT_AGENT' && !isBlocked && (
                      <button
                        type="button"
                        aria-label={`Empresas (${companies}) de ${user.name}`}
                        aria-expanded={picking === user.id}
                        onClick={() => setPicking(picking === user.id ? null : user.id)}
                        className={buttonClass}
                      >
                        Empresas ({companies})
                      </button>
                    )}
                    <select
                      aria-label={`Papel de ${user.name}`}
                      value={role}
                      disabled={isBusy}
                      onChange={(e) => {
                        const next = e.target.value;
                        ask(
                          user,
                          `Mudar ${user.name} para ${roleLabel(next)}?`,
                          'Mudar papel',
                          { role: next },
                          role === 'SUPPORT_AGENT' && companies > 0 ? ' As empresas marcadas para esta pessoa são desmarcadas.' : ''
                        );
                      }}
                      className="bg-slate-800 border border-slate-700 rounded-lg px-2 py-1.5 text-slate-200 font-semibold disabled:opacity-50"
                    >
                      {TEAM_ROLES.map((r) => (
                        <option key={r} value={r}>
                          {roleLabel(r)}
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      aria-label={`Redefinir senha de ${user.name}`}
                      disabled={isBusy}
                      onClick={() => ask(user, `Redefinir a senha de ${user.name}?`, 'Redefinir senha', { reset_password: true })}
                      className={buttonClass}
                    >
                      Redefinir senha
                    </button>
                    <button
                      type="button"
                      aria-label={`${isBlocked ? 'Desbloquear' : 'Bloquear'} ${user.name}`}
                      disabled={isBusy}
                      onClick={() =>
                        isBlocked ? change(user, { status: 'ACTIVE' }) : ask(user, `Bloquear ${user.name}?`, 'Bloquear', { status: 'BLOCKED' })
                      }
                      className={buttonClass}
                    >
                      {isBlocked ? 'Desbloquear' : 'Bloquear'}
                    </button>
                  </>
                )}
              </div>
              {error?.row.startsWith(user.id) && <Notice>{error.text}</Notice>}
              {canWrite && picking === user.id && role === 'SUPPORT_AGENT' && (
                <CompanyPicker user={user} data={data} busy={busy} run={run} />
              )}
            </li>
          );
        })}
      </ul>

      {question && <ConfirmDialog question={question} onClose={() => setQuestion(null)} />}
      {provisional && <ProvisionalPassword {...provisional} onClose={() => setProvisional(null)} />}
    </Section>
  );
};

type RowAction = ReturnType<typeof useRowAction>;

const CompanyPicker: React.FC<{ user: UserInfo; data: SettingsData } & Pick<RowAction, 'busy' | 'run'>> = ({ user, data, busy, run }) => {
  const linkTo = (companyId: string) => data.links.find((l) => l.user_id === user.id && l.client_company_id === companyId);
  const missing = data.companies.filter((c) => !linkTo(c.id));
  const allRow = `${user.id}:todas`;
  const isMarkingAll = busy.includes(allRow);

  const markAll = () =>
    run(allRow, async () => {
      let done = 0;
      try {
        for (const company of missing) {
          await api.linkCompany(user.id, company.id);
          done++;
        }
      } catch (err: any) {
        throw new Error(`Marcadas ${done} de ${missing.length} empresas. ${err.message}`);
      }
    });

  if (data.companies.length === 0) return <p className="text-slate-400">Ainda não há empresas para {user.name} atender.</p>;
  return (
    <fieldset className="bg-slate-950/60 border border-slate-800 rounded-xl p-3 space-y-2">
      <legend className="px-1 font-semibold text-slate-200">Empresas que {user.name} atende</legend>
      <div className="max-h-64 overflow-y-auto grid gap-2 sm:grid-cols-2">
        {data.companies.map((company) => {
          const link = linkTo(company.id);
          const row = `${user.id}:${company.id}`;
          return (
            <label key={company.id} className="flex items-center gap-2 cursor-pointer min-w-0">
              <input
                type="checkbox"
                checked={!!link}
                disabled={isMarkingAll || busy.includes(row)}
                onChange={() => run(row, () => (link ? api.unlinkCompany(link.id) : api.linkCompany(user.id, company.id)))}
                className="w-4 h-4 shrink-0 accent-blue-600"
              />
              <span className="truncate">{company.name}</span>
              {company.status === 'SUSPENDED' && <span className="text-amber-300">Suspensa</span>}
            </label>
          );
        })}
      </div>
      {missing.length > 1 && (
        <button type="button" disabled={isMarkingAll} onClick={markAll} className={buttonClass}>
          {isMarkingAll ? 'Marcando...' : `Marcar todas (${missing.length})`}
        </button>
      )}
      <p className="text-slate-400">Desmarcar vale para o próximo atendimento; o que está em andamento termina.</p>
    </fieldset>
  );
};
