/** Link que o cliente abre: o servidor devolve o agente com o token no nome do arquivo. */
export function enrollmentLink(origin: string, token: string): string {
  return `${origin}/download/velodesk-${token}.exe`;
}

export function slugify(name: string): string {
  return name
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '');
}
