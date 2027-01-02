import { AuditEvent } from '../services/api';

/** O evento em uma frase. Vazio quando o tipo já diz tudo. */
export function auditSummary({ event_type, details }: AuditEvent): string {
  if (event_type !== 'SESSION_STARTED') return '';
  return `${details.tech_name} entrou no computador ${details.agent_id}${details.ip ? `, de ${details.ip}` : ''}`;
}
