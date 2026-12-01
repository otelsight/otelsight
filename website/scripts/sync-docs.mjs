// Copies ../docs into the Starlight site: the Markdown pages into src/content/docs and the
// assets and robots.txt into public/. The docs stay plain Markdown that GitHub renders; this is
// the only place that knows how they become site pages:
//   - the front matter `title` is the search title (<title>), the page's H1 is its heading;
//   - `--8<-- "path"` includes a file from the repository, keeping the line's indentation;
//   - links between pages (`diff.md#x`) become site URLs (`/diff/#x`).
import { cpSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const site = dirname(dirname(fileURLToPath(import.meta.url)));
const repo = dirname(site);
const docs = join(repo, 'docs');
const out = join(site, 'src/content/docs');

export function convert(name, text) {
  const fm = text.match(/^---\n([\s\S]*?)\n---\n/);
  if (!fm) throw new Error(`docs/${name}: no front matter`);
  const meta = Object.fromEntries(
    fm[1].split('\n').map((l) => l.match(/^(\w+):\s*(.*)$/)).filter(Boolean).map(([, k, v]) => [k, v.replace(/^"(.*)"$/, '$1')]),
  );
  let body = text.slice(fm[0].length);
  const h1 = body.match(/^# (.+)\n/m);
  if (!h1) throw new Error(`docs/${name}: no H1`);
  body = body.replace(h1[0], '');
  body = body.replace(/^([ \t]*)--8<-- "([^"]+)"$/gm, (_, indent, path) =>
    readFileSync(join(repo, path), 'utf8').replace(/\n$/, '').split('\n').map((l) => (l ? indent + l : l)).join('\n'));
  body = body.replace(/\]\(([a-z0-9-]+)\.md(#[^)]*)?\)/g, (_, page, anchor = '') => `](/${page}/${anchor})`);
  // The page's last commit is its "last updated" date and its dateModified: the copy written
  // here has no git history of its own.
  let updated = '';
  try {
    updated = execFileSync('git', ['log', '-1', '--format=%cI', '--', join('docs', name)], { cwd: repo, encoding: 'utf8' }).trim();
  } catch {
    // Not a git checkout (a source tarball): no date, Starlight leaves it out.
  }
  const search = meta.title.includes('otelsight') ? meta.title : `${meta.title} | otelsight`;
  const head = [
    '---',
    `title: ${JSON.stringify(h1[1].trim())}`,
    `description: ${JSON.stringify(meta.description)}`,
    ...(updated ? [`lastUpdated: ${updated}`] : []),
    'head:',
    '  - tag: title',
    `    content: ${JSON.stringify(search)}`,
    '---',
  ];
  return head.join('\n') + '\n' + body;
}

rmSync(out, { recursive: true, force: true });
mkdirSync(out, { recursive: true });
for (const name of readdirSync(docs).filter((f) => f.endsWith('.md') && f !== 'index.md')) {
  writeFileSync(join(out, name), convert(name, readFileSync(join(docs, name), 'utf8')));
}
rmSync(join(site, 'public/assets'), { recursive: true, force: true });
cpSync(join(docs, 'assets'), join(site, 'public/assets'), { recursive: true });
cpSync(join(docs, 'robots.txt'), join(site, 'public/robots.txt'));
