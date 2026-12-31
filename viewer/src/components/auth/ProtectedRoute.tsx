import React, { useCallback, useEffect, useState } from 'react';
import { Navigate } from 'react-router-dom';
import { api, UserInfo } from '../../services/api';
import { normalizeRole } from '../../utils/roles';
import { ChangePassword } from './ChangePassword';

interface ProtectedRouteProps {
  children: React.ReactNode;
  requiredRole?: string;
}

export const ProtectedRoute: React.FC<ProtectedRouteProps> = ({ children, requiredRole }) => {
  const [state, setState] = useState<'checking' | 'ready' | 'failed' | 'ended' | 'signedOut'>('checking');
  const [user, setUser] = useState<UserInfo | null>(null);
  const [error, setError] = useState('');

  const load = useCallback(() => {
    if (!api.getToken()) {
      setState('signedOut');
      return;
    }
    setState('checking');
    api
      .getMe()
      .then((res) => {
        setUser(res.user);
        setState('ready');
      })
      .catch((err) => {
        setError(err.message);
        // Só o 401 apaga o login; servidor fora do ar não é motivo para entrar de novo.
        setState(api.getToken() ? 'failed' : 'ended');
      });
  }, []);

  useEffect(load, [load]);

  const handleLogout = () => {
    api.logout();
    setState('signedOut');
  };

  if (state === 'checking') {
    return (
      <div className="min-h-screen bg-slate-950 flex flex-col items-center justify-center text-slate-400 gap-3">
        <div className="w-8 h-8 border-2 border-blue-500/20 border-t-blue-500 rounded-full animate-spin" />
        <span className="text-xs">Entrando no VeloDesk...</span>
      </div>
    );
  }

  if (state === 'failed') {
    return (
      <div className="min-h-screen bg-slate-950 flex flex-col items-center justify-center text-slate-300 gap-4 p-4 text-center text-sm">
        <p role="alert">{error}</p>
        <button type="button" onClick={load} className="px-5 py-2.5 bg-blue-600 hover:bg-blue-500 rounded-xl text-white text-xs font-bold transition">
          Tentar de novo
        </button>
      </div>
    );
  }

  if (state !== 'ready' || !user) {
    return <Navigate to="/login" state={{ ended: state === 'ended' }} replace />;
  }

  if (user.must_change_password) {
    return <ChangePassword forced onDone={load} onClose={handleLogout} />;
  }

  if (requiredRole && normalizeRole(user.role) !== normalizeRole(requiredRole)) {
    return <Navigate to="/dashboard" replace />;
  }

  return <>{children}</>;
};
