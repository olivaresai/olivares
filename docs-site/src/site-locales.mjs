// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// site-locales — the ONE machine-readable declaration of which locales the docs
// site publishes and which version snapshots are archived.
//
// WHY THIS FILE EXISTS. The docs-parity gate and the ADR publisher both
// need this list. The first version of the gate recovered it by text-scanning
// `astro.config.mjs` (brace balancing over JavaScript source) and the ADR
// publisher simply hardcoded six locale strings. An adversarial review broke
// the scan with FIVE legal
// Astro configurations — a quoted key such as Starlight's own documented
// `'zh-cn'`, a `}` inside a legal label string, an unrelated `locales:` object
// appearing first, a nested `more.it` map, an unrelated `versions:` array — and
// every one of them failed the same way: a NON-EMPTY, WRONG locale set, so the
// checker reported zero findings while checking the wrong thing. A silent green
// is the one outcome a parity gate must never produce.
//
// So there is no second parser. `astro.config.mjs` imports these values, and so
// does `scripts/check-docs-parity.mjs`. Plain
// ESM with no dependencies, so it imports inside the Go-toolchain push gate where
// no `pnpm install` has run.
//
// Adding a locale: add it to LOCALES here. Nothing else needs to change — the
// site, the parity gate and the ADR register all pick it up, and the parity gate
// starts demanding its pages immediately.

/**
 * Starlight's `locales` map. `root` is English (defaultLocale: 'root'); it is not
 * a directory, so it is excluded from PUBLISHED_LOCALES below.
 */
export const LOCALES = {
  root: { label: 'English', lang: 'en' },
  es: { label: 'Espa\u00f1ol', lang: 'es' },
  zh: { label: '简体中文', lang: 'zh-CN' },
  ru: { label: 'Русский', lang: 'ru' },
  ja: { label: '日本語', lang: 'ja' },
  de: { label: 'Deutsch', lang: 'de' },
  fr: { label: 'Français', lang: 'fr' },
}

/** The locale DIRECTORY names under src/content/docs — every locale but English. */
export const PUBLISHED_LOCALES = Object.keys(LOCALES).filter((l) => l !== 'root')

/**
 * Archived version snapshots. EMPTY at 1.0: the site publishes one version, and the pre-1.0
 * snapshot that used to live at `/2026-06/` is retired. Its URLs keep answering through permanent
 * redirects, which are written by hand in public/_redirects.
 *
 * A snapshot is an English-authored point-in-time archive that the starlight-versions plugin
 * (not enabled now) also copies into `<locale>/<slug>/`, so BOTH `<slug>/` and `<locale>/<slug>/`
 * would sit outside current-content parity. Cutting one again means enabling that plugin in
 * astro.config.mjs, adding its `versions` collection to src/content.config.ts, and listing the slug
 * here as `{ slug, label }`.
 */
export const VERSIONS = []

/** Just the slugs — the directory names the parity gate must skip. */
export const ARCHIVED_SLUGS = VERSIONS.map((v) => v.slug)

/**
 * Where starlight-openapi renders the REST references. Those pages exist only in English and only
 * in the latest version, yet each one offers the language and version pickers a locale or snapshot
 * copy; scripts/gen-redirects.mjs sends those URLs to the English page.
 */
export const OPENAPI_BASES = ['reference/api', 'reference/api-beta']

/**
 * One generated page per API operation, about 500 in all. They stay for the reader who opens the
 * reference, and stay out of the way of everybody else: no sitemap entry, `noindex`, and the lowest
 * weight in the site's own search. @param {string} pathname
 */
export const isApiOperation = (pathname) => OPENAPI_BASES.some((base) => pathname.startsWith(`/${base}/operations/`))

/**
 * The Diataxis classes that HAVE their own social card at `public/og/<class>.png`.
 *
 * ⛔ IT LIVES HERE, and not in the component, for the same reason as `LOCALES`: the gate
 * (`scripts/check-structured-data.mjs`) and the `<Head>` must read THE SAME declaration, not each
 * its own. A second parser over the component is exactly what the header of this
 * file documents as the failure that produces a silent green.
 *
 * Adding a class takes TWO things in the same commit: the PNG in `public/og/` and its name here. The
 * gate checks that the two agree in both directions, so neither a card without a
 * declaration nor a declaration without a card can slip through.
 *
 * EMPTY ON PURPOSE: today all 2,156 pages share a single card. The per-class images are
 * produced by the design team, which owns the parametric template and decides how they look; the
 * wiring is already proven in both directions and switches on by itself when they arrive.
 */
export const OG_CLASS_CARDS = []
