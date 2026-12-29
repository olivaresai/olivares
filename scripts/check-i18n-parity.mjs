// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// check-i18n-parity.mjs — fail if any console UI language drifts from English.
//
// The console ships 11 languages (en/es/zh/ja/de/ru/fr/it/ko/uk/pt). Every
// language MUST carry the same key set as English, or i18next falls back to
// English *silently* — an untranslated string ships looking translated. This
// check makes that drift a hard error in the push gate + mainline-ci.
//
// It verifies, for every namespace (the five foundation files + every feature's
// i18n bundle) and every language:
//   1. Key parity — the same non-plural keys as English (no missing, no extra).
//   2. Plural correctness — for each English plural base, the language carries
//      EXACTLY its CLDR cardinal categories (Intl.PluralRules): zh/ja/ko → {other},
//      de → {one, other}, es/fr/it → {one, many, other},
//      ru → {one, few, many, other}.
//      (So this is NOT naive key-equality: a plural key set differs by language
//      *by design*, and getting it wrong is itself a bug we catch.)
//   3. Placeholder parity — require the matching English form's variables and
//      <component> tags. Plurals may also use variables from other English forms
//      in that group (e.g. a count where English says "once"), but a category
//      that selects integers other than 1 (ru "one" covers 21) keeps English's
//      other-form variables, so the count cannot be dropped.
//   4. No duplicate keys — a key written twice in one object of a file, which
//      JSON.parse resolves silently to the later value (i18n-duplicate-keys.mjs).
//
// Usage:
//   node scripts/check-i18n-parity.mjs            # full scan, exits 1 on drift
//   node scripts/check-i18n-parity.mjs --file P   # check one locale file vs its en sibling
//   node scripts/check-i18n-parity.mjs --summary  # also print per-language counts
//
// Pure Node (no deps); run from the repo root.

import { checkEnglishCopies } from './i18n-english-copies.mjs'
import { duplicateKeys } from './i18n-duplicate-keys.mjs'
import fs from 'node:fs'
import path from 'node:path'
import process from 'node:process'

const ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname), '..')
const WEB = path.join(ROOT, 'web')
const LOCALES = path.join(WEB, 'src/lib/i18n/locales')
const FEATURES = path.join(WEB, 'src/features')

// Check both trees before starting. If either is missing after a partial clone,
// rename or wrong working directory, readdirSync throws and Node exits 1, falsely
// suggesting a broken gate. Return 2 instead and name the missing path.
for (const [nombre, dir] of [
  ['LOCALES', LOCALES],
  ['FEATURES', FEATURES],
]) {
  if (!fs.existsSync(dir)) {
    console.error(
      `⛔ i18n parity: COULD NOT LOOK — ${nombre} does not exist (${dir}). No languages were ` +
        `compared, so parity remains unverified.`,
    )
    process.exit(2)
  }
}
const FOUNDATION_NS = ['common', 'nav', 'auth', 'errors', 'settings']
const CANON = 'en'
const PLURAL_SUFFIX = /_(zero|one|two|few|many|other)$/

const args = new Set(process.argv.slice(2))
const SUMMARY = args.delete('--summary')
const fileFlagIdx = process.argv.indexOf('--file')
const SINGLE = fileFlagIdx !== -1 ? process.argv[fileFlagIdx + 1] : null

/** CLDR cardinal plural categories for a language (no hardcoded tables). */
const catsCache = new Map()
function pluralCats(lang) {
  if (!catsCache.has(lang))
    catsCache.set(
      lang,
      new Set(new Intl.PluralRules(lang, { type: 'cardinal' }).resolvedOptions().pluralCategories),
    )
  return catsCache.get(lang)
}

/**
 * True when `cat` selects an integer other than 1 (ru "one" also selects 21, 31, ...).
 * Such a form cannot drop the count the way English "Compacted once" does.
 */
const wideCache = new Map()
function selectsMoreThanOne(lang, cat) {
  const key = `${lang}/${cat}`
  if (!wideCache.has(key)) {
    const rules = new Intl.PluralRules(lang, { type: 'cardinal' })
    wideCache.set(key, Array.from({ length: 999 }, (_, i) => i + 2).some((n) => rules.select(n) === cat))
  }
  return wideCache.get(key)
}

