// Joins the page sources in pages/ into the static HTML the servers serve (index.html, login.html,
// settings.html next to this folder's parent). A line `<!-- @include path -->` is replaced by
// pages/<path>, indented like the comment. Output is plain HTML, so embed.FS / FastAPI serve it as-is.
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = join(root, 'pages');
const INCLUDE = /^( *)<!-- @include ([a-z0-9/-]+\.html) -->$/;

function render(rel, seen = []) {
  if (seen.includes(rel)) throw new Error(`include loop: ${[...seen, rel].join(' -> ')}`);
  const text = readFileSync(join(src, rel), 'utf8');
  return text.split('\n').map((line) => {
    const m = line.match(INCLUDE);
    if (!m) return line;
    const body = render(m[2], [...seen, rel]).replace(/\n$/, '');
    return body.split('\n').map((l) => (l ? m[1] + l : l)).join('\n');
  }).join('\n');
}

for (const page of ['index.html', 'login.html', 'settings.html']) {
  writeFileSync(join(root, page), render(page));
}
console.log('pages: index.html, login.html, settings.html built from pages/');
