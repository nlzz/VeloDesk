import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api, UserInfo } from '../../services/api';
import { normalizeRole } from '../../utils/roles';
import { CompaniesSection } from './CompaniesSection';
import { GrantSection } from './GrantSection';
import { buttonClass, Notice, SettingsData } from './shared';
import { TeamSection } from './TeamSection';

/** Empresas, equipe e liberação do master. O master com liberação vê a equipe, mas não mexe nela. */
export const SettingsView: React.FC<{ user: UserInfo }> = ({ user }) => {
  const isManager = normalizeRole(user.role) === 'COMPANY_ADMIN';
  const [data, setData] = useState<SettingsData | null>(null);
  const [error, setError] = useState<string | null>(null);

  const lastLoad = useRef(0);

  const load = useCallback(async () => {
    const mine = ++lastLoad.current;
    try {
      const [companies, buttons, team, links] = await Promise.all([
        api.listClientCompanies(),
        api.listSupportButtons(),
        api.listTeam(),
        api.listCompanyLinks(),
      ]);
      if (mine !== lastLoad.current) return; // uma carga mais nova já está a caminho
      const byName = (a: { name?: string }, b: { name?: string }) => (a.name ?? '').localeCompare(b.name ?? '', 'pt-BR');
      setData({ companies: companies.sort(byName), buttons, team: team.sort(byName), links });
      setError(null);
    } catch (err: any) {
      if (mine === lastLoad.current) setError(err.message);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="space-y-4 max-w-4xl mx-auto">
      {error && (
        <div className="flex items-center gap-3 text-xs">
          <div className="flex-1">
            <Notice>{error}</Notice>
          </div>
          <button type="button" onClick={load} className={buttonClass}>
            Tentar de novo
          </button>
        </div>
      )}
      {!data && !error && <p className="text-xs text-slate-400">Carregando as configurações...</p>}
      {data && (
        <>
          <CompaniesSection data={data} reload={load} />
          <TeamSection data={data} reload={load} me={user.id} canWrite={isManager} />
          {isManager && <GrantSection />}
        </>
      )}
    </div>
  );
};
