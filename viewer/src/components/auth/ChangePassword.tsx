import React, { useState } from 'react';
import { KeyRound } from 'lucide-react';
import { api } from '../../services/api';

interface ChangePasswordProps {
  /** Primeiro acesso: a senha provisória não abre mais nada. */
  forced?: boolean;
  onDone: () => void;
  /** Desistir da troca; no primeiro acesso, sair da conta. */
  onClose: () => void;
}

export const ChangePassword: React.FC<ChangePasswordProps> = ({ forced = false, onDone, onClose }) => {
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [isVisible, setIsVisible] = useState(false);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [isDone, setIsDone] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setIsSubmitting(true);
    setError(null);
    try {
      await api.changePassword(current, next);
      if (forced) onDone();
      else setIsDone(true);
    } catch (err: any) {
      setError(err.message);
    } finally {
      setIsSubmitting(false);
    }
  };

  const type = isVisible ? 'text' : 'password';
  const field =
    'w-full bg-slate-950 border border-slate-700 rounded-xl px-3 py-2.5 text-sm text-slate-100 focus:outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/20';

  return (
    <div className={`fixed inset-0 z-50 overflow-y-auto flex p-4 ${forced ? 'bg-slate-950' : 'bg-slate-950/80 backdrop-blur-sm'}`}>
      <div
        role={forced ? undefined : 'dialog'}
        aria-modal={forced ? undefined : true}
        aria-labelledby="password-title"
        className="m-auto bg-slate-900 border border-slate-800 rounded-3xl max-w-md w-full p-6 space-y-4 shadow-2xl text-xs text-slate-300"
      >
        <h1 id="password-title" className="text-base font-bold text-slate-100 flex items-center gap-2">
          <KeyRound className="w-5 h-5 text-blue-400" />
          {forced ? 'Crie a sua senha' : 'Trocar a senha'}
        </h1>

        {isDone ? (
          <>
            <p role="status">Senha trocada. Os outros lugares em que você entrou foram desconectados.</p>
            <button type="button" onClick={onDone} className="w-full py-2.5 bg-blue-600 hover:bg-blue-500 rounded-xl text-white font-bold transition">
              Fechar
            </button>
          </>
        ) : (
          <form onSubmit={handleSubmit} className="space-y-4">
            <p>
              {forced
                ? 'A senha provisória só serve para este primeiro acesso.'
                : 'Você será desconectado dos outros lugares, e um atendimento em andamento termina.'}
            </p>
            {error && (
              <p role="alert" className="p-3 bg-rose-500/10 border border-rose-500/30 rounded-xl text-rose-300">
                {error}
              </p>
            )}
            <label className="block space-y-1.5">
              <span className="font-semibold">{forced ? 'Senha provisória que você recebeu' : 'Senha atual'}</span>
              <input
                type={type}
                required
                autoFocus
                autoComplete="current-password"
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
                className={field}
              />
            </label>
            <label className="block space-y-1.5">
              <span className="font-semibold">Senha nova</span>
              <input
                type={type}
                required
                autoComplete="new-password"
                aria-describedby="password-hint"
                value={next}
                onChange={(e) => setNext(e.target.value)}
                className={field}
              />
              <span id="password-hint" className="block text-slate-400">
                Pelo menos 15 caracteres. Uma frase que só você conhece funciona bem.
              </span>
            </label>
            <label className="flex items-center gap-2 cursor-pointer">
              <input type="checkbox" checked={isVisible} onChange={() => setIsVisible(!isVisible)} className="w-4 h-4 accent-blue-600" />
              Mostrar as senhas
            </label>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={onClose} className="px-4 py-2.5 rounded-xl text-slate-300 hover:bg-slate-800 transition">
                {forced ? 'Sair' : 'Cancelar'}
              </button>
              <button
                type="submit"
                disabled={isSubmitting}
                className="px-5 py-2.5 bg-blue-600 hover:bg-blue-500 rounded-xl text-white font-bold transition disabled:opacity-50"
              >
                {isSubmitting ? 'Salvando...' : 'Salvar senha'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
};
