// llms.txt: the site's pages with their descriptions, for AI search and assistants.
import { getCollection } from 'astro:content';

export async function GET({ site }: { site: URL }) {
  const pages = (await getCollection('docs')).sort((a, b) => a.id.localeCompare(b.id));
  const lines = [
    '# otelsight',
    '',
    '> Unit tests for OpenTelemetry Collector pipeline configs, with the cost of every change on the pull request.',
    '',
    '## Docs',
    '',
    ...pages.map((p) => `- [${p.data.title}](${new URL(`/${p.id}/`, site).href}): ${p.data.description}`),
    '',
    '## Source',
    '',
    '- [Repository](https://github.com/otelsight/otelsight): Apache 2.0 licensed Go CLI, GitHub Action and GitLab CI include.',
    '',
  ];
  return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
}
