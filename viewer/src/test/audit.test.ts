import { expect, it } from 'vitest';
import { AuditEvent } from '../services/api';
import { auditSummary } from '../utils/audit';

const event = (event_type: string, details: Record<string, unknown>) => ({ event_type, details }) as AuditEvent;

it('diz quem entrou, em qual computador e de onde', () => {
  const details = { tech_name: 'Carlos', agent_id: '242-467-747' };
  expect(auditSummary(event('SESSION_STARTED', { ...details, ip: '203.0.113.7' }))).toBe('Carlos entrou no computador 242-467-747, de 203.0.113.7');
  // Os atendimentos anteriores não guardaram o endereço.
  expect(auditSummary(event('SESSION_STARTED', details))).toBe('Carlos entrou no computador 242-467-747');
  expect(auditSummary(event('TICKET_CREATED', {}))).toBe('');
});
