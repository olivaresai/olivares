// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// export-closure: absent-by-design web/src/features/health/i18n/en.json — a file name written into the throwaway trees, never read from this checkout
// export-closure: absent-by-design web/src/features/health/i18n/fr.json — a file name written into the throwaway trees, never read from this checkout
import { test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import {
  checkEnglishCopies,
  keptEnglish,
  scanEnglishCopies,
} from './i18n-english-copies.mjs'

test('whole-value technical exceptions never excuse surrounding English prose', () => {
  assert.equal(keptEnglish('Claude Code', 'ja'), true)
  assert.equal(keptEnglish('Start Claude Code', 'ja'), false)
  assert.equal(keptEnglish('Description', 'fr'), true)
  assert.equal(keptEnglish('Description', 'ja'), false)
  assert.equal(keptEnglish('{{count}} agents', 'ja'), false)
  assert.equal(keptEnglish('{{count}}', 'ja'), true)
  // cron keeps its name in every language; a word next to it is translated.
  assert.equal(keptEnglish('Cron {{expr}} ({{tz}})', 'es'), true)
  assert.equal(keptEnglish('Cron {{expr}} in {{tz}}', 'es'), false)
})

test('company and product names are proper nouns in every language, and only as a whole value', () => {
  for (const lang of ['de', 'es', 'fr', 'it', 'ja', 'ko', 'pt', 'ru', 'uk', 'zh']) {
    for (const name of ['Google', 'Cursor', 'Cloudflare', 'Antigravity', 'Antigravity ACP'])
      assert.equal(keptEnglish(name, lang), true, `${name} in ${lang}`)
    assert.equal(keptEnglish('Google account', lang), false)
    assert.equal(keptEnglish('Cursor position', lang), false)
    assert.equal(keptEnglish('Start Antigravity ACP', lang), false)
  }
})

test('the settings language hint is the same in every catalog and is not a copy', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'english-copies-'))
  function write(file, value) {
    const target = path.join(root, file)
    fs.mkdirSync(path.dirname(target), { recursive: true })
    fs.writeFileSync(target, JSON.stringify(value))
  }
  try {
    const hint = 'English, Deutsch, Français.'
    write('web/src/lib/i18n/locales/en/settings.json', {
      general: { languageHint: hint, save: 'Save' },
    })
    write('web/src/lib/i18n/locales/fr/settings.json', {
      general: { languageHint: hint, save: 'Save' },
    })
    write('web/src/features/health/i18n/en.json', {})
    write('web/src/features/health/i18n/fr.json', {})
    const copies = scanEnglishCopies(root).fr.community
    assert.deepEqual(Object.keys(copies), [
      'web/src/lib/i18n/locales/fr/settings.json:general.save',
    ])
  } finally {
    fs.rmSync(root, { recursive: true, force: true })
  }
})

