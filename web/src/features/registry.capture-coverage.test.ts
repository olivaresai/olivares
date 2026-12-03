// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Every registered route must appear in the documentation screenshot harness.
//
// Keep this guard rather than deriving the list. `console:walk` derives routes from the
// registry to avoid a manual list becoming stale when a screen is added. The screenshot
// list has a different requirement: each entry's `heading` is the view's actual h1 and
// proves the screen loaded. Without it, a skeleton screenshot passes file-existence checks.
// The registry does not contain that heading, and it cannot be invented.
//
// Keep the manual list with its witness, and guard against missing routes. Measured on
// 2026-08-18: after `/tenants` was added, the harness captured 108 images of 54 views and
// passed without capturing it, although the route appeared in the sidebar.
//
// The original denominator was wrong, corrected on 2026-08-18. This guard read
// `FEATURE_VIEWS` (53 routes), but the tree mounted 58. The missing five (`/login`, `/setup`,
// `/accept-invite`, `/settings`, `/status-page`) could never fail the guard, despite being
// the path a new customer follows before anything else and having no published PNGs.
//
// An oracle derived from one source cannot detect omissions in that source. the maintainer
// caught this by counting three independent route lists: registry 53, inventory 58,
// harness spec 53.
//
// The denominator is now the union of inventory and registry. Hiding a route in either
// list fails this test; concealing it would require removing it from both.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { FEATURE_VIEWS, ROUTE_ALIASES } from './registry'
import { ANONYMOUS_VIEWS } from './anonymous-registry'
import census from './route-census.json'
import { ANONYMOUS_EXTENSION_ROUTES, EXTENSION_ROUTES } from './extensions'

const SPEC = resolve(__dirname, '../../e2e/docs-captures.spec.ts')

/** Every route the tree MOUNTS, wherever it comes from. The census carries the public legs and
 *  `/settings`, which the feature registry does not know; the registry is the live source of the others.
 *  They are joined on purpose: neither can fall short alone. */
const MOUNTED_ROUTES: { id: string; path: string }[] = [
  ...FEATURE_VIEWS.map((v) => ({ id: v.id, path: v.path })),
  ...ANONYMOUS_VIEWS.map((v) => ({ id: v.id, path: v.path })),
  ...(census.paths as string[])
    .filter((p) => !census.business_paths.includes(p))
    .filter((p) => !FEATURE_VIEWS.some((v) => v.path === p))
    .map((p) => ({ id: `census${p}`, path: p })),
]

/** Routes deliberately NOT captured, with the reason on the same line. Empty today: if one
 *  ever is not, the reason is written here and not in a loose comment in the spec. */
const SIN_CAPTURA: Record<string, string> = {
  '/trust':
    'Not captured: the capture engine runs with serve --insecure, which serves no certificate of its own, so /trust shows its nothing-to-install state instead of the steps (scripts/docs-captures.sh).',
  '/': "Redirects to the person's start page; captured under its destination.",
  '/pair':
    'Not captured: a valid device pairing requires a live one-time token; without it AcceptPairingPage renders an invalid-link alert and a disabled accept button. The anonymous AT gate still scans this state.',
  // ⛔ THE REASON CHANGED ON 2026-08-29 AND IT IS NOT A NUANCE. It said «captured but not published»,
  // and that stopped being true: today it is NOT CAPTURED. The capture of the live invitation —the one that was going to
  // replace this one— runs into AAL3 step-up when pressing «Onboard user» (measured in two
  // full runs, both themes time out at 30 s), and weakening AAL3 for a photo is ruled out.
  // Adjudicated by the planner: BOTH captures are withdrawn and the two PNGs that were still
  // published are deleted —the `no_publicar` guard prevented republishing them but never withdrew the old ones—.
  //
  // ⚠ The REASON is updated instead of being left: an exemption whose reason no longer describes the world
  //   is worse than none, because the next person to read it will decide on a false fact.
  '/accept-invite':
    'NOT captured: the state with a token requires seeding a live invitation and that requires AAL3 (the harness session is AAL1); without a token the screen is a red ERROR and publishing it would be false authority',
  // EMPTY since 2026-08-20, and the two entries that were here are NOT deleted silently:
  //
  //   '/session-viewer/$id'  «parametric: requires seeding a session and navigating to its id (C10-02)»
  //   '/setup'               «redirects to /login on an already-installed estate (measured); requires an
  //                           unseeded start»
  //
  // ⭐ Both were CORRECT, and that is why they are withdrawn by removing their REASON instead of lifting
  //    the exception — which is what would have happened had someone read them as an oversight:
  //    · `/setup` is now photographed by a SECOND engine, with its own `--data-dir` and WITHOUT seeding,
  //      with a positive control against `/v1/server-info` (`setup_required: true`) BEFORE firing.
  //      The old declaration predicted exactly the failure that control prevents: «someone would have
  //      added /setup to VIEWS and the harness would have saved the LOGIN screen labeled as the
  //      install wizard».
  //    · `/session-viewer/$id` navigates to an id RESOLVED LIVE from the seeded estate, never to a
  //      hard-coded one: a hard-coded id survives the day the ids change and photographs the
  //      «not found» state in green.
  //
  // If an entry is needed here again, the reason is written on the same line and with its
  // measurement — never in a loose comment in the spec.
}

