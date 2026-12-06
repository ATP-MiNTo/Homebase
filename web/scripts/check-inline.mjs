// Fails the build when dist/index.html carries an inline script, which the CSP would block.
import { readFileSync } from 'node:fs';

const html = readFileSync(new URL('../dist/index.html', import.meta.url), 'utf8');
for (const match of html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)) {
  if (!/\bsrc=/.test(match[1] ?? '') || (match[2] ?? '').trim() !== '') {
    console.error('HomeBase: dist/index.html contains an inline script.');
    process.exit(1);
  }
}
if (/<style\b/i.test(html) || /\sstyle=/i.test(html)) {
  console.error('HomeBase: dist/index.html contains inline styles.');
  process.exit(1);
}
