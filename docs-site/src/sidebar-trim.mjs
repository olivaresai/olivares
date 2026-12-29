// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// sidebar-trim — keeps the ~500 generated OpenAPI operation links out of the SSR sidebar on
// non-API pages so <h1> lands early in the HTML stream instead of past ~180 KB of navigation.
// Inside /reference/api/ and /reference/api-beta/ the full API tree stays intact.
//
// Plain ESM so unit tests can exercise the logic without Astro.

import { SIDEBAR_LABELS } from './sidebar-i18n.mjs'
import { OPENAPI_BASES, PUBLISHED_LOCALES } from './site-locales.mjs'

const API_INDEX_LABELS = {
  'reference/api': 'Olivares AI REST API',
  'reference/api-beta': 'Module routes (beta)',
}

function stripLocale(pathname) {
  const clean = pathname.split(/[?#]/)[0]
  for (const loc of PUBLISHED_LOCALES) {
    if (clean === `/${loc}` || clean === `/${loc}/`) return '/'
    if (clean.startsWith(`/${loc}/`)) return clean.slice(loc.length + 1)
  }
  return clean
}

/**
 * Returns the matching OpenAPI base (`'reference/api'` or `'reference/api-beta'`) when `href`
 * points to an API overview or generated operation page, ignoring any locale prefix.
 * Returns `null` for sibling pages such as `/reference/api-stability/` or `/reference/api-errors/`.
 *
 * @param {string | undefined} href
 * @returns {string | null}
 */
export function apiBaseOf(href) {
  if (typeof href !== 'string' || !href) return null
  let pathname = href
  if (/^https?:\/\//i.test(href)) {
    try {
      pathname = new URL(href).pathname
    } catch {
      return null
    }
  }
  const rel = stripLocale(pathname)
  for (const base of OPENAPI_BASES) {
    if (rel === `/${base}` || rel.startsWith(`/${base}/`)) return base
  }
  return null
}

/** @param {string} pathname */
export function isApiReferencePath(pathname) {
  return apiBaseOf(pathname) !== null
}

function localizeLabel(label, lang) {
  if (!lang || lang === 'en') return label
  return SIDEBAR_LABELS[label]?.[lang] ?? label
}

function collectApiBases(entry, out = new Set()) {
  if (entry.type === 'link') {
    const base = apiBaseOf(entry.href)
    if (base) out.add(base)
  } else if (entry.type === 'group' && Array.isArray(entry.entries)) {
    for (const child of entry.entries) collectApiBases(child, out)
  }
  return out
}

function hasNonApiLink(entry) {
  if (entry.type === 'link') return apiBaseOf(entry.href) === null
  if (entry.type === 'group' && Array.isArray(entry.entries)) {
    return entry.entries.some(hasNonApiLink)
  }
  return false
}

function apiIndexLink(base, fallbackLabel, lang, badge) {
  const english = API_INDEX_LABELS[base] ?? fallbackLabel
  return {
    type: 'link',
    label: localizeLabel(english, lang),
    // Generated OpenAPI pages exist only in English; link to the real built overview so
    // check-links.mjs resolves every href in dist/ without hopping through a redirect.
    href: `/${base}/`,
    isCurrent: false,
    badge,
    attrs: {},
  }
}

function insertBetaAfterStable(entries, betaLink) {
  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i]
    if (entry.type === 'link' && entry.href === '/reference/api/') {
      entries.splice(i + 1, 0, betaLink)
      return true
    }
    if (entry.type === 'group' && Array.isArray(entry.entries)) {
      if (insertBetaAfterStable(entry.entries, betaLink)) return true
    }
  }
  return false
}

/**
 * Replaces the generated OpenAPI operation trees in `sidebar` with direct links to the API
 * overview pages (`/reference/api/` and `/reference/api-beta/`) on every page outside those two
 * references. Inside `/reference/api/` or `/reference/api-beta/` the original tree is returned.
 *
 * @param {any[]} sidebar
 * @param {string} pathname
 * @param {string} [lang='en']
 * @returns {any[]}
 */
export function trimApiSidebar(sidebar, pathname, lang = 'en') {
  if (isApiReferencePath(pathname)) return sidebar

  const seenBases = new Set()

  const transform = (entries) => {
    const out = []
    for (const entry of entries) {
      if (entry.type === 'link') {
        const base = apiBaseOf(entry.href)
        if (!base) {
          out.push(entry)
          continue
        }
        if (!seenBases.has(base)) {
          seenBases.add(base)
          out.push(apiIndexLink(base, entry.label, lang, entry.badge))
        }
        continue
      }
      if (entry.type === 'group') {
        const bases = collectApiBases(entry)
        if (bases.size === 0) {
          out.push(entry)
          continue
        }
        if (!hasNonApiLink(entry)) {
          for (const base of OPENAPI_BASES) {
            if (!bases.has(base) || seenBases.has(base)) continue
            seenBases.add(base)
            out.push(apiIndexLink(base, entry.label, lang, bases.size === 1 ? entry.badge : undefined))
          }
          continue
        }
        out.push({ ...entry, entries: transform(entry.entries) })
        continue
      }
      out.push(entry)
    }
    return out
  }

  const trimmed = transform(sidebar)
  const betaBase = OPENAPI_BASES[1]
  if (betaBase && seenBases.has(OPENAPI_BASES[0]) && !seenBases.has(betaBase)) {
    insertBetaAfterStable(trimmed, apiIndexLink(betaBase, API_INDEX_LABELS[betaBase], lang, undefined))
  }
  return trimmed
}
