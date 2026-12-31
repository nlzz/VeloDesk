import { describe, it, expect } from 'vitest';
import { enrollmentLink, slugify } from '../utils/enrollment';
import { canEnrollDevices } from '../utils/roles';

describe('cadastro de terminais', () => {
  it('monta o link com o token no nome do executável', () => {
    expect(enrollmentLink('https://suporte.exemplo.com', 'abc234')).toBe(
      'https://suporte.exemplo.com/download/velodesk-abc234.exe'
    );
  });

  it('gera slug a partir do nome da empresa', () => {
    expect(slugify('  Padaria São João & Cia. ')).toBe('padaria-sao-joao-cia');
    expect(slugify('***')).toBe('');
  });

  it('só gerência e suporte emitem links', () => {
    expect(['ADMIN', 'COMPANY_ADMIN', 'SUPPORT_AGENT', 'TECH_ATTENDED'].every(canEnrollDevices)).toBe(true);
    expect(['PLATFORM_PROVIDER', 'INTERNAL_IT_SUPPORT', 'CORPORATE_AUDITOR', '', null].some(canEnrollDevices)).toBe(false);
  });
});
