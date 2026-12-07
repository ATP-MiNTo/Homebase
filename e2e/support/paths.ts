import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

export const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..');
export const BIN = join(ROOT, 'e2e', '.bin');
export const exe = (name: string) => (process.platform === 'win32' ? `${name}.exe` : name);
export const TESTAPP = join(BIN, exe('testapp'));
