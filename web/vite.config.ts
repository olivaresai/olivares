// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createHash } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { gunzipSync } from 'node:zlib'
import type { Plugin, ProxyOptions } from 'vite'
// defineConfig from vitest/config augments Vite's config with the typed `test` field.
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { consoleModulesPlugin } from './scripts/console-modules.ts'
import { zodFirstChunk } from './src/security/zod-first-chunk.ts'

// Quote the canonical summaries at build time: a missing document fails the build,
// rather than a customer's console, and only the short excerpts enter the bundle.
const editions = await readFile(
  new URL('../docs/editions.md', import.meta.url),
  'utf8',
)
function editionSummary(
  edition: 'engineer' | 'business' | 'enterprise',
): string[] {
  const block = new RegExp(
    `<!-- console-${edition}-summary:start -->([\\s\\S]*?)<!-- console-${edition}-summary:end -->`,
  ).exec(editions)?.[1]
  // One item per line; a list item loses its "- " marker, a plain sentence stays as is.
  const lines = block
    ?.split(/\r?\n/)
    .map((line) => line.trim().replace(/^- /, ''))
    .filter(Boolean)
  if (!lines?.length) {
    throw new Error(`docs/editions.md is missing its ${edition} summary`)
  }
  return lines
}

// The control plane serves the API and the web UI from the SAME origin (the web
// is embedded into the engine binary via go:embed). In production the client
// calls relative paths (/v1, /healthz, /openapi.json). In dev, Vite proxies those
// to a locally running engine so the app talks to a real backend. Point it at a
// different engine with VITE_API_TARGET (default: the engine's TLS-on default).
const apiTarget = process.env.VITE_API_TARGET ?? 'https://127.0.0.1:8443'
const apiOrigin = new URL(apiTarget).origin
const apiProxy: ProxyOptions = {
  target: apiTarget,
  changeOrigin: true,
  // The engine generates a self-signed cert on first boot; accept it in dev.
  secure: false,
  configure(proxy) {
    proxy.on('proxyReq', (upstream, request) => {
      const origin = request.headers.origin
      if (!origin) return
      const scheme =
        'encrypted' in request.socket && request.socket.encrypted
          ? 'https'
          : 'http'
      const sameOrigin =
        !!request.headers.host &&
        origin === `${scheme}://${request.headers.host}`
      // Match the browser-facing origin before translating to the engine's
      // origin, including HTTP Vite -> HTTPS engine. Foreign origins stay denied.
      upstream.setHeader('Origin', sameOrigin ? apiOrigin : 'null')
      // The target Host/TLS determine the engine origin, not client-supplied
      // forwarding headers. Keep Fetch Metadata and CSRF headers untouched.
      upstream.removeHeader('X-Forwarded-Host')
      upstream.removeHeader('X-Forwarded-Proto')
    })
  },
}

/** The pins of Dictation's speech model: one entry per vendored file. */
type WhisperPins = {
  revision: string
  files: Record<string, { sha256: string; size: number; gzipSha256?: string }>
}

// Dictation is Community (S3): its model, its pins and its worker are in every tree the
// console is built from, so a failure to read the pins stops the build.
const whisper = JSON.parse(
  await readFile(
    new URL('./src/features/dictation/whisper-model.json', import.meta.url),
    'utf8',
  ),
) as WhisperPins

