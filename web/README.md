<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Olivares AI Console (Web UI)

The embedded console is a React 19 + Vite 8 + Tailwind 4 single-page
application that ships inside the Go binary via `go:embed`. It is the operator's
primary surface for inventory, the access map, sessions, policies, FinOps,
compliance, connectors, roles and delegation.

**License:** AGPL-3.0-only.

## Before adding a screen: two gates that tests do not replace

Both run in `pre-push`, but contributors need to know the constraints before
writing a screen:

- **`task lint:console-perms`** verifies that every permission queried through
  `can()` is declared by the engine. UI unit tests commonly stub `can()` and cannot
  prove that a permission name is reachable in production. An undeclared permission
  evaluates false for every role, hiding the action without producing an explanatory
  `403` response.
- **`bash scripts/check-nul-in-sources.sh`** rejects NUL bytes in source files. TypeScript and unit tests can
  accept them while line-oriented tooling treats the file as binary and stops
  reporting matches, which can blind later validation gates.

## Development

```sh
pnpm install
pnpm dev          # Vite dev server with HMR (proxied to the Go backend)
pnpm build        # production build → dist/ (embedded into the binary by go:embed)
pnpm test         # Vitest unit tests
pnpm e2e          # Playwright end-to-end tests
pnpm lint         # ESLint
pnpm typecheck    # TypeScript strict check
```

The build also writes `dist/console-modules.json`: every source module under `web/src` that its
chunks contain (`scripts/console-modules.ts`; its test runs with `node --test
scripts/console-modules.test.ts`, no install). The binary embeds it with the rest of the console,
so a check of the built binary can read which source modules its console holds.

## Structure

| Directory            | Purpose                                                                     |
| -------------------- | --------------------------------------------------------------------------- |
| `src/features/`      | Feature modules (console, observability, compliance, security, identity, …) |
| `src/components/ui/` | Shared UI primitives (Badge, Button, Dialog, Field, Spinner, …)             |
| `src/lib/`           | Auth context, API client, hooks, i18n, routing                              |
| `e2e/`               | Playwright E2E tests                                                        |
| `openapi/`           | Generated OpenAPI spec (feeds the API reference)                            |
| `public/`            | Static assets (favicon, OG image, webmanifest)                              |

## Internationalization

The console has 11 languages: de, en, es, fr, it, ja, ko, pt, ru, uk and zh. The shared strings are in
`src/lib/i18n/locales/<language>/`, and each feature keeps its own in its `i18n/` directory.
`scripts/check-i18n-parity.mjs` fails when a language lacks a key.
