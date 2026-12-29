// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @ts-check
import { fileURLToPath } from 'node:url'
import { defineConfig, fontProviders } from 'astro/config'
import starlight from '@astrojs/starlight'
import starlightOpenAPI, { createOpenAPISidebarGroup } from 'starlight-openapi'
import sitemap from '@astrojs/sitemap'
import { localizeSidebar } from './src/sidebar-i18n.mjs'
import { screenshotsPlugin } from './src/screenshots-plugin.mjs'
import { inlineCodePlugin } from './src/inline-code-plugin.mjs'
import { linkListPlugin } from './src/link-list-plugin.mjs'
import { tableScrollPlugin } from './src/table-scroll-plugin.mjs'
import { ARCHIVED_SLUGS, LOCALES, OPENAPI_BASES, isApiOperation } from './src/site-locales.mjs'
import { buildLastmodMap, pathnameToSlug } from './src/sitemap-lastmod.mjs'
import { satteri } from '@astrojs/markdown-satteri'
import { corePathsPlugin } from './src/core-paths-plugin.mjs'
import { noPlaceholderAutolinksPlugin } from './src/no-placeholder-autolinks-plugin.mjs'

// The REST reference is generated at build time DIRECTLY from the product's own
// OpenAPI 3.1 contract (web/openapi/openapi.json, authored by core/api).
// We do not keep a copy: starlight-openapi reads the real file, so the rendered
// reference cannot drift from the served contract. scripts/check-spec-drift.mjs
// asserts this wiring stays true.
const OPENAPI_SCHEMA = '../web/openapi/openapi.json'

// The BETA module-route contract (web/openapi/openapi.beta.json, authored by
// core/api — reflected from the routes the modules register). Rendered alongside
// the stable reference under a "beta, may change" banner (the document's own
// info.description / x-beta-notice). Distinct file, distinct base — the stable
// 24-path contract stays identifiable and intact.
const OPENAPI_BETA_SCHEMA = '../web/openapi/openapi.beta.json'

// A placeholder so the generated REST reference nests under "Reference", keeping
// the Diataxis information architecture intact instead of a floating top group.
const apiSidebarGroup = createOpenAPISidebarGroup()
const apiBetaSidebarGroup = createOpenAPISidebarGroup()