// Dictation's pinned model is a vendored build input. Verify the local bytes before
// emitting them at the worker's existing same-origin path; builds never download a model.
function dictationModel(pins: WhisperPins): Plugin {
  const sha256 = (data: Buffer) =>
    createHash('sha256').update(data).digest('hex')
  return {
    name: 'olivares-dictation-model',
    apply: 'build',
    async generateBundle() {
      for (const [file, pin] of Object.entries(pins.files)) {
        const compressed = pin.gzipSha256
        const inputFile = compressed ? `${file}.gz` : file
        const input = fileURLToPath(
          new URL(
            `./src/features/dictation/model/${inputFile}`,
            import.meta.url,
          ),
        )
        let data: Buffer = await readFile(input).catch((error: unknown) => {
          this.error(
            `dictation model: cannot read ${inputFile} at ${input} (${String(error)}); restore the pinned vendored file`,
          )
        })
        if (compressed) {
          if (sha256(data) !== compressed) {
            this.error(
              `dictation model: ${inputFile} does not match its pinned SHA-256`,
            )
          }
          try {
            data = gunzipSync(data, { maxOutputLength: pin.size })
          } catch (error: unknown) {
            this.error(
              `dictation model: cannot decompress ${inputFile} (${String(error)})`,
            )
          }
        }
        if (data.length !== pin.size || sha256(data) !== pin.sha256) {
          this.error(
            `dictation model: ${file} does not match its pinned SHA-256`,
          )
        }
        this.emitFile({
          type: 'asset',
          fileName: `assets/voice/${pins.revision}/${file}`,
          source: data,
        })
      }
    },
  }
}