function readJSON(p) {
  // ⛔ A missing or unreadable locale file is a DEFECT of the tree (rc 1), not a blind spot:
  //    if the English reference is missing there is nothing to compare against, and that is something to
  //    fix. What is not acceptable is exiting with a Node trace, which reads as «the gate has
  //    broken» instead of as a verdict on the tree.
  try {
    return JSON.parse(fs.readFileSync(p, 'utf8'))
  } catch (e) {
    console.error(
      `✗ i18n parity: could not read ${p} — ${e instanceof Error ? e.message : String(e)}. ` +
        `A missing locale or invalid JSON prevents comparison: fix it or remove it.`,
    )
    process.exit(1)
  }
}

// A key written twice in one object: JSON.parse keeps the later value and drops the earlier
// one without a word, so the parsed comparisons below cannot see it (i18n-duplicate-keys.mjs).
function duplicatesIn(p) {
  return duplicateKeys(fs.readFileSync(p, 'utf8')).map(
    (d) =>
      `${rel(p)}:${d.line}: duplicate key ${d.path}: a later value silently replaces the earlier one`,
  )
}

/**
 * Flatten a locale object into:
 *   regular: Map<dottedPath, string>      — non-plural leaves
 *   plurals: Map<dottedBase, Map<cat,str>> — plural groups (base → {cat: value})
 * A plural group at a level = sibling keys `<base>_<cat>` where `<base>_other` exists.
 */
function flatten(obj, prefix = '', regular = new Map(), plurals = new Map()) {
  // Identify plural bases at this level (need an `_other` sibling).
  const otherBases = new Set()
  for (const k of Object.keys(obj)) {
    const m = k.match(PLURAL_SUFFIX)
    if (m && m[1] === 'other') otherBases.add(k.slice(0, m.index))
  }
  for (const k of Object.keys(obj)) {
    const v = obj[k]
    const m = k.match(PLURAL_SUFFIX)
    if (m && otherBases.has(k.slice(0, m.index))) {
      const base = prefix + k.slice(0, m.index)
      if (!plurals.has(base)) plurals.set(base, new Map())
      plurals.get(base).set(m[1], v)
      continue
    }
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      flatten(v, prefix + k + '.', regular, plurals)
    } else {
      regular.set(prefix + k, v)
    }
  }
  return { regular, plurals }
}

/**
 * Interpolation variables ({{x}}, {{x, fmt}}) and React `<Trans>` component tag
 * names. Only GENUINE component tags are returned — a name that appears as a
 * matched pair (`<x>…</x>`) or self-closing (`<x/>`). A lone `<x>` with no close
 * is literal placeholder hint text (e.g. `<scheme>:<locator>` in deploy), which a
 * translator may legitimately localize, so it is NOT enforced.
 */
function tokensOf(value) {
  const vars = new Set()
  if (typeof value !== 'string') return { vars, tags: new Set() }
  for (const m of value.matchAll(/\{\{([^}]+)\}\}/g)) vars.add(m[1].split(/[,}]/)[0].trim())
  const opens = new Set()
  const closes = new Set()
  const selfClosing = new Set()
  for (const m of value.matchAll(/<(\/?)\s*([a-zA-Z][\w-]*)([^>]*)>/g)) {
    const [, slash, name, rest] = m
    if (slash) closes.add(name)
    else if (/\/\s*$/.test(rest)) selfClosing.add(name)
    else opens.add(name)
  }
  const tags = new Set(selfClosing)
  for (const n of opens) if (closes.has(n)) tags.add(n)
  return { vars, tags }
}

const diff = (a, b) => [...a].filter((x) => !b.has(x)) // members of a not in b