/** ⛔ FULL ESCAPE, and its absence made the parametric half of this guard UNSATISFIABLE.
 *
 *  The previous version escaped `/` and `-` and nothing else: `v.path.replace(/[/-]/g, '\\$&')`. For
 *  `/session-viewer/$id` that produces the pattern `path:\s*'\/session\-viewer\/$id'`, where the `$`
 *  **is still the end-of-string anchor** of the regular expression. That pattern can never
 *  match, with the literal in front or without it.
 *
 *  ⇒ The consequence is not cosmetic: **the ONLY way to turn this guard green for a parametric
 *  route was to declare it in `SIN_CAPTURA`**. The exception that was there had its reason
 *  written and it was TRUE (a session had to be seeded), but it was also covering up this defect:
 *  whoever removed the reason would have found the guard red anyway, without understanding why.
 *
 *  Verified by mutation in both directions (2026-08-20): with the full escape, removing the
 *  literal `path: '/session-viewer/$id'` from the spec turns the cell RED naming that route; with the
 *  literal in place, green. With the old escape, red in both cases — which is the definition of a
 *  guard that does not measure.
 */
const escapeRegex = (v: string) => v.replace(/[.*+?^${}()|[\]\\/-]/g, '\\$&')

/* ⛔ THE PATTERN IS ANCHORED ON THE LEFT, and half of this came from an outside cross-check.
 *
 *  Without `(^|[^A-Za-z])`, `notpath: '/x'` —or any property that ENDS in `path`— counts as a
 *  declaration. It is the same shape `check-sigpipe-booleans` had to anchor when it counted the
 *  second bar of `||` as a pipe.
 *
 *  ⚠ And what the cross-check said in excess, with its refutation, because a half correction is worse
 *  than none: it claimed the pattern «is missing the closing quote», so that «a route is a valid
 *  prefix of any other» (`/work` matching `/workspace`). **That is not true in this tree**
 *  — the final quote is there, in HEAD and in the commit the report itself declares audited.
 *  Measured instead of argued:
 *
 *      pattern WITH final quote,  /work against "path: '/workspace'"  ->  false
 *      pattern WITHOUT final quote,  the same case                    ->  true
 *      positive control, /workspace against the same text             ->  true
 *
 *  Its mutants ran on a reconstruction of its own that lost the quote. **The rest of that
 *  finding DOES hold and is adopted**: this guard reads the file's BYTES, so it does not
 *  tell executable code from a comment or from a dead object —I fell for that error myself today
 *  counting `executive` as live when it lives inside the comment that retires it— and it **does not check
 *  that the entry carries `heading`**, which is the declared reason for keeping the list by hand.
 *  Closing that requires reading the AST or importing the structure the tests consume, and it is
 *  work of its own, not one more line of regex.
 */
describe('screenshot harness coverage', () => {
  const spec = readFileSync(SPEC, 'utf8')

  it('every registered route has an entry in docs-captures.spec.ts', () => {
    const missing = MOUNTED_ROUTES.filter(
      (v) =>
        !(v.path in SIN_CAPTURA) &&
        !ROUTE_ALIASES.some((alias) => alias.from === v.path) &&
        ![...EXTENSION_ROUTES, ...ANONYMOUS_EXTENSION_ROUTES].some(
          (route) => route.path === v.path && route.heading.trim() !== '',
        ) &&
        !new RegExp(`(^|[^A-Za-z])path:\\s*'${escapeRegex(v.path)}'`, 'm').test(
          spec,
        ),
    ).map((v) => `${v.id}: ${v.path}`)
    expect(
      missing,
      `These routes are mounted and the screenshot harness does not know them, so the public ` +
        `documentation never shows them:\n  ${missing.join('\n  ')}\n` +
        `Add each one to VIEWS in web/e2e/docs-captures.spec.ts WITH its \`heading\` — the real h1 of ` +
        `the view, which is what prevents saving a capture of the skeleton — or declare them in ` +
        `SIN_CAPTURA with the reason.`,
    ).toEqual([])
  })

  // An alias is a redirect, not a page: the capture lands on its target (captured under its own
  // entry) and waits for a heading the console never paints at that address.
  it('no capture entry names a retired alias path', () => {
    const alias = ROUTE_ALIASES.filter((a) =>
      new RegExp(`(^|[^A-Za-z])path:\\s*'${escapeRegex(a.from)}'`, 'm').test(
        spec,
      ),
    ).map((a) => `${a.from} -> ${a.to}`)
    expect(alias).toEqual([])
  })

  // CONTROL THAT MUST NOT FIRE: the assertion above looks at the SPEC, not at the disk. If it looked at the
  // PNGs, it would start failing in any tree where they have not been generated — and a test that requires
  // binary artifacts to pass ends up disabled.
  it('does not depend on the captures being generated', () => {
    expect(spec.length).toBeGreaterThan(1000)
  })

  // POSITIVE CONTROL of the union, and it is not ceremony: if one day `route-census.json` were read empty
  // —renamed, `resolveJsonModule` off, the key renamed— the `filter` above
  // would give zero, the union would collapse to the registry and this guard would silently go back to the
  // short denominator that just cost us five routes. This turns it red.
  it('the union contributes routes the registry does not have', () => {
    const censusOnly = MOUNTED_ROUTES.filter(
      (r) => !FEATURE_VIEWS.some((v) => v.path === r.path),
    ).map((r) => r.path)
    expect(
      censusOnly.length,
      'route-census.json no longer contributes any route the registry lacks. Either the census has ' +
        'gone unread (and this guard has gone back to the short denominator), or all the ' +
        'public legs have been registered as features — check before relaxing this cell.',
    ).toBeGreaterThan(0)
    expect(censusOnly).toContain('/login')
  })
})
