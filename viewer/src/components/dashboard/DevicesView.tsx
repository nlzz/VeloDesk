import React, { useState, useMemo } from 'react';
import {
  Search,
  Monitor,
  Play,
  Tag as TagIcon,
  Folder,
  FolderPlus,
  Download,
  Laptop,
} from 'lucide-react';
import { RemoteDevice, DeviceGroup, DeviceTag, TenantInfo } from '../../services/api';
import { DeviceActionModals } from './DeviceActionModals';
import { EnrollmentModal } from './EnrollmentModal';
import { deviceState, groupByCompany } from '../../utils/devices';
import { canEnrollDevices, normalizeRole } from '../../utils/roles';

/** Cada estado tem cor, forma e texto: só a cor não serve para quem não a distingue. */
const LOOKS = {
  on: { dot: 'bg-emerald-500 border-emerald-500', text: 'text-emerald-400' },
  busy: { dot: 'bg-amber-400 border-slate-900 ring-2 ring-amber-400', text: 'text-amber-300' },
  off: { dot: 'border-slate-500', text: 'text-slate-400' },
  lost: { dot: 'border-dashed border-slate-500', text: 'text-slate-400' },
};

const countOn = (on: number, total: number) => `${on} ${on === 1 ? 'ligado' : 'ligados'} de ${total}`;

interface DevicesViewProps {
  devices: RemoteDevice[];
  groups: DeviceGroup[];
  tags: DeviceTag[];
  onConnect: (agentId: string) => void;
  isLoading: boolean;
  /** Hora da última lista recebida; null enquanto nenhuma chegou. */
  freshAt: Date | null;
  /** A última busca falhou: o que está na tela pode não valer mais. */
  isStale: boolean;
  onRefresh?: () => void;
  tenant?: TenantInfo | null;
  role?: string;
}