test('the Community ratchet rejects new copies, including nested bundles and plural forms', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'english-copies-'))
  function write(file, value) {
    const target = path.join(root, file)
    fs.mkdirSync(path.dirname(target), { recursive: true })
    fs.writeFileSync(target, JSON.stringify(value))
  }
  try {
    write('web/src/lib/i18n/locales/en/common.json', { save: 'Save' })
    write('web/src/lib/i18n/locales/fr/common.json', { save: 'Enregistrer' })
    write('web/src/features/sessions/additive/en.json', {
      count_other: '{{count}} files',
    })
    write('web/src/features/sessions/additive/fr.json', {
      count_many: '{{count}} files',
    })
    write('web/src/features/health/i18n/en.json', { save: 'Save' })
    write('web/src/features/health/i18n/fr.json', { save: 'Save' })
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation: [], paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    const copies = scanEnglishCopies(root).fr
    assert.equal(Object.keys(copies.community).length, 1)
    assert.equal(Object.keys(copies.paid).length, 1)
    assert.match(checkEnglishCopies(root)[0], /new English copy/)
    write('scripts/i18n-english-baseline.json', {
      fr: { community: Object.keys(copies.community), navigation: [], paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    assert.match(checkEnglishCopies(root)[0], /baseline must not increase/)
    write('web/src/features/sessions/additive/fr.json', {
      count_many: '{{count}} fichiers',
    })
    assert.ok(
      checkEnglishCopies(root).some((problem) =>
        /remove resolved/.test(problem),
      ),
    )
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation: [], paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    assert.deepEqual(checkEnglishCopies(root), [])
    write('web/src/lib/i18n/locales/en/nav.json', { start: 'Start here' })
    write('web/src/lib/i18n/locales/fr/nav.json', { start: 'Start here' })
    assert.match(checkEnglishCopies(root)[0], /navigation.*new English copy/)
    const navigation = Object.keys(scanEnglishCopies(root).fr.navigation)
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation, paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    assert.deepEqual(checkEnglishCopies(root), [])
    write('web/src/lib/i18n/locales/fr/nav.json', { start: 'Commencer ici' })
    assert.match(checkEnglishCopies(root)[0], /remove resolved/)
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation: [], paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    write('web/src/lib/i18n/locales/fr/common.json', { save: 'Save' })
    assert.match(checkEnglishCopies(root)[0], /new English copy/)
    fs.rmSync(path.join(root, 'web/src/lib/i18n/locales/fr/common.json'))
    assert.deepEqual(checkEnglishCopies(root), [])
  } finally {
    fs.rmSync(root, { recursive: true, force: true })
  }
})

test('protocol-bindings and finops are gated at zero; the other Engineer/Business folders hold a baseline that only falls', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'english-copies-'))
  function write(file, value) {
    const target = path.join(root, file)
    fs.mkdirSync(path.dirname(target), { recursive: true })
    fs.writeFileSync(target, JSON.stringify(value))
  }
  try {
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation: [], paid: [] },
    })
    write('web/src/lib/i18n/locales/en/common.json', { save: 'Save' })
    write('web/src/lib/i18n/locales/fr/common.json', { save: 'Enregistrer' })
    for (const feature of ['finops', 'protocol-bindings', 'health']) {
      write(`web/src/features/${feature}/i18n/en.json`, { save: 'Save' })
      write(`web/src/features/${feature}/i18n/fr.json`, { save: 'Save' })
    }
    const copies = scanEnglishCopies(root).fr
    assert.equal(Object.keys(copies.translatedPaid).length, 2)
    assert.equal(Object.keys(copies.paid).length, 1)
    const problems = checkEnglishCopies(root)
    assert.equal(problems.length, 3)
    assert.equal(problems.filter((p) => /translatedPaid.*new English copy/.test(p)).length, 2)
    // A new English copy in another Engineer/Business catalog fails as well.
    assert.ok(
      problems.includes('[fr/paid] new English copy: web/src/features/health/i18n/fr.json:save'),
      problems.join('\n'),
    )
    for (const feature of ['finops', 'protocol-bindings'])
      write(`web/src/features/${feature}/i18n/fr.json`, { save: 'Enregistrer' })
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation: [], paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    assert.deepEqual(checkEnglishCopies(root), [])
    // A translated copy must leave the baseline, so the list only falls.
    write('web/src/features/health/i18n/fr.json', { save: 'Enregistrer' })
    assert.deepEqual(checkEnglishCopies(root), [
      '[fr/paid] remove resolved copy: web/src/features/health/i18n/fr.json:save',
    ])
    // A language with no paid baseline is a problem, never a pass.
    write('scripts/i18n-english-baseline.json', { fr: { community: [], navigation: [] } })
    assert.deepEqual(checkEnglishCopies(root), ['[fr/paid] missing English-copy baseline'])
    // The Community export ships scripts/ and this baseline but withholds most paid folders:
    // a listed copy whose catalog the tree does not hold is not resolved there. In the
    // development tree a listed file that is gone is resolved, and its row must go.
    write('web/src/features/health/i18n/fr.json', { save: 'Save' })
    write('scripts/i18n-english-baseline.json', {
      fr: { community: [], navigation: [], paid: ['web/src/features/health/i18n/fr.json:save'] },
    })
    fs.rmSync(path.join(root, 'web/src/features/health'), { recursive: true })
    assert.deepEqual(checkEnglishCopies(root), [
      '[fr/paid] remove resolved copy: web/src/features/health/i18n/fr.json:save',
    ])
    write('.olivares-public-export', {})
    assert.deepEqual(checkEnglishCopies(root), [])
    // A held catalog is still checked in the export: a new copy fails there too.
    write('web/src/features/health/i18n/en.json', { save: 'Save', cancel: 'Cancel' })
    write('web/src/features/health/i18n/fr.json', { save: 'Save', cancel: 'Cancel' })
    assert.deepEqual(checkEnglishCopies(root), [
      '[fr/paid] new English copy: web/src/features/health/i18n/fr.json:cancel',
    ])
  } finally {
    fs.rmSync(root, { recursive: true, force: true })
  }
})

test('loanwords and the token abbreviation are kept only in the languages that write them', () => {
  const kept = {
    de: ['Debug', 'Info', 'Release', 'Secrets'],
    fr: ['Activation', 'Confinement', 'Intact', 'Service (API)'],
    it: ['Debug', 'Info', 'Release', 'Database', 'Provider', 'Workspace'],
    es: ['{{value}} tok', 'Σ {{value}} tok'],
    pt: ['{{value}} tok', 'Σ {{value}} tok'],
  }
  for (const [lang, values] of Object.entries(kept))
    for (const value of values)
      assert.equal(keptEnglish(value, lang), true, `${value} in ${lang}`)
  // The same words are fallbacks in the languages whose catalogs translate them.
  assert.equal(keptEnglish('Info', 'fr'), false)
  assert.equal(keptEnglish('Info', 'es'), false)
  assert.equal(keptEnglish('Debug', 'pt'), false)
  assert.equal(keptEnglish('Secrets', 'it'), false)
  assert.equal(keptEnglish('Provider', 'de'), false)
  assert.equal(keptEnglish('Raw', 'ja'), false)
  assert.equal(keptEnglish('{{value}} tok', 'ja'), false)
  assert.equal(keptEnglish('Activation', 'ja'), false)
})

test('the three edition names are product names in every language, as a whole value only', () => {
  const names = [
    'Olivares AI Community',
    'Olivares AI Engineer',
    'Olivares AI Business',
  ]
  for (const lang of ['de', 'es', 'fr', 'it', 'ja', 'ko', 'pt', 'ru', 'uk', 'zh']) {
    for (const name of names)
      assert.equal(keptEnglish(name, lang), true, `${name} in ${lang}`)
    assert.equal(keptEnglish('Olivares AI Business plan', lang), false)
    assert.equal(keptEnglish('Upgrade to Olivares AI Engineer', lang), false)
  }
})

test('the four Business family names are product names in every language, as a whole value only', () => {
  const families = [
    'Regulated Operations',
    'AI Runtime Security',
    'Compliance Packs',
    'Identity & Scale',
  ]
  for (const lang of ['de', 'es', 'fr', 'it', 'ja', 'ko', 'pt', 'ru', 'uk', 'zh']) {
    for (const name of families)
      assert.equal(keptEnglish(name, lang), true, `${name} in ${lang}`)
    assert.equal(keptEnglish('Regulated Operations are off', lang), false)
    assert.equal(keptEnglish('Compliance Packs and more', lang), false)
  }
})
