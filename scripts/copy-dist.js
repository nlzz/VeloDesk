import fs from 'fs';
import path from 'path';
import { fileURLToPath } from 'url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const rootDir = path.resolve(__dirname, '..');

const src = path.join(rootDir, 'viewer', 'dist');
const targets = [
  path.join(rootDir, 'dist'), // Servido por server.js (StayCloud PaaS)
  path.join(rootDir, 'server', 'web'), // Servido por velodesk-server (Go / Docker)
];

if (!fs.existsSync(src)) {
  console.warn(`[VeloDesk Deploy] Aviso: ${src} não encontrado.`);
  process.exit(1);
}

for (const dest of targets) {
  if (fs.existsSync(dest)) {
    fs.rmSync(dest, { recursive: true, force: true });
  }
  fs.cpSync(src, dest, { recursive: true });
  const rel = path.relative(rootDir, dest);
  console.log(`[VeloDesk Deploy] Sincronizado viewer/dist -> ${rel}`);
}