export const DevicesView: React.FC<DevicesViewProps> = ({
  devices,
  groups,
  tags,
  onConnect,
  isLoading,
  freshAt,
  isStale,
  onRefresh,
  tenant,
  role,
}) => {
  const [query, setQuery] = useState('');
  const [selectedGroup, setSelectedGroup] = useState<string>('all');
  const [selectedTag, setSelectedTag] = useState<string>('all');

  // Estados de Modais Rápidos
  const [isNewGroupOpen, setIsNewGroupOpen] = useState(false);
  const [isNewTagOpen, setIsNewTagOpen] = useState(false);
  const [isEnrollmentOpen, setIsEnrollmentOpen] = useState(false);
  const canEnroll = canEnrollDevices(role);
  const isTechnician = normalizeRole(role) === 'SUPPORT_AGENT';

  const companies = useMemo(() => {
    const chosen = devices.filter((d) => {
      if (selectedGroup !== 'all' && d.group_id !== selectedGroup) {
        return false;
      }
      if (selectedTag !== 'all') {
        const hasTag = d.tags?.some((t) => t.id === selectedTag);
        if (!hasTag) return false;
      }
      return true;
    });
    return groupByCompany(chosen, query, tenant?.name ?? 'Computadores internos');
  }, [devices, selectedGroup, selectedTag, query, tenant?.name]);

  return (
    <div className="space-y-4">
      {/* ========================================================================= */}
      {/* 1. BARRA DE AÇÕES RÁPIDAS EM DESTAQUE */}
      {/* ========================================================================= */}
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-3 bg-slate-900 border border-slate-800 rounded-2xl p-4 shadow-sm">
        <div className="flex items-center gap-3">
          <div className="w-9 h-9 rounded-xl bg-blue-500/10 border border-blue-500/20 flex items-center justify-center text-blue-400 shadow-sm">
            <Laptop className="w-5 h-5" />
          </div>
          <div>
            <h2 className="text-sm font-bold text-slate-100 flex items-center gap-2">
              Gestão de Computadores
              {tenant?.name && (
                <span className="text-[11px] font-semibold text-slate-400 bg-slate-800 px-2 py-0.5 rounded-md border border-slate-700/60">
                  {tenant.name}
                </span>
              )}
            </h2>
            <p className="text-xs text-slate-400">
              {freshAt && `${countOn(devices.filter((d) => d.status !== 'OFFLINE').length, devices.length)}${isStale ? '' : ' · atualizado agora'}`}
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          {/* Botão + Novo Grupo */}
          <button
            type="button"
            onClick={() => setIsNewGroupOpen(true)}
            className="flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-semibold bg-blue-500/10 hover:bg-blue-500/20 text-blue-400 border border-blue-500/30 transition shadow-sm hover:border-blue-400 cursor-pointer"
            title="Criar novo grupo de computadores (ex: Contabilidade, Fiscal, Servidores)"
          >
            <FolderPlus className="w-4 h-4 text-blue-400" />
            <span>+ Novo Grupo</span>
          </button>

          {/* Botão + Nova Tag */}
          <button
            type="button"
            onClick={() => setIsNewTagOpen(true)}
            className="flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-semibold bg-emerald-500/10 hover:bg-emerald-500/20 text-emerald-400 border border-emerald-500/30 transition shadow-sm hover:border-emerald-400 cursor-pointer"
            title="Criar nova etiqueta colorida (ex: VIP, Crítico, Recepção)"
          >
            <TagIcon className="w-4 h-4 text-emerald-400" />
            <span>+ Nova Tag</span>
          </button>

          {canEnroll && (
            <button
              type="button"
              onClick={() => setIsEnrollmentOpen(true)}
              className="flex items-center gap-2 px-4 py-2 rounded-xl text-xs font-bold bg-gradient-to-r from-blue-600 via-indigo-600 to-indigo-700 hover:from-blue-500 hover:to-indigo-600 text-white shadow-lg shadow-indigo-500/25 transition cursor-pointer"
            >
              <Download className="w-4 h-4" />
              <span>Conectar computador</span>
            </button>
          )}
        </div>
      </div>

      <div role="status">
        {isStale && freshAt && (
          <p className="p-3 bg-amber-500/10 border border-amber-500/30 rounded-2xl text-xs text-amber-200">
            Sem atualização desde {freshAt.toLocaleTimeString('pt-BR', { hour: '2-digit', minute: '2-digit' })}. Tentando de novo...
          </p>
        )}
      </div>

      {/* ========================================================================= */}
      {/* 2. ESTADO VAZIO: CARD CENTRAL ILUSTRADO DE BOAS-VINDAS */}
      {/* ========================================================================= */}
      {!freshAt ? (
        isLoading && <p className="py-12 text-center text-xs text-slate-400">Carregando computadores...</p>
      ) : devices.length === 0 ? (
        <div className="bg-slate-900 border border-slate-800 rounded-3xl p-8 sm:p-12 shadow-xl text-center space-y-6">
          <div className="w-16 h-16 rounded-2xl bg-gradient-to-tr from-blue-600 to-indigo-600 flex items-center justify-center text-white mx-auto shadow-lg shadow-indigo-500/30">
            <Monitor className="w-8 h-8" />
          </div>

          <div className="max-w-xl mx-auto space-y-2">
            <h3 className="text-xl font-bold text-slate-100">
              {isTechnician ? 'Nenhum computador para você atender ainda' : 'Nenhum computador conectado ao escritório ainda'}
            </h3>
            <p className="text-xs text-slate-400 leading-relaxed">
              {isTechnician
                ? 'Aqui aparecem os computadores das empresas que você atende. Se falta alguma, peça a um gerente para marcá-la para você em Configurações.'
                : 'Gere um link de cadastro e envie para quem está no computador que você vai atender.'}
            </p>
          </div>

          {/* 3 Passos Claros de Conexão */}
          <div className="grid grid-cols-1 md:grid-cols-3 gap-4 max-w-3xl mx-auto text-left pt-2">
            <div className="p-4 rounded-2xl bg-slate-950/60 border border-slate-800/80 space-y-2 relative overflow-hidden">
              <div className="w-7 h-7 rounded-lg bg-blue-500/20 text-blue-400 font-bold text-xs flex items-center justify-center border border-blue-500/30">
                1
              </div>
              <h4 className="text-xs font-bold text-slate-200">Gere o link</h4>
              <p className="text-[11px] text-slate-400 leading-relaxed">
                Escolha a empresa dona do computador. O link já leva o cadastro certo.
              </p>
            </div>

            <div className="p-4 rounded-2xl bg-slate-950/60 border border-slate-800/80 space-y-2 relative overflow-hidden">
              <div className="w-7 h-7 rounded-lg bg-indigo-500/20 text-indigo-400 font-bold text-xs flex items-center justify-center border border-indigo-500/30">
                2
              </div>
              <h4 className="text-xs font-bold text-slate-200">Envie ao cliente</h4>
              <p className="text-[11px] text-slate-400 leading-relaxed">
                A pessoa abre o arquivo, clica em Instalar e responde Sim ao Windows.
              </p>
            </div>

            <div className="p-4 rounded-2xl bg-slate-950/60 border border-slate-800/80 space-y-2 relative overflow-hidden">
              <div className="w-7 h-7 rounded-lg bg-emerald-500/20 text-emerald-400 font-bold text-xs flex items-center justify-center border border-emerald-500/30">
                3
              </div>
              <h4 className="text-xs font-bold text-slate-200">Pronto para conexão</h4>
              <p className="text-[11px] text-slate-400 leading-relaxed">
                O computador aparece nesta tela como Ligado enquanto o programa estiver aberto.
              </p>
            </div>
          </div>

          {/* Botões de Ação do Card */}
          <div className="pt-2 flex flex-col sm:flex-row items-center justify-center gap-3">
            {canEnroll && (
              <button
                type="button"
                onClick={() => setIsEnrollmentOpen(true)}
                className="px-6 py-3 rounded-xl text-xs font-bold bg-gradient-to-r from-blue-600 via-indigo-600 to-indigo-700 hover:from-blue-500 hover:to-indigo-600 text-white shadow-xl shadow-indigo-500/30 transition flex items-center gap-2 cursor-pointer"
              >
                <Download className="w-4 h-4" />
                <span>Conectar computador</span>
              </button>
            )}

            <button
              type="button"
              onClick={() => setIsNewGroupOpen(true)}
              className="px-4 py-3 rounded-xl text-xs font-semibold text-slate-300 hover:text-white bg-slate-800/80 hover:bg-slate-800 border border-slate-700/60 transition flex items-center gap-1.5 cursor-pointer"
            >
              <FolderPlus className="w-4 h-4 text-blue-400" />
              <span>+ Criar Primeiro Grupo</span>
            </button>
          </div>
        </div>
      ) : (
        <>
          {/* ========================================================================= */}
          {/* 3. BARRA DE BUSCA E FILTROS */}
          {/* ========================================================================= */}
          <div className="bg-slate-900 border border-slate-800 rounded-2xl p-4 shadow-sm flex flex-col sm:flex-row gap-3 items-center justify-between">
            {/* Campo de Busca Global */}
            <div className="relative w-full sm:w-80">
              <Search className="w-4 h-4 absolute left-3 top-1/2 -translate-y-1/2 text-slate-400" />
              <input
                type="text"
                id="search-devices-input"
                name="search_devices_query"
                autoComplete="off"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                aria-label="Buscar computador, ID ou empresa"
                placeholder="Buscar computador, ID ou empresa"
                className="w-full bg-slate-800/80 border border-slate-700/60 rounded-xl pl-9 pr-3 py-2 text-xs text-slate-100 placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500"
              />
            </div>

            {/* Filtro por Grupo e Tag */}
            <div className="flex items-center gap-2 w-full sm:w-auto">
              <div className="flex items-center gap-1.5 bg-slate-800/80 border border-slate-700/60 rounded-xl px-2.5 py-1.5 text-xs text-slate-300">
                <Folder className="w-3.5 h-3.5 text-slate-400" />
                <select
                  id="filter-group-select"
                  name="filter_group"
                  value={selectedGroup}
                  onChange={(e) => setSelectedGroup(e.target.value)}
                  className="bg-transparent border-none text-xs text-slate-200 focus:outline-none cursor-pointer"
                >
                  <option value="all">Todos os Grupos</option>
                  {groups.map((g) => (
                    <option key={g.id} value={g.id} className="bg-slate-900">
                      {g.name}
                    </option>
                  ))}
                </select>
              </div>

              <div className="flex items-center gap-1.5 bg-slate-800/80 border border-slate-700/60 rounded-xl px-2.5 py-1.5 text-xs text-slate-300">
                <TagIcon className="w-3.5 h-3.5 text-slate-400" />
                <select
                  id="filter-tag-select"
                  name="filter_tag"
                  value={selectedTag}
                  onChange={(e) => setSelectedTag(e.target.value)}
                  className="bg-transparent border-none text-xs text-slate-200 focus:outline-none cursor-pointer"
                >
                  <option value="all">Todas as Tags</option>
                  {tags.map((t) => (
                    <option key={t.id} value={t.id} className="bg-slate-900">
                      {t.name}
                    </option>
                  ))}
                </select>
              </div>
            </div>
          </div>

          {/* ========================================================================= */}
          {/* 4. COMPUTADORES POR EMPRESA */}
          {/* ========================================================================= */}
          <div className={`space-y-4 transition ${isStale ? 'grayscale opacity-60' : ''}`}>
            {companies.map((company) => (
              <section
                key={company.id}
                aria-label={company.name}
                className="bg-slate-900 border border-slate-800 rounded-2xl overflow-hidden shadow-sm"
              >
                <div className="px-4 py-3 bg-slate-800/60 border-b border-slate-800 flex items-baseline justify-between gap-3">
                  <h3 className="text-sm font-bold text-slate-100">{company.name}</h3>
                  <span className="text-xs text-slate-400 whitespace-nowrap">{countOn(company.on, company.devices.length)}</span>
                </div>
                <ul className="divide-y divide-slate-800/50">
                  {company.devices.map((device) => {
                    const state = deviceState(device);
                    return (
                      <li key={device.id} className="px-4 py-3 sm:min-h-[60px] flex flex-col sm:flex-row sm:items-center gap-x-4 gap-y-3">
                        <div className="flex items-center gap-3 min-w-0 sm:w-64">
                          <span aria-hidden className={`shrink-0 w-3 h-3 rounded-full border-2 ${LOOKS[state.look].dot}`} />
                          <div className="min-w-0">
                            <div className="text-sm font-semibold text-slate-100 break-words">{device.hostname}</div>
                            <div className="text-xs text-slate-400">
                              <span className="font-mono">{device.agent_id}</span>
                              {device.agent_version && <span> · VeloDesk {device.agent_version}</span>}
                            </div>
                          </div>
                        </div>
                        <span className={`flex-1 text-sm ${LOOKS[state.look].text}`}>{state.text}</span>
                        {device.tags?.map((t) => (
                          <span
                            key={t.id}
                            className="self-start sm:self-auto text-[10px] font-semibold px-2 py-0.5 rounded-full border"
                            style={{ backgroundColor: `${t.color_hex}25`, borderColor: t.color_hex, color: t.color_hex }}
                          >
                            {t.name}
                          </span>
                        ))}
                        {state.look === 'on' && (
                          <button
                            type="button"
                            onClick={() => onConnect(device.agent_id)}
                            aria-label={`Conectar a ${device.hostname}`}
                            className="w-full sm:w-auto flex items-center justify-center gap-1.5 px-3 py-3.5 sm:py-2 rounded-lg text-xs font-bold bg-blue-600 hover:bg-blue-500 text-white transition shadow"
                          >
                            <Play className="w-3.5 h-3.5 fill-current" />
                            <span>Conectar</span>
                          </button>
                        )}
                      </li>
                    );
                  })}
                </ul>
              </section>
            ))}
          </div>

          {companies.length === 0 && (
            <div className="px-4 py-12 text-center space-y-3">
              <p className="text-slate-400 text-xs">Nenhum computador encontrado com os filtros selecionados.</p>
              <button
                type="button"
                onClick={() => {
                  setQuery('');
                  setSelectedGroup('all');
                  setSelectedTag('all');
                }}
                className="px-3.5 py-1.5 rounded-xl text-xs font-semibold text-blue-400 bg-blue-500/10 hover:bg-blue-500/20 border border-blue-500/30 transition cursor-pointer"
              >
                Limpar Filtros
              </button>
            </div>
          )}
        </>
      )}

      {/* ========================================================================= */}
      {/* 5. MODAIS DE AÇÕES RÁPIDAS (NOVO GRUPO, NOVA TAG, CONECTAR COMPUTADOR) */}
      {/* ========================================================================= */}
      <DeviceActionModals
        groups={groups}
        isNewGroupOpen={isNewGroupOpen}
        onCloseNewGroup={() => setIsNewGroupOpen(false)}
        onGroupCreated={() => onRefresh?.()}
        isNewTagOpen={isNewTagOpen}
        onCloseNewTag={() => setIsNewTagOpen(false)}
        onTagCreated={() => onRefresh?.()}
      />
      {isEnrollmentOpen && <EnrollmentModal tenant={tenant} role={role} onClose={() => setIsEnrollmentOpen(false)} />}
    </div>
  );
};
