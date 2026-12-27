#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit
// liability: see DISCLAIMER.md at the repository root.
//
// test:astro7-compat — bounded Astro 7.4.14 / Starlight 0.42 assertions on the
// lockfile, config and built dist/. Exit 0 clean, 1 finding, 2 could not look.

import { readFile } from 'node:fs/promises'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const here = (p) => fileURLToPath(new URL(p, import.meta.url))
const DIST = here('../dist')
const NM = here('../node_modules')

const fail = (m) => {
  console.error(`✗ astro7-compat: ${m}`)
  process.exit(1)
}
const cannot = (m) => {
  console.error(`astro7-compat: CANNOT LOOK — ${m}`)
  process.exit(2)
}

if (!existsSync(DIST)) cannot('dist/ does not exist. Run `astro build` first.')

function pkgVersion(name) {
  const p = `${NM}/${name}/package.json`
  if (!existsSync(p)) cannot(`${name}/package.json is missing from node_modules`)
  try {
    return JSON.parse(readFileSync(p, 'utf8')).version
  } catch (err) {
    cannot(`could not read ${name}/package.json: ${err.message}`)
  }
}

const resolved = {
  astro: pkgVersion('astro'),
  starlight: pkgVersion('@astrojs/starlight'),
  openapi: pkgVersion('starlight-openapi'),
  versions: pkgVersion('starlight-versions'),
  sitemap: pkgVersion('@astrojs/sitemap'),
  satteri: pkgVersion('@astrojs/markdown-satteri'),
}

if (resolved.astro !== '7.4.14') fail(`astro resolved ${resolved.astro}, 7.4.14 is required`)
if (resolved.starlight !== '0.42.0') fail(`starlight resolved ${resolved.starlight}, 0.42.0 is required`)
if (resolved.openapi !== '0.26.2') fail(`starlight-openapi resolved ${resolved.openapi}, 0.26.2 is required`)
if (resolved.versions !== '0.10.1') fail(`starlight-versions resolved ${resolved.versions}, 0.10.1 is required`)
if (resolved.sitemap !== '3.7.4') fail(`@astrojs/sitemap resolved ${resolved.sitemap}, 3.7.4 is required`)
if (resolved.satteri !== '0.4.10') fail(`@astrojs/markdown-satteri resolved ${resolved.satteri}, 0.4.10 is required`)

// astro and @astrojs/mdx each ask for this processor. When their ranges do not meet, npm locks a
// second copy, which builds the .mdx pages with another version than the .md pages, and the
// version above does not show it.
const lock = JSON.parse(await readFile(here('../package-lock.json'), 'utf8'))
const processors = Object.keys(lock.packages).filter((p) => p.endsWith('node_modules/@astrojs/markdown-satteri'))
if (processors.length !== 1) {
  fail(`@astrojs/markdown-satteri must be locked once, found: ${processors.join(', ') || 'none'}`)
}

const config = await readFile(here('../astro.config.mjs'), 'utf8')
if (!/^[\t ]*compressHTML:\s*true,?$/m.test(config)) {
  fail('astro.config.mjs must set compressHTML: true (Astro 6 HTML whitespace)')
}
if (!config.includes("from '@astrojs/sitemap'")) {
  fail('astro.config.mjs must import @astrojs/sitemap directly')
}

const required = [
  'start/quickstart/index.html',
  'es/start/quickstart/index.html',
  'zh/start/quickstart/index.html',
  'ru/start/quickstart/index.html',
  'ja/start/quickstart/index.html',
  'de/start/quickstart/index.html',
  'fr/start/quickstart/index.html',
  'reference/api/index.html',
  'reference/api-beta/index.html',
]
for (const rel of required) {
  if (!existsSync(`${DIST}/${rel}`)) fail(`built route is missing: ${rel}`)
}

function html(rel) {
  return readFile(`${DIST}/${rel}`, 'utf8')
}

const en = await html('start/quickstart/index.html')
if (!en.includes('sl-menu-button')) fail('Starlight 0.42: .sl-menu-button is missing in quickstart')
if (en.includes('starlight-menu-button')) fail('Starlight 0.39 mobile markup is still present (starlight-menu-button)')
if (en.includes('data-mobile-menu-expanded')) fail('data-mobile-menu-expanded is still present, removed in Starlight 0.42')
if (!en.includes('popovertarget="starlight__sidebar"')) {
  fail('the mobile menu button does not point at the starlight__sidebar popover')
}
if (!en.includes('pagefind')) fail('pagefind is missing in quickstart')
if (!en.includes('starlight-theme-select')) fail('the theme selector is missing')
if (!en.includes('--olv-font')) fail('the brand font variables are missing')
if (!en.includes('font-display:optional')) fail('the artifact does not emit font-display:optional')
if (/font-display:\s*swap/.test(en)) fail('font-display:swap remains in quickstart')
if (!en.includes('Olivares')) fail('the Olivares brand is missing in quickstart')
if (!en.includes('lang="en"')) fail('English quickstart does not declare lang=en')