/** Compare one language namespace against the English canonical. Returns problems[]. */
function compareNs(nsId, lang, enObj, langObj) {
  const problems = []
  const en = flatten(enObj)
  const lg = flatten(langObj)
  const cats = pluralCats(lang)

  // 1. Regular keys: exact set parity.
  for (const k of diff(new Set(en.regular.keys()), new Set(lg.regular.keys())))
    problems.push(`missing key: ${k}`)
  for (const k of diff(new Set(lg.regular.keys()), new Set(en.regular.keys())))
    problems.push(`extra key: ${k}`)

  // 2. Plural bases + correct CLDR categories.
  const enBases = new Set(en.plurals.keys())
  const lgBases = new Set(lg.plurals.keys())
  for (const b of diff(enBases, lgBases)) problems.push(`missing plural base: ${b}`)
  for (const b of diff(lgBases, enBases)) problems.push(`extra plural base: ${b}`)
  for (const b of [...enBases].filter((x) => lgBases.has(x))) {
    const present = new Set(lg.plurals.get(b).keys())
    for (const c of diff(cats, present)) problems.push(`plural ${b}: missing _${c} (CLDR ${lang})`)
    for (const c of diff(present, cats)) problems.push(`plural ${b}: unexpected _${c} (not a ${lang} CLDR category)`)
  }

  // 3. Placeholder/tag parity (only for keys present in both; structural gaps are
  //    already reported above). Match English's category when available;
  //    additional CLDR categories use `_other`.
  for (const [k, enVal] of en.regular) {
    if (!lg.regular.has(k)) continue
    placeholderProblems(k, enVal, lg.regular.get(k), problems)
  }
  for (const b of [...enBases].filter((x) => lgBases.has(x))) {
    const enForms = en.plurals.get(b)
    const allowedVars = new Set([...enForms.values()].flatMap((value) => [...tokensOf(value).vars]))
    const countVars = tokensOf(enForms.get('other')).vars
    for (const [cat, val] of lg.plurals.get(b)) {
      // A form with no required variables must still be text: "" and null render blank.
      if (typeof val !== 'string' || val.trim() === '') problems.push(`${b}_${cat}: empty translation`)
      placeholderProblems(`${b}_${cat}`, enForms.get(cat) ?? enForms.get('other'), val, problems, allowedVars,
        selectsMoreThanOne(lang, cat) ? countVars : undefined)
    }
  }

  return problems.map((p) => `[${nsId}/${lang}] ${p}`)
}

function placeholderProblems(key, enVal, langVal, problems, allowedVars, extraRequiredVars = []) {
  const a = tokensOf(enVal)
  const b = tokensOf(langVal)
  for (const v of diff(new Set([...a.vars, ...extraRequiredVars]), b.vars)) problems.push(`${key}: missing placeholder {{${v}}}`)
  for (const v of diff(b.vars, allowedVars ?? a.vars)) problems.push(`${key}: extra placeholder {{${v}}}`)
  for (const t of diff(a.tags, b.tags)) problems.push(`${key}: missing tag <${t}>`)
  for (const t of diff(b.tags, a.tags)) problems.push(`${key}: extra tag <${t}>`)
}

/** Discover the languages present (the foundation locale dirs are the source of truth). */
function discoverLangs() {
  return fs
    .readdirSync(LOCALES, { withFileTypes: true })
    .filter((d) => d.isDirectory())
    .map((d) => d.name)
    .sort()
}

// Feature dirs that legitimately ship .tsx with NO i18n/en.json bundle. This
// allowlist is EXPLICIT: a new feature that renders UI without an i18n bundle is
// invisible to the parity scan below (discoverNamespaces only sees dirs that
// already have en.json), which is exactly how backups/ and logs/ shipped 100%
// hardcoded English. Add an entry ONLY with a reason, and remove it when the
// bundle lands.
const NO_I18N_ALLOWLIST = new Map([
  // (closed the last gaps, backups/ and logs/. Add an entry ONLY with a reason,
  // and remove it when the bundle lands.)
  //
  // navigation/ (N1, 2026-09-06) renders the SHELL's structure — the nine area
  // former directory pages and the model the left navigation and palette share — and
  // every string it paints is a key of the foundation `nav` namespace
  // (web/src/lib/i18n/locales/*/nav.json: nav.areas, nav.directory, nav.items,
  // nav.descriptions, nav.aliases), which this scan already compares across the
  // 11 languages. A second bundle would split the sidebar's vocabulary in two
  // files; the foundation catalog is where the shell's words live.
  [
    'navigation',
    'shell navigation: every string is a key of the foundation nav namespace (locales/*/nav.json), already under parity',
  ],
  // settings/ (ARCH C1 and the S seam, 2026-10-02) renders the Modules and
  // Report signing panels of the Settings page. Both call useTranslation('settings'),
  // the foundation namespace (web/src/lib/i18n/locales/*/settings.json) that the Settings
  // page already uses and this scan already compares across the 11 languages.
  [
    'settings',
    'settings panels: every string is a key of the foundation settings namespace (locales/*/settings.json), already under parity',
  ],
  // tab-access-requests/ draws one button and two messages, all keys of the foundation
  // `errors` namespace (forbidden.requestAccess, .requestSent, .requestFailed in
  // locales/*/errors.json), which this scan already compares across the 11 languages. A
  // bundle of three keys would split the forbidden-page vocabulary in two files.
  [
    'tab-access-requests',
    'access request button: every string is a key of the foundation errors namespace (locales/*/errors.json), already under parity',
  ],
  // organization-reach/ (Business, M6) draws no string of its own: its one component hands
  // the shared reach answer (features/reach/subject-reach.tsx) the organization's reader, and
  // every word on that panel is the reach feature's, which this scan already compares.
  [
    'organization-reach',
    'organization reach slot: it renders the shared reach answer panel (features/reach), whose strings are already under parity',
  ],
])