// https://astro.build/config
export default defineConfig({
  site: 'https://docs.olivares.ai',
  // Deterministic, reproducible static output; no SSR, no backend, no phone-home.
  output: 'static',
  trailingSlash: 'ignore',
  // The core REST path count is written as {{core-paths}} in every locale and filled in here
  // from web/openapi/openapi.json, the file the REST reference is rendered from.
  // Placeholder, example, and loopback bare autolinks are converted back to plain text.
  // Screenshot pairs become framed figures with a size, and wide tables scroll inside their own frame.
  markdown: {
    processor: satteri({
      mdastPlugins: [corePathsPlugin(), noPlaceholderAutolinksPlugin(), screenshotsPlugin()],
      hastPlugins: [tableScrollPlugin(), inlineCodePlugin(), linkListPlugin()],
    }),
  },
  // Astro 7 default is compressHTML:'jsx', which strips the space between
  // adjacent inline tags. Keep the v6 HTML-aware compressor so existing
  // markup does not need a site-wide rewrite.
  compressHTML: true,

  // seal-csp runs after font-display rewrites, recalculates inline hashes, and
  // places the policy before governed elements. check-response-policy verifies
  // the final artifact. Response-only framing controls live in public/_headers.
  // Shiki and Starlight require style attributes; scripts retain hash-based CSP.
  security: {
    csp: {
      algorithm: 'SHA-256',
      // `default-src 'none'` is the floor; every resource type this site actually uses is
      // named below. Verified against 16 Chromium journeys — nothing falls through to it.
      directives: [
        "default-src 'none'",
        // `data:` for the 18 inline SVG backgrounds in the built CSS; no remote image origin.
        "img-src 'self' data:",
        // The three self-hosted @fontsource families, resolved at build with `remote: false`.
        "font-src 'self'",
        // Pagefind fetches its index and fragments from /pagefind/ on this origin.
        "connect-src 'self'",
        "manifest-src 'self'",
        // Pagefind runs its WASM search in `new Worker('/pagefind/pagefind-worker.js')`.
        "worker-src 'self'",
        "media-src 'none'",
        // No page in the built site contains an <iframe>; measured, not assumed.
        "frame-src 'none'",
        "object-src 'none'",
        "base-uri 'none'",
        // The only form is the one Pagefind's UI creates at runtime, and it never submits.
        "form-action 'self'",
      ],
      scriptDirective: { resources: ["'self'"] },
      styleDirective: {
        resources: ["'self'", { resource: "'unsafe-inline'", kind: 'attribute' }],
      },
    },
  },

  // THE BRAND'S TYPE, SELF-HOSTED AND METRIC-MATCHED.
  //
  // Until 2026-08-29 this site loaded NO font at all: brand.css declared
  // `--sl-font-mono: 'JetBrains Mono'` while nothing shipped the family, and `--sl-font` was
  // never declared, so Starlight fell through to `--sl-font-system`
  // (@astrojs/starlight/style/props.css:92-98) and docs.olivares.ai rendered in the visitor's
  // operating-system font — text AND code — while the product it documents renders in Inter.
  // Measured on the built artifact: `find dist -name '*.woff2'` returned 0.
  //
  // Why the fonts pipeline rather than importing the @fontsource CSS directly: importing it
  // works, and it cost CLS 0.2943 on a cold first visit — measured, one 0.2943 shift at 383 ms
  // on the quickstart's <ol>, immediately after the faces landed at ~275 ms. That is the swap
  // reflowing the page because the fallback's metrics differ. `optimizedFallbacks` derives a
  // metric-matched fallback face (capsize), so the swap costs no layout.
  //
  // ⛔ This sentence used to end "...and Astro preloads what the page uses". That is FALSE:
  // astro/components/Font.astro:13 destructures `preload = false`, so <Font> emits no preload link
  // unless asked, and src/components/Head.astro deliberately does not ask (the reason is measured
  // there). The fix is `optimizedFallbacks` alone; nothing here preloads anything. Doing that by hand would mean hand-authoring size-adjust numbers, which is
  // exactly the free-hand value the brand pipeline refuses.
  //
  // `provider: npm({ remote: false })` resolves the faces from the @fontsource-variable
  // packages already installed in node_modules — the SAME packages and the same ^5.3.0 the
  // console pins (web/package.json:36-38, imported at web/src/main.tsx:12-14). `remote: false`
  // means the build never reaches a CDN: no Google Fonts, no jsDelivr, nothing fetched at build
  // or at render. Parsing the package's own index.css keeps every subset listed in `subsets` with
  // its unicode-range (unifont 1 defaults to ['latin'], so each family declares every subset its
  // package ships so the Cyrillic of the /ru locale and extended scripts still resolve).
  // Use display: 'optional' for all three font families (measured 2026-09-01).
  // Chromium on the built site at 100 ms latency / 6 Mbit/s measured baseline
  // CLS of 0.1552, 0.1344, 0.1160 and 0.0988 on quickstart, troubleshooting,
  // what-is-olivares-ai and work-plane. Optional reduced them to 0, 0, 0 and
  // 0.0001; blocking woff2 reduced quickstart and CLI CLS to 0 in three runs.
  // Preload retained median CLS 0.1552 (maximum 0.4288); combining it with
  // optional increased LCP to 1140 ms versus 524 ms. Optional alone kept LCP
  // at 524-728 ms versus baseline 504-896 ms.
  // Optional keeps the fallback for the page lifetime when the font arrives
  // late, preventing swaps. optimizedFallbacks supplies size-adjust values
  // 134.28%, 99.98% and 170.03%. Cold-cache visitors on slow networks may see
  // only the fallback; this deliberately trades branded type for stable layout.
  // The earlier Head.astro measurement loaded fonts around 275 ms, before
  // paint. Its zero CLS does not show that optimizedFallbacks alone suffices.
  fonts: [
    {
      provider: fontProviders.npm({ remote: false }),
      name: 'Inter Variable',
      cssVariable: '--olv-font-sans',
      options: { package: '@fontsource-variable/inter' },
      subsets: ['latin', 'latin-ext', 'cyrillic', 'cyrillic-ext', 'greek', 'greek-ext', 'vietnamese'],
      display: 'optional',
      optimizedFallbacks: true,
      fallbacks: ['system-ui', '-apple-system', 'Segoe UI', 'Roboto', 'Helvetica', 'Arial', 'sans-serif'],
    },
    {
      provider: fontProviders.npm({ remote: false }),
      name: 'JetBrains Mono Variable',
      cssVariable: '--olv-font-mono',
      options: { package: '@fontsource-variable/jetbrains-mono' },
      subsets: ['latin', 'latin-ext', 'cyrillic', 'cyrillic-ext', 'greek', 'vietnamese'],
      display: 'optional',
      optimizedFallbacks: true,
      fallbacks: ['ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'Liberation Mono', 'monospace'],
    },
    {
      provider: fontProviders.npm({ remote: false }),
      name: 'Space Grotesk Variable',
      cssVariable: '--olv-font-display',
      options: { package: '@fontsource-variable/space-grotesk' },
      subsets: ['latin', 'latin-ext', 'vietnamese'],
      display: 'optional',
      optimizedFallbacks: true,
      fallbacks: ['Inter Variable', 'system-ui', 'sans-serif'],
    },
  ],
  integrations: [
    // Astro's default content-layer virtual module embeds `data-store.json` via
    // `export default JSON.parse(${JSON.stringify(jsonData)})`. With 7,173
    // localized Markdown pages, double-escaping the serialized store exceeds V8's
    // 512 MiB NAPI string ceiling in Vite 8 / Rolldown ("Failed to convert rust
    // `&str` into napi `string`"), while `experimental.collectionStorage: 'chunked'`
    // stalled in Astro 7.3.3's character-by-character TextEncoder loop. Astro 7.4.2
    // removed that loop; chunked storage has not been tried here since. Because this
    // site is 100% static (`output: 'static'`), the prerender bundle runs only in
    // Node.js at build time and can read the store directly from disk instead of
    // inlining hundreds of MiB into Rolldown.
    {
      name: 'olivares-disk-data-store',
      hooks: {
        'astro:build:setup'({ vite }) {
          vite.plugins ??= []
          vite.plugins.unshift({
            name: 'olivares-disk-data-store-plugin',
            enforce: 'pre',
            load(id) {
              if (id !== '\0astro:data-layer-content') return
              const cacheStore = fileURLToPath(new URL('./node_modules/.astro/data-store.json', import.meta.url))
              const dotStore = fileURLToPath(new URL('./.astro/data-store.json', import.meta.url))
              return {
                code: [
                  "import { existsSync, readFileSync } from 'node:fs'",
                  `const candidates = [${JSON.stringify(cacheStore)}, ${JSON.stringify(dotStore)}]`,
                  'const storePath = candidates.find((p) => existsSync(p))',
                  "export default storePath ? JSON.parse(readFileSync(storePath, 'utf-8')) : new Map()",
                ].join('\n'),
                map: { mappings: '' },
              }
            },
          })
        },
      },
    },
    // ⛔ THE SITEMAP IS DECLARED HERE ON PURPOSE, so it can be FILTERED.
    //
    // Starlight adds `@astrojs/sitemap` on its own **only if it is not already in `integrations`**
    // (`node_modules/@astrojs/starlight/index.ts:101`), so declaring it here is the supported way
    // to configure it, not a duplication.
    //
    // What it filters, and why: the archived `/2026-06/` snapshot published **553** of the site's
    // 2,156 URLs, self-canonical and without `noindex`. A sitemap is an explicit indexing request:
    // while those URLs remained inside it, we were asking search engines to index 553
    // near-duplicates of our own content. `src/components/Head.astro` emits `noindex`; this
    // withdraws the indexing request. Both halves are required: `noindex` without removing them
    // from the sitemap leaves the "submitted, though blocked by noindex" contradiction that Search
    // Console reports as a defect.
    //
    // ⛔ Do NOT also block them in `robots.txt`: a crawler that cannot fetch the page cannot read
    // its `noindex`. That mistake was already paid for on the main site and is documented there.
    sitemap({
      filter: (page) => {
        const path = new URL(page).pathname
        if (isApiOperation(path)) return false
        return !ARCHIVED_SLUGS.some((slug) => path.startsWith(`/${slug}/`) || path.includes(`/${slug}/`))
      },
      i18n: {
        defaultLocale: 'en',
        locales: Object.fromEntries(
          Object.entries(LOCALES).map(([key, value]) => [key === 'root' ? 'en' : key, value.lang]),
        ),
      },
      serialize: (() => {
        /** @type {Map<string, string> | null} */
        let lastmodBySlug = null
        const docsDir = fileURLToPath(new URL('./src/content/docs', import.meta.url))
        return (item) => {
          lastmodBySlug ??= buildLastmodMap(docsDir)
          const slug = pathnameToSlug(new URL(item.url).pathname)
          const lastmod = lastmodBySlug.get(slug)
          if (lastmod) item.lastmod = lastmod
          return item
        }
      })(),
    }),
    starlight({
      title: 'Olivares AI docs',
      description:
        'Documentation of Olivares AI, one AI server for several people. Install it once on a Linux machine, and each person works with Claude Code, Antigravity, OpenCode, Codex or a local model from the browser.',
      // The Olivares "Ledger O" mark (brandv4) beside the title. Theme-aware so the
      // ink follows Starlight's light/dark toggle; the flagged-WRITE row stays brand
      // orange in both. Favicon is the same mark, adaptive to the browser chrome.
      favicon: '/favicon.svg',
      logo: {
        light: './src/assets/olivares-mark-light.svg',
        dark: './src/assets/olivares-mark-dark.svg',
        replacesTitle: false,
      },
      // The one visible edge from this separate property to the apex site (scripts/check-header-link.mjs).
      social: [
        { icon: 'github', label: 'GitHub', href: 'https://github.com/olivaresai/olivares' },
        { icon: 'external', label: 'olivares.ai', href: 'https://olivares.ai' },
      ],
      // English at the root, with six machine-translated locales. Every
      // non-root page carries a "machine-translated — English is authoritative,
      // native review pending" notice (src/components/Banner.astro); any page not
      // yet translated falls back to English automatically (no silent drift). The
      // `lang` is the BCP-47 tag Starlight uses for its built-in UI strings.
      // The map itself lives in src/site-locales.mjs so every consumer reads the
      // SAME declaration instead of each re-deriving it (a text scan of this file
      // and a hardcoded list respectively — both provably wrong on legal configs;
      // see that file's header).
      defaultLocale: 'root',
      locales: LOCALES,
      // Override the Banner to render the machine-translation honesty notice on
      // translated/fallback pages (see src/components/Banner.astro).
      components: {
        Banner: './src/components/Banner.astro',
        // Starlight builds its own <head> and never renders Astro's <Font>, so the fonts
        // pipeline emits no @font-face without this override. See src/components/Head.astro.
        Head: './src/components/Head.astro',
        // Avoid WCAG 2.5.3 label-content-name-mismatch on the desktop Search trigger button.
        Search: './src/components/Search.astro',
        // The generated API operation pages come last in the site's own search.
        PageTitle: './src/components/PageTitle.astro',
        MarkdownContent: './src/components/MarkdownContent.astro',
        // Collapse the ~500 generated OpenAPI operation links outside /reference/api* so <h1> lands early.
        Sidebar: './src/components/Sidebar.astro',
        // The home page: the product, where to start and the commands that install it.
        Hero: './src/components/Hero.astro',
      },
      // Pagefind: local, client-side search built into Starlight. No external
      // search service — consistent with the self-hosted / data-stays-home ADN.
      pagefind: true,
      head: [
        {
          tag: 'meta',
          attrs: { property: 'og:image', content: 'https://docs.olivares.ai/og-image.png' },
        },
        {
          tag: 'meta',
          attrs: { property: 'og:image:width', content: '1200' },
        },
        {
          tag: 'meta',
          attrs: { property: 'og:image:height', content: '630' },
        },
        {
          tag: 'meta',
          attrs: { name: 'twitter:card', content: 'summary_large_image' },
        },
        {
          tag: 'meta',
          attrs: { name: 'twitter:image', content: 'https://docs.olivares.ai/og-image.png' },
        },
        // ⛔ THE SOCIAL CARD `alt`, previously missing on all 2,156 pages. Measured on
        // 2026-09-01: zero `og:image:alt` and zero `twitter:image:alt` across the entire site.
        //
        // Neither cosmetic nor ranking SEO: it is what someone using a screen reader hears when a
        // documentation link is shared. A shared image without `alt` does not exist for that reader.
        //
        // The text describes the CARD, which is shared across the whole site, not the individual
        // page; describing a specific page here would be false on the other 2,155 pages. When
        // per-page cards exist, this `alt` is generated alongside them.
        {
          tag: 'meta',
          attrs: { property: 'og:image:alt', content: 'Olivares AI: product documentation' },
        },
        {
          tag: 'meta',
          attrs: { name: 'twitter:image:alt', content: 'Olivares AI: product documentation' },
        },
        {
          tag: 'link',
          attrs: { rel: 'icon', href: '/favicon-32.png', sizes: '32x32', type: 'image/png' },
        },
        {
          tag: 'link',
          attrs: { rel: 'apple-touch-icon', href: '/favicon-48.png' },
        },
      ],
      // ⛔ AN `expressiveCode: { shiki: { langAlias: ... } }` WAS HERE AND WAS REMOVED: IT DID NOTHING.
      //
      // Four fence languages have no grammar in the Shiki bundle this site uses and render in flat
      // gray, checked against `@shikijs/langs/dist` and confirmed by the build itself, which emits
      // EXACTLY 31 warnings:
      //
      //   cedar   8 blocks    how-to/cookbook/deny-closed-policies.md
      //   rego    8 blocks    how-to/cookbook/deny-closed-policies.md
      //   promql  8 blocks    how-to/troubleshooting.md
      //   caddy   7 blocks    how-to/docker-deployment.md
      //
      // (`text`, 71 blocks, is fine: it is a built-in alias and emits no warning.)
      //
      // The obvious remedy (`langAlias`) DOES NOT WORK IN THIS STACK, measured three times: cached
      // build, clean build (31 warnings, and the `caddy` block rendered with ONE token color versus
      // FOUR on the real `nginx` block on the same page), and dev server. The runtime DOES support
      // the option (@expressive-code/plugin-shiki@0.42.0/dist/index.js:179,
      // `language = langAlias[language] ?? language`), so it is wiring rather than capability; and
      // the top-level Astro route is closed by construction: astro-expressive-code/dist/index.js:95-96
      // serializes the Astro config copying ONLY `langs` and drops `langAlias`, re-verified on
      // 2026-08-29: the function copies only `langs`, so that path is genuinely closed.
      //
      // ⚠ THAT STILL DOES NOT EXPLAIN THE FAILURE, and should not be read as if it did: the
      // `expressiveCode.shiki.langAlias` path DOES reach the renderer (`dist/index.js:160-167`
      // forwards it from `ecConfig`), yet the alias still did not apply. **The root cause remains
      // UNIDENTIFIED.** Only the effect was measured across three runs, not the mechanism.
      //
      // It is removed rather than left in place because an inert option is the exact class of defect
      // this work set out to eliminate: a declaration nothing honors. Fixing `cedar` and `rego`
      // properly requires vendoring their TextMate grammars (both Apache-2.0) through `shiki.langs`,
      // which the serializer DOES forward, and adding third-party grammars is a supply-chain
      // governance decision. Highlighting them with an unrelated grammar is ruled out: a miscolored
      // security policy is worse than an uncolored one.
      // brand.css is GENERATED from the design tokens (scripts/gen-brand-css.mjs). The other files are
      // written by hand and load after it: type.css is the reading scale, layout.css the header, the
      // sidebar and the page, content.css the text, tables, code and screenshots, home.css the home
      // page, and motion.css what moves.
      // Wrap long shell one-liners (such as the SHA-256-verified package-repository commands)
      // so visitors can read the full command before pasting, without altering Markdown fences
      // or wrapping plain-text diagrams. The rest of a wrapped command is indented, so each command
      // still shows where it starts.
      expressiveCode: {
        styleOverrides: {
          borderRadius: 'var(--olv-radius-xl)',
          borderColor: 'var(--sl-color-hairline-light)',
          codeFontSize: 'var(--sl-text-code)',
          codePaddingBlock: '0.875rem',
          codePaddingInline: '1.125rem',
          frames: { shadowColor: 'transparent' },
        },
        defaultProps: {
          overridesByLang: {
            sh: { wrap: true, hangingIndent: 2 },
            bash: { wrap: true, hangingIndent: 2 },
          },
        },
      },
      customCss: [
        './src/styles/brand.css',
        './src/styles/type.css',
        './src/styles/layout.css',
        './src/styles/content.css',
        './src/styles/home.css',
        './src/styles/motion.css',
      ],
      // The site ships from the public repository: every page links to its own
      // source for edits and contributions.
      editLink: {
        baseUrl: 'https://github.com/olivaresai/olivares/edit/main/docs-site/',
      },
      lastUpdated: true,
      // Diataxis information architecture: the four modes are the top of the
      // sidebar, NOT the product features (DOC-01). localizeSidebar attaches the
      // per-locale label translations from src/sidebar-i18n.mjs.
      sidebar: localizeSidebar([
        {
          label: 'Start here',
          items: [
            { label: 'What is Olivares AI?', slug: 'start/what-is-olivares-ai' },
            { label: 'Quickstart', slug: 'start/quickstart' },
            { label: 'Paths by role', slug: 'start/paths-by-role' },
            { label: 'How this documentation is organized', slug: 'start/how-the-docs-are-organized' },
            { label: 'Limits', slug: 'start/honesty-and-limits' },
          ],
        },
        {
          label: 'Tutorials',
          collapsed: false,
          items: [
            { label: 'From zero to your first session', slug: 'tutorials/zero-to-graph' },
            {
              label: 'Getting started by scenario',
              items: [{ autogenerate: { directory: 'tutorials/getting-started' } }],
            },
          ],
        },
        {
          label: 'How-to guides',
          collapsed: true,
          items: [
            { label: 'Overview', slug: 'how-to' },
            {
              label: 'Install & operate',
              items: [
                { label: 'Self-host Olivares AI', slug: 'how-to/self-hosting' },
                { label: 'Your first hour (local, team, hybrid)', slug: 'how-to/first-hour' },
                { label: 'Install Olivares AI on your network', slug: 'how-to/install-on-your-network' },
                { label: 'Change the port and the certificate', slug: 'how-to/change-port-and-certificate' },
                { label: 'Deploy with Docker', slug: 'how-to/docker-deployment' },
                //(C-13, community plan): the .deb/.rpm/.apk path. No page on this
                // site mentioned a package format before it — `self-hosting` Option 1 is the
                // tarball. It sits right after Docker because that is the fork a newcomer
                // actually faces: container or host package.
                // The v26.8.0 package names are measured from the public release and guarded by
                // scripts/check-install-docs.sh. Keep this route and the page's `draft: false`
                // together: either disappearing is an independently red install-truth gate.
                { label: 'Install from a package', slug: 'how-to/install-from-packages' },
                { label: 'Install with Homebrew', slug: 'how-to/install-from-homebrew' },
                { label: 'Install on Windows', slug: 'how-to/install-on-windows' },
                { label: 'Install air-gapped', slug: 'how-to/air-gap-install' },
                { label: 'Verify a release', slug: 'how-to/verify-a-release' },
                { label: 'Harden a deployment', slug: 'how-to/security-hardening' },
                { label: 'Back up and restore', slug: 'how-to/backup-and-restore' },
                { label: 'Replace the keys of a server', slug: 'how-to/replace-the-keys-of-a-server' },
                { label: 'High availability', slug: 'how-to/high-availability' },
                //there was no upgrade guide of any kind, with `olivares upgrade`
                // already shipping. It sits after the backup entry on purpose.
                { label: 'Upgrade and roll back', slug: 'how-to/upgrade-and-rollback' },
                // A buyer had nowhere on this site to learn where a purchased
                // license goes. The steps existed only in INSTALL.md and
                // docs/UPGRADE-AND-ROLLBACK.md — repo files the site does not serve.
                { label: 'Install a license', slug: 'how-to/install-a-license' },
                { label: 'Monitor with Prometheus', slug: 'how-to/monitor-with-prometheus' },
                { label: 'Troubleshooting', slug: 'how-to/troubleshooting' },
              ],
            },
            {
              label: 'Connect & observe',
              items: [
                { label: 'Connect a source', slug: 'how-to/connect-a-source' },
                { label: 'Connect Claude Code', slug: 'how-to/connect-claude-code' },
                { label: 'Run Claude Code with Olivares', slug: 'how-to/run-claude-code-with-olivares' },
                { label: 'Add a provider and launch an agent', slug: 'how-to/add-a-provider' },
                { label: 'Operate a provider session', slug: 'how-to/operate-provider-sessions' },
              ],
            },
            // ⛔ THE INTEGRATION GUIDES ARE WIRED HERE AND DELIBERATELY COMMENTED OUT.
            //
            // `how-to/integrations/{claude-code,codex,grok}.mdx` exist as SKELETONS carrying
            // `draft: true`, so Starlight keeps them out of production builds until their
            // content lands. Autogenerate would therefore render this group with NO children,
            // and that is not hypothetical — measured on 2026-08-30: the build succeeded, the
            // three pages were correctly excluded, and a shipped page rendered
            // "Integration guides" as an empty expandable group with a caret. A visitor would
            // click a category that opens onto nothing. A skeleton must not degrade the live
            // site while it waits.
            //
            // PUBLISHED 2026-08-31, once the group had something to open onto: the
            // three guides plus their six locales, 21 pages, and the citation gate green.
            // Adding a fourth guide needs no edit here at all — it autogenerates.
            {
              label: 'Integration guides',
              items: [{ autogenerate: { directory: 'how-to/integrations' } }],
            },
            {
              label: 'Connector guides',
              items: [{ autogenerate: { directory: 'how-to/connectors' } }],
            },
            {
              label: 'Cookbook',
              items: [{ autogenerate: { directory: 'how-to/cookbook' } }],
            },
            {
              label: 'Govern & build',
              items: [
                { label: 'Govern and approve', slug: 'how-to/govern-and-approve' },
                { label: 'Use the client SDKs', slug: 'how-to/use-the-client-sdks' },
                { label: 'Build and ship a connector', slug: 'how-to/build-a-connector' },
              ],
            },
          ],
        },
        {
          label: 'Reference',
          collapsed: true,
          items: [
            { label: 'Overview', slug: 'reference' },
            {
              label: 'REST API',
              items: [apiSidebarGroup],
            },
            { label: 'API stability & deprecation policy', slug: 'reference/api-stability' },
            { label: 'API errors', slug: 'reference/api-errors' },
            { label: 'Supported tools', slug: 'reference/supported-tools' },
            { label: 'Session permissions', slug: 'reference/permission-modes' },
            { label: 'Providers & tools', slug: 'reference/providers-and-tools' },
            { label: 'Network destinations per tool', slug: 'reference/network-destinations' },
            //the console had no section here at all — 57 published routes and no
            // way into any of them from the sidebar. Both pages are generated.
            { label: 'Console screens & permissions', slug: 'reference/console' },
            { label: 'gRPC services & methods', slug: 'reference/grpc' },
            { label: 'Connectors & coverage tiers', slug: 'reference/connectors' },
            { label: 'Verified connectors (third-party)', slug: 'reference/verified-connectors' },
            {
              label: 'Modules catalog',
              items: [
                { label: 'Overview: the 37 selectable modules', slug: 'reference/modules/overview' },
                // Observe
                { label: 'Live operation & sessions', slug: 'reference/modules/ii-sessions' },
                { label: 'Live-ingest', slug: 'reference/modules/live-ingest' },
                // Govern & enforce
                { label: 'Identity, permissions & governance', slug: 'reference/modules/vi-governance' },
                { label: 'Identity', slug: 'reference/modules/identity' },
                // Claude & agent ecosystem
                { label: 'Claude agent confirmations', slug: 'reference/modules/claude-agents' },
                // Security & data protection
                // Compliance & evidence
                // FinOps
                // Evals & safety
                // Platform & integrations
                { label: 'Saved console views', slug: 'reference/modules/consoleviews' },
                // Platform & core capabilities (not counted among the 37 selectable modules)
                { label: 'API & manage-as-code (platform)', slug: 'reference/modules/xix-api-manage-as-code' },
                { label: 'Multi-tenancy & org management (platform)', slug: 'reference/modules/xx-multi-tenancy' },
              ],
            },
            { label: 'CLI', slug: 'reference/cli' },
            { label: 'Configuration', slug: 'reference/configuration' },
            { label: 'Glossary', slug: 'reference/glossary' },
          ],
        },
        {
          label: 'Explanation',
          collapsed: true,
          items: [
            { label: 'Overview', slug: 'explanation' },
            { label: 'EU AI Act evidence from runtime data', slug: 'explanation/eu-ai-act-evidence' },
            { label: 'Architecture', items: [{ autogenerate: { directory: 'explanation/architecture' } }] },
            { label: 'Security & threat model', items: [{ autogenerate: { directory: 'explanation/security' } }] },
            { label: 'Open core & licensing', slug: 'explanation/open-core-and-licensing' },
            { label: 'Supporting the project', slug: 'explanation/supporting-the-project' },
            { label: 'The server, for the sysadmin', slug: 'explanation/the-server-for-the-sysadmin' },
          ],
        },
      ]),
      plugins: [
        // One published version. The pre-1.0 snapshot is retired and VERSIONS in
        // src/site-locales.mjs is empty, so the starlight-versions plugin and its picker are not
        // enabled. The old snapshot URLs answer 301 through public/_redirects.
        starlightOpenAPI([
          {
            base: OPENAPI_BASES[0],
            schema: OPENAPI_SCHEMA,
            sidebar: {
              group: apiSidebarGroup,
              label: 'Olivares AI REST API',
              operations: { badges: true, labels: 'path', sort: 'document' },
            },
          },
          {
            // The beta module-route reference. Its overview page carries the
            // "beta, may change" banner from the document's own info.description.
            base: OPENAPI_BASES[1],
            schema: OPENAPI_BETA_SCHEMA,
            sidebar: {
              group: apiBetaSidebarGroup,
              label: 'Module routes (beta)',
              operations: { badges: true, labels: 'path', sort: 'document' },
            },
          },
        ]),
        {
          name: 'api-path-breaks',
          hooks: {
            'config:setup': ({ addRouteMiddleware }) =>
              addRouteMiddleware({ entrypoint: './src/api-path-breaks.mjs', order: 'post' }),
          },
        },
      ],
    }),
  ],
})