// https://vite.dev/config/
export default defineConfig({
  define: {
    __EDITION_SUMMARIES__: JSON.stringify({
      engineer: editionSummary('engineer'),
      business: editionSummary('business'),
      enterprise: editionSummary('enterprise'),
    }),
  },
  plugins: [
    react(),
    // test.css is false, so Vitest never compiles Tailwind stylesheets.
    ...(process.env.VITEST ? [] : [tailwindcss()]),
    dictationModel(whisper),
    // dist/console-modules.json: the source modules of the build, read by the Community binary
    // check (scripts/check-community-binary.py).
    consoleModulesPlugin(fileURLToPath(new URL('..', import.meta.url))),
  ],
  // The dictation worker imports Transformers.js, which splits into chunks: an ES worker.
  worker: { format: 'es' },
  // CSP Level 3 (ADM-CORE-05): stamp a placeholder nonce onto the module entry,
  // modulepreload links, styles and the injected csp-nonce meta. The Go server
  // (cmd/olivares/webui.go) replaces `__CSP_NONCE__` with a fresh per-response
  // value and emits the matching `script-src 'nonce-…' 'strict-dynamic'`; Vite's
  // __vitePreload reads the meta nonce to authorize lazily-imported chunks.
  html: { cspNonce: '__CSP_NONCE__' },
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
      // Under Vitest, route JSX element creation through React's production JSX factory so
      // React 19 skips per-element Error stack captures while react/react-dom stay in dev mode.
      ...(process.env.VITEST
        ? {
            // Each specifier keeps a module of its own: a test that mocks both (vi.mock of
            // react/jsx-runtime and of react/jsx-dev-runtime) must get two module ids, or one
            // factory replaces the other in the order they resolve.
            'react/jsx-dev-runtime': fileURLToPath(
              new URL('./src/test/jsx-dev-runtime.js', import.meta.url),
            ),
            'react/jsx-runtime': fileURLToPath(
              new URL('./src/test/jsx-runtime.js', import.meta.url),
            ),
          }
        : {}),
    },
  },
  server: {
    proxy: {
      '/v1': apiProxy,
      '/healthz': apiProxy,
      '/openapi.json': apiProxy,
    },
  },
  build: {
    license: { fileName: 'licenses/console.json' },
    // Emit the SPA straight into the Go embed directory so `go:embed` bundles it
    // into the single `olivares` binary (see core/internal/webui/embed.go).
    // emptyOutDir is required because the target lives outside this project root.
    outDir: fileURLToPath(
      new URL('../core/internal/webui/dist', import.meta.url),
    ),
    emptyOutDir: true,
    // A dictionary the console fetches by URL (lib/i18n) stays a file: under the 4 KB default
    // Vite would inline it as a `data:` URL, a fetch the CSP's `connect-src 'self'` refuses.
    assetsInlineLimit: (file) => (file.endsWith('.json') ? false : undefined),
    // Warn above the largest chunk today: the dictation worker (Transformers.js, about 550 kB,
    // loaded on the first press). What loads before the first paint is held, at gzip, by
    // scripts/check-web-startup-size.mjs.
    chunkSizeWarningLimit: 600,
    // Zod and its jitless configuration in a chunk of their own, evaluated before any chunk
    // that builds a schema at import time (src/security/zod-first-chunk.ts).
    rolldownOptions: {
      output: { advancedChunks: { groups: [zodFirstChunk] } },
    },
  },
  test: {
    globals: true,
    css: false,
    // Run in long-lived worker threads (`pool: 'threads'`, `isolate: false`) so V8 JIT,
    // JSDOM, and unmocked third-party packages stay hot across files instead of respawning
    // workers 1,100+ times. `src/test/isolate-reset.ts` resets DOM, storage, cookies, URL
    // history, `vi.mock` registrations, and every `src/` module between files.
    pool: 'threads',
    isolate: false,
    // Pre-bundle hot multi-file packages once per run instead of re-resolving and transforming
    // thousands of internal ESM files (lucide-react icons, Radix primitives, TanStack, i18next)
    // across every isolated test file.
    deps: {
      optimizer: {
        client: {
          enabled: true,
          // Pre-bundle React together with @testing-library/react and every React-using
          // dependency so all optimized chunks share one React instance (no act() mismatch).
          // Keep react/jsx-runtime and react/jsx-dev-runtime out of include so the Vite
          // resolve.alias routes JSX creation through src/test/jsx-runtime.js and
          // src/test/jsx-dev-runtime.js.
          include: [
            'react',
            'react-dom',
            'react-dom/client',
            '@testing-library/react',
            '@testing-library/user-event',
            '@testing-library/jest-dom/vitest',
            'lucide-react',
            '@tanstack/react-query',
            '@tanstack/react-router',
            '@tanstack/react-table',
            '@tanstack/react-virtual',
            'i18next',
            'react-i18next',
            'i18next-browser-languagedetector',
            'zod',
            'zustand',
            'react-hook-form',
            '@hookform/resolvers/zod',
            'class-variance-authority',
            'clsx',
            'tailwind-merge',
            'cmdk',
            'sonner',
            'dompurify',
            'js-yaml',
            '@radix-ui/react-avatar',
            '@radix-ui/react-checkbox',
            '@radix-ui/react-collapsible',
            '@radix-ui/react-dialog',
            '@radix-ui/react-dropdown-menu',
            '@radix-ui/react-label',
            '@radix-ui/react-popover',
            '@radix-ui/react-scroll-area',
            '@radix-ui/react-select',
            '@radix-ui/react-separator',
            '@radix-ui/react-slot',
            '@radix-ui/react-switch',
            '@radix-ui/react-tabs',
            '@radix-ui/react-tooltip',
            '@radix-ui/react-visually-hidden',
            '@codemirror/commands',
            '@codemirror/lang-json',
            '@codemirror/language',
            '@codemirror/lint',
            '@codemirror/merge',
            '@codemirror/state',
            '@codemirror/view',
            '@lezer/highlight',
          ],
        },
        ssr: {
          enabled: true,
          include: ['zod', 'i18next', 'js-yaml', 'lucide-react'],
        },
      },
    },
    // 30s, not the 5s default: the suite runs in the push gate, where a heavily
    // loaded machine can run an order of magnitude slower than an idle one (the
    // suite measures ~46s wall idle but 10-12x slower under heavy load), and at
    // 5s dozens of component tests died as spurious timeouts. Same reasoning as
    // the Go gate's -timeout 35m (Taskfile `test`): a raised ceiling never hides
    // a real hang, it only stops a slow box from failing a correct suite.
    testTimeout: 30_000,
    hookTimeout: 30_000,
    // Playwright owns e2e; vitest must not try to run it.
    exclude: ['e2e/**', 'node_modules/**', 'dist/**'],
    // Two projects, one per environment. A *.test.ts file runs in Node: building jsdom and
    // loading the browser setup (jest-dom, Testing Library, the dictionaries of eleven
    // languages) for a file that touches no DOM was most of the time of a run. A *.test.ts file
    // that does touch it says so with `// @vitest-environment jsdom` and gets what a
    // *.test.tsx file gets. The Node project fails a file that forgot, as a ReferenceError
    // naming the global (src/test/environment.node.test.ts).
    //
    // disk-reads.ts first: it measures the disk reads of each test file when OLIVARES_VITEST_DISK_READS
    // names a file (scripts/ci-vitest-disk-readers.py), and does nothing otherwise.
    projects: [
      {
        extends: true,
        test: {
          name: 'node',
          environment: 'node',
          include: ['src/**/*.{test,spec}.ts'],
          exclude: ['src/app/load-guard.test.ts'],
          setupFiles: ['./src/test/disk-reads.ts', './src/test/setup.ts'],
        },
      },
      {
        extends: true,
        test: {
          name: 'jsdom',
          environment: 'jsdom',
          include: ['src/**/*.{test,spec}.tsx'],
          exclude: [
            'src/app/pages/accept-invite.test.tsx',
            'src/app/pages/login.test.tsx',
            'src/app/pages/trust.test.tsx',
            'src/app/routes.chunk-failure.test.tsx',
            'src/app/routes.error-boundary.test.tsx',
            'src/components/ui/code-editor.boundary.test.tsx',
            'src/features/agentops/edition-provider-account-create-custody.test.tsx',
            'src/features/agentops/provider-accounts-custody.test.tsx',
            'src/features/backups/backups-view.composition.test.tsx',
            'src/features/executive/executive.usage-availability.test.tsx',
            'src/features/identity/assurance-address-availability.test.tsx',
            'src/features/identity/passkey-address.test.tsx',
            'src/features/identity/step-up-episodes-queue.test.tsx',
            'src/features/server-trust/server-port-settings.test.tsx',
            'src/features/shared/graph/graph-canvas.test.tsx',
            'src/lib/api/network-error-text.test.tsx',
            'src/lib/auth/context-adoption.test.tsx',
          ],
          setupFiles: ['./src/test/disk-reads.ts', './src/test/setup.ts'],
        },
      },
      {
        // Tests that redefine window.location or mock shared third-party runtimes
        // (CodeMirror, react-query, react-i18next, react/jsx-runtime) run with full
        // worker isolation so the shared JSDOM worker stays pristine.
        extends: true,
        test: {
          name: 'jsdom-isolated',
          isolate: true,
          environment: 'jsdom',
          include: [
            'src/app/load-guard.test.ts',
            'src/app/pages/accept-invite.test.tsx',
            'src/app/pages/login.test.tsx',
            'src/app/pages/trust.test.tsx',
            'src/app/routes.chunk-failure.test.tsx',
            'src/app/routes.error-boundary.test.tsx',
            'src/components/ui/code-editor.boundary.test.tsx',
            'src/features/agentops/edition-provider-account-create-custody.test.tsx',
            'src/features/agentops/provider-accounts-custody.test.tsx',
            'src/features/backups/backups-view.composition.test.tsx',
            'src/features/executive/executive.usage-availability.test.tsx',
            'src/features/identity/assurance-address-availability.test.tsx',
            'src/features/identity/passkey-address.test.tsx',
            'src/features/identity/step-up-episodes-queue.test.tsx',
            'src/features/server-trust/server-port-settings.test.tsx',
            'src/features/shared/graph/graph-canvas.test.tsx',
            'src/lib/api/network-error-text.test.tsx',
            'src/lib/auth/context-adoption.test.tsx',
          ],
          setupFiles: ['./src/test/disk-reads.ts', './src/test/setup.ts'],
        },
      },
    ],
    coverage: {
      provider: 'v8',
      reportsDirectory: './coverage',
      include: ['src/**/*.{ts,tsx}'],
      exclude: [
        'src/**/*.{test,spec}.{ts,tsx}',
        'src/test/**',
        'src/**/*.gen.ts',
      ],
    },
  },
})