// Edition UI keeps the namespace used by its shared API and locale module.
// Each mapped directory must retain its canonical English file;
// discoverNamespaces compares every translated file under the same directory.
const FEATURE_I18N_DIRECTORIES = new Map([
  // Authorization forms reuse console's role strings; common is a foundation namespace.
  ['authorization', 'console'],
  // Source bindings, model access and agent-group forms paint console strings only
  // (useTranslation('console'), with common for the shared words).
  ['agent-groups', 'console'],
  ['model-access', 'console'],
  ['sourcescope', 'console'],
  // The rule editor paints the custom policies view of claude-policy and shares its strings.
  ['custom-policy', 'claude-policy'],
  ['compliance-packs', 'compliance'],
  ['on-demand-reports', 'reporting'],
])

/** Does this feature dir contain any .tsx (i.e. does it render UI)? */
function hasTsx(dir) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    if (e.isDirectory() && hasTsx(path.join(dir, e.name))) return true
    if (e.isFile() && e.name.endsWith('.tsx')) return true
  }
  return false
}

/** Fail-closed structural guard: every features/ dir that renders UI must
 *  carry an i18n/en.json, or be explicitly allowlisted above with a reason. */
function checkFeaturesWithoutI18n() {
  const problems = []
  for (const d of fs.readdirSync(FEATURES, { withFileTypes: true })) {
    if (!d.isDirectory()) continue
    const dir = path.join(FEATURES, d.name)
    const namespaceDir = path.join(FEATURES, FEATURE_I18N_DIRECTORIES.get(d.name) ?? d.name)
    if (fs.existsSync(path.join(namespaceDir, 'i18n', `${CANON}.json`))) continue
    if (!hasTsx(dir)) continue
    if (NO_I18N_ALLOWLIST.has(d.name) && !fs.existsSync(path.join(dir, 'i18n'))) continue
    problems.push(
      `[${d.name}] feature renders UI (.tsx) but has no ${rel(path.join(namespaceDir, 'i18n', `${CANON}.json`))} — ` +
        'every visible string must go through i18n (or allowlist the dir in ' +
        'scripts/check-i18n-parity.mjs with a reason)',
    )
  }
  return problems
}

