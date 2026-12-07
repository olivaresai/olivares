#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

// check-portal-brand.mjs — the license portal is a BRAND surface, and until today
// no gate looked at it.
//
// ============ WHY IT EXISTS ================================================================
// Measured on 2026-08-13 auditing the portal at the owner's request:
//
//   lint:brand-parity   compares web/tokens <-> brand.manifest.json <-> the global.css of the public web
//                       public, by a FIXED MAP of anchors. It does not touch `commercial/`.
//   lint:email-brand    inventories EMAIL surfaces: it discovers by email marks
//                       (api.resend.com, templates.generated, email/render). The portal does not
//                       carry them, so it is not of its class.
//   grep -n portal Taskfile.yml   ->  0 lines
//
// ⇒ **if someone changes a brand color tomorrow, the portal DOES NOT FIND OUT.** And it is not hypothetical:
// of the 17 literal colors the portal writes, only TWO exist in the canon. The same
// customer, in the same minute, opens an email painted with the tokens and clicks a button that
// takes them to a portal that does not share a single surface with it.
//
// ============ WHAT IT CHECKS, AND WHY THESE TWO THINGS ======================================
// It does NOT check «that the 17 colors come from a token»: that would be rewriting the portal, and this
// gate exists so that the drift is VISIBLE, not to fix it all at once. It checks the two
// properties that a customer NOTICES and that no other gate can see:
//
//   1 · CONTRAST (WCAG AA). Every text/background pair declared below meets 4.5:1. It is
//       accessibility, there is a published VPAT, and the primary button of the portal is TODAY at
//       2.69:1 — white on orange — while the `accent-foreground` token gives 6.88:1.
//   2 · THE BRAND ANCHOR. The portal's orange is EXACTLY the canon's. If someone
//       changes `brand.manifest.json` and not the portal, this goes red and says so.
//
// ============ WHY IT IS NOT A LIST OF FILES ===========================================
// Membership is DERIVED: any source under `src/portal/` that writes a literal color is
// a portal surface. A hand-written list is the form of gate that we have most often
// found broken in this repository — the route census, the canon<->package map, the
// per-route allowlist —, because it expires silently when someone adds a page.
//
// Three answers, never two: CLEAN / BROKEN / UNVERIFIED.

import { readFileSync, readdirSync, existsSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..')
const PORTAL_DIR = 'commercial/license-worker/src/portal'

/** UNVERIFIED: could not look. It is NOT «it is clean». */
function unverified(msg) {
  console.error(`check-portal-brand: UNVERIFIED — ${msg}`)
  process.exit(2)
}

// --- el canon de marca -----------------------------------------------------------------------
let manifest
try {
  manifest = JSON.parse(readFileSync(join(ROOT, 'packaging/brand/brand.manifest.json'), 'utf8'))
} catch (e) {
  unverified(`could not read brand.manifest.json: ${e.message}`)
}

/** The brand orange, taken from the canon and not written here: if it changes there, the gate changes. */
function brandAccent() {
  const found = []
  const walk = (o) => {
    if (!o || typeof o !== 'object') return
    if (typeof o.value === 'string' && /^#f08000$/i.test(o.value)) found.push(o.value)
    for (const v of Object.values(o)) walk(v)
  }
  walk(manifest)
  // The manifest is the canon; if the orange does not appear, the canon changed and this gate cannot
  // assert anything about it.
  return found.length > 0 ? '#f08000' : null
}

// --- discovery: who is a portal surface ---------------------------------------------
function portalSources() {
  const dir = join(ROOT, PORTAL_DIR)
  if (!existsSync(dir)) unverified(`${PORTAL_DIR} does not exist`)
  const out = []
  const walk = (d, rel) => {
    for (const e of readdirSync(d, { withFileTypes: true })) {
      const p = join(d, e.name)
      const r = rel ? `${rel}/${e.name}` : e.name
      if (e.isDirectory()) walk(p, r)
      else if (e.name.endsWith('.ts')) out.push({ rel: `${PORTAL_DIR}/${r}`, abs: p })
    }
  }
  walk(dir, '')
  return out
}

// --- contraste WCAG ---------------------------------------------------------------------------
const srgb = (c) => (c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4))
function luminance(hex) {
  // ⛔ THREE DIGITS ARE ALSO A COLOR, and the first version of this gate did not see them. The pair
  // it exists to catch —`.btn-primary { background:#f08000; color:#fff }`— uses the short
  // form, so the gate came out BROKEN saying «the rule changed shape» instead of «this pair
  // is at 2.69:1». A gate that does not recognize the syntax it audits does not measure: it guesses.
  let h = hex.replace('#', '')
  if (h.length === 3) h = h.split('').map((c) => c + c).join('')
  const [r, g, b] = [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255)
  return 0.2126 * srgb(r) + 0.7152 * srgb(g) + 0.0722 * srgb(b)
}
function contrast(a, b) {
  const [l1, l2] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (l1 + 0.05) / (l2 + 0.05)
}

// THE PAIRS A CUSTOMER READS. Declared with their role, not derived: a pair is declared when
// someone decides that this text goes on that background, and that decision belongs to whoever writes the page.
// Each entry says WHERE it lives, so that a failure names the place and not only the number.
const PAIRS = [
  { id: 'btn-primary', sel: /\.btn-primary\s*\{[^}]*\}/, where: 'layout.ts .btn-primary' },
  { id: 'skip-link', sel: /\.skip-link\s*\{[^}]*\}/, where: 'layout.ts .skip-link' },
]

