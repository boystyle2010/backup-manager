// Copies runtime libraries from node_modules into static/vendor so the UI never loads code from a CDN.
import { cpSync, mkdirSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const nm = join(root, 'node_modules');
const out = join(root, 'static', 'vendor');
mkdirSync(join(out, 'fonts'), { recursive: true });
cpSync(join(nm, 'alpinejs', 'dist', 'cdn.min.js'), join(out, 'alpine.min.js'));
// QR code for the two-factor setup (MIT, Kazuhiko Arase); rendered locally, the secret never leaves the page
cpSync(join(nm, 'qrcode-generator', 'qrcode.js'), join(out, 'qrcode.js'));
const fontDir = join(nm, '@fontsource-variable', 'plus-jakarta-sans', 'files');
for (const f of readdirSync(fontDir)) {
  if (/-(latin|latin-ext|vietnamese)-wght-(normal|italic)\.woff2$/.test(f)) cpSync(join(fontDir, f), join(out, 'fonts', f));
}
console.log('vendor: alpine + qrcode + Plus Jakarta Sans copied to static/vendor');