const es = await html('es/start/quickstart/index.html')
if (!es.includes('lang="es"')) fail('Spanish quickstart does not declare lang=es')
if (!es.includes('sl-mt-banner')) fail('the translation notice is missing in /es/start/quickstart/')
if (!es.includes('Traducci\u00f3n autom\u00e1tica')) {
  fail('the translation notice does not keep the Spanish text')
}

const ru = await html('ru/start/quickstart/index.html')
if (!ru.includes('lang="ru"')) fail('Russian quickstart does not declare lang=ru')
if (!/unicode-range:[^;}"]*U\+0400-045F/i.test(ru)) {
  fail('Russian quickstart declares no Cyrillic @font-face unicode-range (check font subsets in astro.config.mjs)')
}
const fontsDir = `${DIST}/_astro/fonts`
if (!existsSync(fontsDir)) fail('dist/_astro/fonts is missing')
const fontFiles = readdirSync(fontsDir).filter((n) => n.endsWith('.woff2'))
if (fontFiles.length < 16) {
  fail(`dist/_astro/fonts has ${fontFiles.length} woff2 files, expected at least 16 (all Fontsource subsets)`)
}

if (existsSync(`${DIST}/2026-06`)) fail('the retired 2026-06 snapshot is built again; it must answer 301 through public/_redirects')
const liveRobots = /name="robots" content="noindex/.test(en)
if (liveRobots) fail('the live quickstart must not carry noindex')

const sitemap0 = `${DIST}/sitemap-0.xml`
if (!existsSync(sitemap0)) cannot('dist/sitemap-0.xml is missing')
const sitemap = await readFile(sitemap0, 'utf8')
if (sitemap.includes('2026-06')) fail('the sitemap includes /2026-06/ URLs of the retired snapshot')
if (sitemap.includes('/reference/api/operations/')) {
  fail('the sitemap includes generated /reference/api/operations/ pages')
}
if (sitemap.includes('/reference/api-beta/operations/')) {
  fail('the sitemap includes generated /reference/api-beta/operations/ pages')
}

const apiOps = `${DIST}/reference/api/operations`
const betaOps = `${DIST}/reference/api-beta/operations`
if (!existsSync(apiOps)) fail('dist/reference/api/operations is missing')
if (!existsSync(betaOps)) fail('dist/reference/api-beta/operations is missing')
const apiOpEntries = readdirSync(apiOps).filter((n) => n.endsWith('.html') || existsSync(`${apiOps}/${n}/index.html`))
const betaOpEntries = readdirSync(betaOps).filter((n) => n.endsWith('.html') || existsSync(`${betaOps}/${n}/index.html`))
const apiCount = apiOpEntries.length
const betaCount = betaOpEntries.length
if (apiCount < 1) fail('the stable reference has no rendered operations')
if (betaCount < 1) fail('the beta reference has no rendered operations')

const sampleApiOp = apiOpEntries[0].endsWith('.html')
  ? `reference/api/operations/${apiOpEntries[0]}`
  : `reference/api/operations/${apiOpEntries[0]}/index.html`
const sampleBetaOp = betaOpEntries[0].endsWith('.html')
  ? `reference/api-beta/operations/${betaOpEntries[0]}`
  : `reference/api-beta/operations/${betaOpEntries[0]}/index.html`
if (!/name="robots" content="noindex, follow"/.test(await html(sampleApiOp))) {
  fail(`${sampleApiOp} must carry meta robots noindex, follow`)
}
if (!/name="robots" content="noindex, follow"/.test(await html(sampleBetaOp))) {
  fail(`${sampleBetaOp} must carry meta robots noindex, follow`)
}
if (/name="robots" content="noindex/.test(await html('reference/api/index.html'))) {
  fail('reference/api/index.html overview must stay indexable (no noindex)')
}

console.log(
  `✓ astro7-compat: astro ${resolved.astro}, starlight ${resolved.starlight}, ` +
    `openapi ${resolved.openapi}, versions ${resolved.versions}; ` +
    `compressHTML true; menu 0.42; 7 locales; API ${apiCount}+${betaCount} ops.`,
)
process.exit(0)
