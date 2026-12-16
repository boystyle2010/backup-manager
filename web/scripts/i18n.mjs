// Builds static/js/strings.js (window.CBM_STRINGS) from i18n/<lang>.json, so the strings are there
// synchronously before Alpine starts. Fails when the languages do not have the same keys, or when a
// string's {placeholders} differ between languages.
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const dir = join(root, 'i18n');
const langs = readdirSync(dir).filter((f) => f.endsWith('.json')).map((f) => f.slice(0, -5)).sort();
const S = Object.fromEntries(langs.map((l) => [l, JSON.parse(readFileSync(join(dir, l + '.json'), 'utf8'))]));

const problems = [];
const ref = langs.includes('en') ? 'en' : langs[0];
const holes = (s) => (String(s).match(/\{\w+\}/g) || []).sort().join(',');
for (const l of langs) {
  for (const k of Object.keys(S[ref])) if (!(k in S[l])) problems.push(`${l}.json: missing "${k}"`);
  for (const k of Object.keys(S[l])) {
    if (!(k in S[ref])) problems.push(`${l}.json: "${k}" is not in ${ref}.json`);
    else if (typeof S[l][k] !== 'string') problems.push(`${l}.json: "${k}" is not a string`);
    else if (holes(S[l][k]) !== holes(S[ref][k])) problems.push(`${l}.json: "${k}" placeholders ${holes(S[l][k]) || '-'} != ${holes(S[ref][k]) || '-'}`);
  }
}
if (problems.length) {
  console.error('i18n: ' + problems.join('\n      '));
  process.exit(1);
}
writeFileSync(join(root, 'static', 'js', 'strings.js'),
  '// Generated from i18n/*.json by scripts/i18n.mjs (npm run build). Do not edit.\nwindow.CBM_STRINGS = ' + JSON.stringify(S) + ';\n');
console.log(`i18n: ${langs.join(' + ')}, ${Object.keys(S[ref]).length} keys each`);