/** Additive bundles use the namespace registered alongside their English import. */
function isRegisteredBundle(dir) {
  const registration = path.join(dir, 'index.ts')
  if (!fs.existsSync(registration)) return false
  const source = fs.readFileSync(registration, 'utf8')
  return /import\s+en\s+from\s+(['"])\.\/en\.json\1/.test(source) &&
    /registerTranslations\(\s*(['"])[^'"]+\1\s*,\s*\{\s*en(?:\s*[,}])/.test(source)
}

/** All namespaces: {id, enPath, pathFor(lang)}. */
function discoverNamespaces() {
  const out = []
  for (const ns of FOUNDATION_NS)
    out.push({
      id: ns,
      enPath: path.join(LOCALES, CANON, `${ns}.json`),
      pathFor: (l) => path.join(LOCALES, l, `${ns}.json`),
    })
  for (const d of fs.readdirSync(FEATURES).sort()) {
    const enPath = path.join(FEATURES, d, 'i18n', `${CANON}.json`)
    if (fs.existsSync(enPath))
      out.push({
        id: d,
        enPath,
        pathFor: (l) => path.join(FEATURES, d, 'i18n', `${l}.json`),
      })
  }
  function registeredBundles(dir) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (!entry.isDirectory()) continue
      const child = path.join(dir, entry.name)
      if (entry.name !== 'i18n' && isRegisteredBundle(child)) {
        out.push({
          id: path.relative(FEATURES, child),
          enPath: path.join(child, `${CANON}.json`),
          pathFor: (l) => path.join(child, `${l}.json`),
        })
      }
      registeredBundles(child)
    }
  }
  registeredBundles(FEATURES)
  return out
}

function rel(p) {
  return path.relative(ROOT, p)
}

// ── Single-file mode (used by the translation workflow's verify stage) ────────
if (SINGLE) {
  const abs = path.resolve(SINGLE)
  const dir = path.dirname(abs)
  let enPath, id, theLang
  if (path.basename(dir) === 'i18n' || isRegisteredBundle(dir)) {
    // feature: features/<feat>/i18n/<lang>.json
    theLang = path.basename(abs, '.json')
    id = path.basename(path.dirname(dir))
    enPath = path.join(dir, `${CANON}.json`)
  } else {
    // foundation: locales/<lang>/<ns>.json
    id = path.basename(abs, '.json')
    theLang = path.basename(dir)
    enPath = path.join(LOCALES, CANON, `${id}.json`)
  }
  const problems = [
    ...duplicatesIn(enPath),
    ...duplicatesIn(abs),
    ...compareNs(id, theLang, readJSON(enPath), readJSON(abs)),
  ]
  if (problems.length) {
    console.error(`✗ i18n parity: ${problems.length} problem(s) in ${rel(abs)}`)
    for (const p of problems) console.error('  ' + p)
    process.exit(1)
  }
  console.log(`✓ i18n parity OK: ${rel(abs)} (${id}/${theLang})`)
  process.exit(0)
}

// ── Full scan ─────────────────────────────────────────────────────────────────
const langs = discoverLangs().filter((l) => l !== CANON)
const namespaces = discoverNamespaces()
const allProblems = [...checkFeaturesWithoutI18n(), ...checkEnglishCopies(ROOT)]
const perLang = Object.fromEntries(
  langs.map((l) => [
    l,
    allProblems.filter((p) => p.startsWith(`[${l}/`) || p.startsWith(`[${l}]`)).length,
  ]),
)
let checked = 0

for (const ns of namespaces) {
  const enObj = readJSON(ns.enPath)
  allProblems.push(...duplicatesIn(ns.enPath))
  for (const lang of langs) {
    const p = ns.pathFor(lang)
    if (!fs.existsSync(p)) {
      const msg = `[${ns.id}/${lang}] missing locale file: ${rel(p)}`
      allProblems.push(msg)
      perLang[lang]++
      continue
    }
    const problems = [...duplicatesIn(p), ...compareNs(ns.id, lang, enObj, readJSON(p))]
    allProblems.push(...problems)
    perLang[lang] += problems.length
    checked++
  }
}

if (SUMMARY || allProblems.length) {
  console.log(
    `i18n parity: ${namespaces.length} namespaces × ${langs.length} languages (${langs.join(', ')}) — ${checked} files checked`,
  )
  for (const l of langs) console.log(`  ${l}: ${perLang[l] ? `${perLang[l]} problem(s)` : 'OK'}`)
}

// ⛔ NOT HAVING LOOKED IS NOT PARITY. Without this guard, a scan that stops recognizing the tree's
//    layout (a renamed directory, a changed glob) finds ZERO namespaces,
//    therefore zero problems, and prints «✓ i18n parity OK — 0 namespaces» exiting 0. The gate
//    turns green having compared NOTHING, which is the worst of the three answers because it reads as
//    the best. It is the same guard that `check-client-callers.mjs` carries for the same reason.
if (namespaces.length === 0 || langs.length === 0) {
  console.error(
    `⛔ i18n parity: COULD NOT LOOK — the scan found ${namespaces.length} namespace(s) and ` +
      `${langs.length} language(s). A tree without namespaces or languages does NOT demonstrate ` +
      `parity: the scanner no longer recognizes its layout. Check FEATURES/LOCALES before ` +
      `treating this as passing.`,
  )
  process.exit(2)
}

if (allProblems.length) {
  console.error(`\n✗ i18n parity FAILED — ${allProblems.length} problem(s):\n`)
  for (const p of allProblems) console.error('  ' + p)
  console.error(
    '\nEvery language must carry the same keys as English (plurals follow CLDR).' +
      ' Fix the locale file(s) above; do not let a key fall back to English silently.',
  )
  process.exit(1)
}

console.log(`✓ i18n parity OK — ${namespaces.length} namespaces, languages: ${langs.join(', ')}`)
