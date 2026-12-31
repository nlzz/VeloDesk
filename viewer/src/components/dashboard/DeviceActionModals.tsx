import React, { useState } from 'react';
import {
  FolderPlus,
  Tag as TagIcon,
} from 'lucide-react';
import { api, DeviceGroup } from '../../services/api';

const PRESET_TAG_COLORS = ['#10B981', '#3B82F6', '#EF4444', '#F59E0B', '#8B5CF6', '#06B6D4'];

const GROUP_SUGGESTIONS = ['Contabilidade', 'Fiscal', 'Departamento Pessoal', 'Servidores', 'Recepção', 'Diretoria'];
const TAG_SUGGESTIONS = ['VIP', 'Crítico', 'Recepção', 'Servidor', 'Prioritário', 'Home Office'];

interface DeviceActionModalsProps {
  groups: DeviceGroup[];
  isNewGroupOpen: boolean;
  onCloseNewGroup: () => void;
  onGroupCreated: () => void;
  isNewTagOpen: boolean;
  onCloseNewTag: () => void;
  onTagCreated: () => void;
}

export const DeviceActionModals: React.FC<DeviceActionModalsProps> = ({
  groups,
  isNewGroupOpen,
  onCloseNewGroup,
  onGroupCreated,
  isNewTagOpen,
  onCloseNewTag,
  onTagCreated,
}) => {
  // Estado: Novo Grupo
  const [groupName, setGroupName] = useState('');
  const [groupParentId, setGroupParentId] = useState('');
  const [isSubmittingGroup, setIsSubmittingGroup] = useState(false);
  const [groupError, setGroupError] = useState<string | null>(null);

  // Estado: Nova Tag
  const [tagName, setTagName] = useState('');
  const [tagColor, setTagColor] = useState('#10B981');
  const [isSubmittingTag, setIsSubmittingTag] = useState(false);
  const [tagError, setTagError] = useState<string | null>(null);

  const handleCreateGroup = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!groupName.trim()) return;

    setIsSubmittingGroup(true);
    setGroupError(null);
    try {
      await api.createGroup(groupName.trim(), groupParentId ? groupParentId : undefined);
      setGroupName('');
      setGroupParentId('');
      onGroupCreated();
      onCloseNewGroup();
    } catch (err: any) {
      setGroupError(err.message || 'Erro ao criar grupo.');
    } finally {
      setIsSubmittingGroup(false);
    }
  };

  const handleCreateTag = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!tagName.trim()) return;

    setIsSubmittingTag(true);
    setTagError(null);
    try {
      await api.createTag(tagName.trim(), tagColor);
      setTagName('');
      setTagColor('#10B981');
      onTagCreated();
      onCloseNewTag();
    } catch (err: any) {
      setTagError(err.message || 'Erro ao criar tag.');
    } finally {
      setIsSubmittingTag(false);
    }
  };

  return (
    <>
      {/* ========================================================================= */}
      {/* MODAL 1: NOVO GRUPO DE DISPOSITIVOS */}
      {/* ========================================================================= */}
      {isNewGroupOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-slate-950/80 backdrop-blur-sm animate-fadeIn">
          <div className="bg-slate-900 border border-slate-800 rounded-3xl max-w-md w-full p-6 shadow-2xl space-y-4">
            <div className="flex items-center justify-between border-b border-slate-800 pb-3">
              <h2 className="text-sm font-bold text-slate-100 flex items-center gap-2">
                <FolderPlus className="w-4 h-4 text-blue-400" />
                Criar Novo Grupo
              </h2>
              <button
                type="button"
                onClick={onCloseNewGroup}
                className="text-slate-500 hover:text-slate-300 text-sm"
              >
                ✕
              </button>
            </div>

            {groupError && (
              <div className="p-3 bg-rose-500/10 border border-rose-500/30 rounded-xl text-xs text-rose-300">
                {groupError}
              </div>
            )}

            <form onSubmit={handleCreateGroup} autoComplete="off" className="space-y-4 text-xs">
              <div>
                <label className="block font-semibold text-slate-300 mb-1">Nome do Grupo *</label>
                <input
                  type="text"
                  required
                  id="device-group-name"
                  name="velodesk_device_group_name"
                  value={groupName}
                  onChange={(e) => setGroupName(e.target.value)}
                  placeholder="ex: Contabilidade, Fiscal, Servidores..."
                  className="w-full bg-slate-950 border border-slate-700 rounded-xl px-3 py-2 text-slate-100 placeholder-slate-500 focus:outline-none focus:border-blue-500"
                />
              </div>

              {/* Sugestões Rápidas */}
              <div>
                <span className="block text-[11px] text-slate-400 mb-1.5 font-medium">Sugestões rápidas:</span>
                <div className="flex flex-wrap gap-1.5">
                  {GROUP_SUGGESTIONS.map((sug) => (
                    <button
                      key={sug}
                      type="button"
                      onClick={() => setGroupName(sug)}
                      className="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 text-[11px] border border-slate-700/60 transition"
                    >
                      {sug}
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <label className="block font-semibold text-slate-300 mb-1">Grupo Pai (Opcional)</label>
                <select
                  id="device-group-parent"
                  name="velodesk_device_group_parent"
                  value={groupParentId}
                  onChange={(e) => setGroupParentId(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-xl px-3 py-2 text-slate-100"
                >
                  <option value="">Nenhum (Grupo Raiz)</option>
                  {groups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </select>
              </div>

              <div className="pt-2 flex items-center justify-end gap-2 border-t border-slate-800">
                <button
                  type="button"
                  onClick={onCloseNewGroup}
                  className="px-4 py-2 rounded-xl text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition"
                >
                  Cancelar
                </button>
                <button
                  type="submit"
                  disabled={isSubmittingGroup}
                  className="px-5 py-2 bg-blue-600 hover:bg-blue-500 text-white font-bold rounded-xl shadow-md transition disabled:opacity-50"
                >
                  {isSubmittingGroup ? 'Criando...' : 'Salvar Grupo'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* ========================================================================= */}
      {/* MODAL 2: NOVA TAG / ETIQUETA COLORIDA */}
      {/* ========================================================================= */}
      {isNewTagOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-slate-950/80 backdrop-blur-sm animate-fadeIn">
          <div className="bg-slate-900 border border-slate-800 rounded-3xl max-w-md w-full p-6 shadow-2xl space-y-4">
            <div className="flex items-center justify-between border-b border-slate-800 pb-3">
              <h2 className="text-sm font-bold text-slate-100 flex items-center gap-2">
                <TagIcon className="w-4 h-4 text-emerald-400" />
                Criar Nova Etiqueta (Tag)
              </h2>
              <button
                type="button"
                onClick={onCloseNewTag}
                className="text-slate-500 hover:text-slate-300 text-sm"
              >
                ✕
              </button>
            </div>

            {tagError && (
              <div className="p-3 bg-rose-500/10 border border-rose-500/30 rounded-xl text-xs text-rose-300">
                {tagError}
              </div>
            )}

            <form onSubmit={handleCreateTag} autoComplete="off" className="space-y-4 text-xs">
              <div>
                <label className="block font-semibold text-slate-300 mb-1">Nome da Etiqueta *</label>
                <input
                  type="text"
                  required
                  id="device-tag-name"
                  name="velodesk_device_tag_name"
                  value={tagName}
                  onChange={(e) => setTagName(e.target.value)}
                  placeholder="ex: VIP, Crítico, Recepção..."
                  className="w-full bg-slate-950 border border-slate-700 rounded-xl px-3 py-2 text-slate-100 placeholder-slate-500 focus:outline-none focus:border-emerald-500"
                />
              </div>

              {/* Sugestões Rápidas */}
              <div>
                <span className="block text-[11px] text-slate-400 mb-1.5 font-medium">Sugestões rápidas:</span>
                <div className="flex flex-wrap gap-1.5">
                  {TAG_SUGGESTIONS.map((sug) => (
                    <button
                      key={sug}
                      type="button"
                      onClick={() => setTagName(sug)}
                      className="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 text-[11px] border border-slate-700/60 transition"
                    >
                      {sug}
                    </button>
                  ))}
                </div>
              </div>

              {/* Seleção de Cor */}
              <div>
                <label className="block font-semibold text-slate-300 mb-1">Cor da Etiqueta (HEX)</label>
                <div className="flex items-center gap-3">
                  <input
                    type="color"
                    id="device-tag-color"
                    name="velodesk_device_tag_color"
                    value={tagColor}
                    onChange={(e) => setTagColor(e.target.value)}
                    className="w-10 h-10 rounded-lg cursor-pointer bg-transparent border border-slate-700 p-0.5"
                  />
                  <div className="flex items-center gap-2 flex-1">
                    {PRESET_TAG_COLORS.map((c) => (
                      <button
                        key={c}
                        type="button"
                        onClick={() => setTagColor(c)}
                        style={{ backgroundColor: c }}
                        className={`w-6 h-6 rounded-full transition transform hover:scale-110 ${
                          tagColor === c ? 'ring-2 ring-white ring-offset-2 ring-offset-slate-900' : ''
                        }`}
                      />
                    ))}
                  </div>
                </div>
              </div>

              {/* Pré-visualização da Tag */}
              {tagName && (
                <div className="p-3 bg-slate-950/60 rounded-xl border border-slate-800 flex items-center justify-between">
                  <span className="text-[11px] text-slate-400 font-medium">Prévia:</span>
                  <span
                    className="text-xs font-semibold px-2.5 py-0.5 rounded-full border shadow-sm"
                    style={{
                      backgroundColor: `${tagColor}25`,
                      borderColor: tagColor,
                      color: tagColor,
                    }}
                  >
                    {tagName}
                  </span>
                </div>
              )}

              <div className="pt-2 flex items-center justify-end gap-2 border-t border-slate-800">
                <button
                  type="button"
                  onClick={onCloseNewTag}
                  className="px-4 py-2 rounded-xl text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition"
                >
                  Cancelar
                </button>
                <button
                  type="submit"
                  disabled={isSubmittingTag}
                  className="px-5 py-2 bg-emerald-600 hover:bg-emerald-500 text-white font-bold rounded-xl shadow-md transition disabled:opacity-50"
                >
                  {isSubmittingTag ? 'Criando...' : 'Salvar Etiqueta'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </>
  );
};
