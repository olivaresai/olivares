// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Side-effect-free route inventories shared by the standalone AT gate, the
// Playwright axe checks, and the accessibility coverage guard.
//
// AUTH_ROUTES is derived from route-census.json, not written out: the census is the
// one full route list Node can read without the app's bundler, and
// registry.route-conservation.test.ts pins it to the built router in both directions.
// A path ROUTE_ALIASES redirects (a retired path, or a direct address such as /connections)
// is in the census too, so the gate scans it through its redirect.
import census from '../src/features/route-census.json' with { type: 'json' }
// The edition route witnesses come from extension-routes.ts, which is data only in every edition;
// extensions.ts is the whole console composition in the Business console.
import {
  ANONYMOUS_EXTENSION_ROUTES,
  EXTENSION_ROUTES,
} from '../src/features/extension-routes.ts'

export const SESSION_VIEWER_ROUTE = '/session-viewer/sess-a11y'

// ⛔ `/accept-invite` WAS MISSING — added on 2026-08-18. The engine sends that link by email
//    (`core/api/handlers_onboarding.go`) and it is literally the first product screen an invited
//    person sees, so not visiting it left the first-run experience of every new customer other
//    than the installer unmeasured. It renders without a session and without a token: it is a
//    valid, capturable state.
export const PUBLIC_ROUTES = [
  ...ANONYMOUS_EXTENSION_ROUTES.map(({ path }) => path),
  '/login',
  '/setup',
  '/accept-invite',
  '/pair',
  '/status-page',
  // Mounted on the root, outside the authenticated shell (app/routes.tsx), so the gate
  // opens them without a session: /trust is the page a person reads before signing in;
  // /choose-password sends an anonymous visit to /login, as the shell does.
  '/choose-password',
  '/trust',
]

/** A path the browser can open: the one parametric route gets its seeded fixture id. */
function concretePath(path: string): string {
  return path === '/session-viewer/$id' ? SESSION_VIEWER_ROUTE : path
}

export const AUTH_ROUTES = [
  ...new Set([
    ...EXTENSION_ROUTES.map(({ path }) => path),
    ...census.paths.filter(
      (path) =>
        !PUBLIC_ROUTES.includes(path) && !census.business_paths.includes(path),
    ),
  ]),
].map(concretePath)

export const ROUTES = [
  ...new Set([
    ...EXTENSION_ROUTES.map(({ path }) => concretePath(path)),
    '/dashboards',
    '/access-map',
    '/inventory',
    '/security',
    '/health',
    // The onboarding wizard.
    '/onboarding',
    //the mutation-dense admin surfaces (tab panels, forms, dialogs):
    // the control console, identity/NHI, and the Claude policy editors. These
    // carry the most interactive controls per page, so the quick axe pass must
    // cover them, not only the read-mostly dashboards above.
    '/console',
    '/identity',
    '/claude-policy',
  ]),
]
