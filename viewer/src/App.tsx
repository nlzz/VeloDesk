import React, { useEffect } from 'react';
import { BrowserRouter, Routes, Route, Navigate, useNavigate } from 'react-router-dom';
import { LoginPage } from './components/auth/LoginPage';
import { ProtectedRoute } from './components/auth/ProtectedRoute';
import { SuperAdminDashboard } from './components/admin/SuperAdminDashboard';
import { OfficeDashboard } from './components/dashboard/OfficeDashboard';
import { api } from './services/api';

/** Leva para o login quando o servidor encerra a sessão, esteja a pessoa onde estiver. */
const SessionWatcher: React.FC = () => {
  const navigate = useNavigate();
  useEffect(() => {
    api.onSessionEnd = () => navigate('/login', { replace: true, state: { ended: true } });
    return () => {
      api.onSessionEnd = null;
    };
  }, [navigate]);
  return null;
};

export const App: React.FC = () => {
  return (
    <BrowserRouter>
      <SessionWatcher />
      <Routes>
        {/* A guarda de /admin manda cada um para a sua tela: login, painel master ou escritório */}
        <Route path="/" element={<Navigate to="/admin" replace />} />

        {/* Tela de Login Elegante */}
        <Route path="/login" element={<LoginPage />} />

        {/* Painel Administrativo Master (Super-Admin) */}
        <Route
          path="/admin"
          element={
            <ProtectedRoute requiredRole="SUPERADMIN">
              <SuperAdminDashboard />
            </ProtectedRoute>
          }
        />

        {/* Painel do Escritório (Dashboard de Técnicos e Administradores) */}
        <Route
          path="/dashboard"
          element={
            <ProtectedRoute>
              <OfficeDashboard />
            </ProtectedRoute>
          }
        />

        {/* Rota do Viewer Integrado (Acesso Direto Protegido) */}
        <Route
          path="/viewer"
          element={
            <ProtectedRoute>
              <OfficeDashboard defaultTab="direct" />
            </ProtectedRoute>
          }
        />

        {/* Qualquer outra rota redireciona para a raiz */}
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </BrowserRouter>
  );
};
