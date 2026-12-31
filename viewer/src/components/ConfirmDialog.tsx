import React, { useEffect, useRef } from 'react';

export interface Question {
  title: string;
  /** O que acontece com quem está usando, em uma frase. */
  text: string;
  /** O verbo do botão, no lugar de "OK". */
  action: string;
  onConfirm: () => void;
}

/** Confirma uma mudança que tira o acesso de alguém. Esc e "Cancelar" desistem. */
export const ConfirmDialog: React.FC<{ question: Question; onClose: () => void }> = ({ question, onClose }) => {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => ref.current?.showModal(), []);

  return (
    <dialog
      ref={ref}
      aria-labelledby="confirm-title"
      onClose={onClose}
      className="!m-auto bg-slate-900 text-slate-300 border border-slate-800 rounded-3xl max-w-sm w-[calc(100%-2rem)] p-6 space-y-4 shadow-2xl text-xs backdrop:bg-black/75"
    >
      <h2 id="confirm-title" className="text-sm font-bold text-slate-100">
        {question.title}
      </h2>
      <p className="leading-relaxed">{question.text}</p>
      <div className="flex justify-end gap-2">
        <button type="button" onClick={() => ref.current?.close()} className="px-4 py-2 rounded-xl hover:bg-slate-800 transition">
          Cancelar
        </button>
        <button
          type="button"
          onClick={() => {
            question.onConfirm();
            ref.current?.close(); // fechar pelo diálogo devolve o foco a quem o abriu
          }}
          className="px-5 py-2 bg-rose-600 hover:bg-rose-500 text-white font-bold rounded-xl transition"
        >
          {question.action}
        </button>
      </div>
    </dialog>
  );
};