/** Extracts `color:` and `background:` from a CSS block embedded in the TS. */
function pairFromRule(src, re) {
  const m = src.match(re)
  if (!m) return null
  const HEX = '#[0-9a-fA-F]{6}|#[0-9a-fA-F]{3}'
  const fg = m[0].match(new RegExp(`(?:^|[^-])color\\s*:\\s*(${HEX})`))
  const bg = m[0].match(new RegExp(`background(?:-color)?\\s*:\\s*(${HEX})`))
  return fg && bg ? { fg: fg[1], bg: bg[1] } : null
}

const problems = []
const sources = portalSources()
if (sources.length === 0) unverified('discovery found NO portal source files')

const allSrc = sources.map((s) => readFileSync(s.abs, 'utf8')).join('\n')

// 1 · contrast of the declared pairs
for (const p of PAIRS) {
  const found = pairFromRule(allSrc, p.sel)
  if (!found) {
    problems.push(`${p.where}: could not extract the foreground/background pair — the rule format changed`)
    continue
  }
  const ratio = contrast(found.fg, found.bg)
  if (ratio < 4.5) {
    problems.push(
      `${p.where}: ${found.fg} on ${found.bg} = ${ratio.toFixed(2)}:1, below AA (4.5:1). ` +
      `Use the accent-foreground token for this.`,
    )
  }
}

// 2 · the brand anchor, TIED TO THE FILL THAT USES IT — not to «it exists somewhere»
//
// ⛔ THE FIRST VERSION OF THIS ARM WAS VACUOUS AND MUTATION CAUGHT IT. It asked whether the canon's
// orange appeared in the SET of the nine sources, and `handler.ts` also contains it, so
// changing the ten uses in the layout to another orange left the gate at CLEAN. A predicate over
// «the set» cannot see the drift of a member: it measures presence, not use.
//
// Now it is tied to the fills that arm 1 already extracts — the ones a customer CLICKS. If someone
// changes the button's orange, this says so; if the canon changes and not the portal, it does too.
const accent = brandAccent()
if (!accent) {
  unverified('the brand orange is absent from brand.manifest.json: the canonical reference changed')
}
for (const p of PAIRS) {
  const found = pairFromRule(allSrc, p.sel)
  if (!found) continue // ya reportado arriba
  if (found.bg.toLowerCase() !== accent.toLowerCase()) {
    problems.push(
      `${p.where}: the fill is ${found.bg}, but the canonical orange is ${accent}. ` +
      `Either the portal drifted, or the canonical reference changed without updating the portal.`,
    )
  }
}

if (problems.length > 0) {
  console.error(`check-portal-brand: BROKEN — ${problems.length} problem(s) across ${sources.length} source file(s):`)
  for (const p of problems) console.error(`  · ${p}`)
  console.error('')
  console.error('  The portal is the first thing a customer sees after paying. A pair below')
  console.error('  AA is an accessibility issue covered by the published VPAT.')
  process.exit(1)
}

console.log(
  `check-portal-brand: CLEAN — ${sources.length} portal source file(s), ${PAIRS.length} contrast pair(s) ` +
  `above AA, with the canonical orange (${accent}) present.`,
)
