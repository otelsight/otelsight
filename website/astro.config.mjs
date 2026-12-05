// The otelsight.io site: the landing page (src/pages/index.astro) and the docs, which live in
// ../docs as plain Markdown and are copied into src/content/docs by scripts/sync-docs.mjs.
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

const page = (slug, label) => ({ slug, label });

export default defineConfig({
  site: 'https://otelsight.io',
  trailingSlash: 'always',
  integrations: [
    starlight({
      title: 'otelsight',
      description: 'Test OpenTelemetry Collector config changes in CI: lost errors, removed attributes and new series on every pull request.',
      logo: { light: './src/assets/mark.svg', dark: './src/assets/mark-dark.svg', alt: '' },
      favicon: '/assets/favicon.svg',
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/otelsight/otelsight' }],
      editLink: { baseUrl: 'https://github.com/otelsight/otelsight/edit/main/docs/' },
      lastUpdated: true,
      customCss: ['./src/theme.css'],
      components: { Head: './src/components/Head.astro', PageTitle: './src/components/PageTitle.astro' },
      head: [
        { tag: 'link', attrs: { rel: 'icon', type: 'image/png', sizes: '48x48', href: '/assets/favicon-48.png' } },
        { tag: 'link', attrs: { rel: 'apple-touch-icon', sizes: '180x180', href: '/assets/apple-touch-icon.png' } },
      ],
      sidebar: [
        { label: 'Start here', items: [page('overview', 'Overview'), page('compatibility', 'Compatibility'), page('install', 'Install'), page('getting-started', 'Getting started'), page('examples', 'Examples')] },
        { label: 'Guides', items: [page('test-file', 'Test file'), page('getting-real-telemetry', 'Real telemetry'), page('helm', 'Helm and Kubernetes'), page('settings', 'Settings file'), page('agents', 'AI agents'), page('adding-a-processor', 'Adding a processor')] },
        { label: 'Commands', items: ['init', 'diff', 'capture', 'record', 'fanout', 'coverage', 'lint', 'build', 'upgrade', 'mcp'].map((c) => page(c, c)) },
        { label: 'CI', items: [page('action', 'GitHub Action'), page('gitlab', 'GitLab')] },
        { label: 'Project', collapsed: true, items: [page('decisions', 'Decisions'), page('history', 'History')] },
      ],
    }),
  ],
});
