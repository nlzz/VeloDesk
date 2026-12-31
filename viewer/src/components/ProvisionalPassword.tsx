import React, { useEffect, useRef, useState } from 'react';
import { Check, Copy } from 'lucide-react';

interface ProvisionalPasswordProps {
  name: string;
  email: string;
  password: string;
  onClose: () => void;
}

/** Mostra a senha provisória, que não aparece de novo: só o botão fecha. */
export const ProvisionalPassword: React.FC<ProvisionalPasswordProps> = ({ name, email, password, onClose }) => {
  const ref = useRef<HTMLDialogElement>(null);
  const copyRef = useRef<HTMLButtonElement>(null);
  const [copied, setCopied] = useState<boolean | null>(null);
  const message = `Olá, ${name}. Este é o seu acesso ao VeloDesk:

Endereço: ${window.location.origin}
E-mail: ${email}
Senha provisória: ${password}

A senha vale por 72 horas e só serve para o primeiro acesso, quando você cria a sua.`;

  useEffect(() => {
    ref.current?.showModal();
    copyRef.current?.focus(); // um Enter distraído copia, em vez de fechar e perder a senha
  }, []);

  const handleCopy = () =>
    navigator.clipboard.writeText(message).then(
      () => setCopied(true),
      () => setCopied(false)
    );

  return (
    <dialog
      ref={ref}
      aria-labelledby="provisional-title"
      onCancel={(e) => e.preventDefault()}
      onClose={() => ref.current?.showModal()} // o navegador fecha no segundo Esc, mesmo com o cancelamento acima
      className="!m-auto bg-slate-900 text-slate-200 border border-slate-800 rounded-3xl max-w-md w-[calc(100%-2rem)] p-6 space-y-4 shadow-2xl backdrop:bg-black/75"
    >
      <h2 id="provisional-title" className="text-sm font-bold text-slate-100">
        Senha provisória de {name}
      </h2>
      <p className="text-xs text-slate-300">
        Copie a mensagem e envie para {name}. <strong className="text-amber-300">Esta senha não aparece de novo.</strong>
      </p>
      <pre className="select-text whitespace-pre-wrap break-words bg-slate-950 border border-slate-800 rounded-xl p-3 text-xs text-slate-200">
        {message}
      </pre>
      <p role="status" className="text-xs text-rose-300 empty:hidden">
        {copied === false ? 'Não foi possível copiar. Selecione o texto acima e copie.' : ''}
      </p>
      <div className="flex justify-end gap-2 text-xs">
        <button type="button" onClick={onClose} className="px-4 py-2 rounded-xl text-slate-300 hover:bg-slate-800 transition">
          Já enviei, fechar
        </button>
        <button
          ref={copyRef}
          type="button"
          onClick={handleCopy}
          className="px-5 py-2 bg-blue-600 hover:bg-blue-500 text-white font-bold rounded-xl transition flex items-center gap-2"
        >
          {copied ? <Check className="w-4 h-4" /> : <Copy className="w-4 h-4" />}
          {copied ? 'Copiada' : 'Copiar mensagem'}
        </button>
      </div>
    </dialog>
  );
};
