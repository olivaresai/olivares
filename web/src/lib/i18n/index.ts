// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { preferenceStorage } from '@/lib/preference-storage'
import i18n, { type BackendModule, type ResourceKey } from 'i18next'
import { initReactI18next } from 'react-i18next'
import LanguageDetector from 'i18next-browser-languagedetector'

import enCommon from './locales/en/common.json'
import enNav from './locales/en/nav.json'
import enAuth from './locales/en/auth.json'
import enErrors from './locales/en/errors.json'
import enSettings from './locales/en/settings.json'

// Non-English foundation and edition-nav dictionary URLs live in ./dictionary-urls, loaded
// lazily when another language is requested so neither the startup graph nor English-only
// tests pull in the other ten languages' URL modules.
let urlsLoad: Promise<typeof import('./dictionary-urls')> | undefined
function loadDictionaryUrls() {
  if (!urlsLoad) {
    urlsLoad = import('./dictionary-urls').catch((error: unknown) => {
      urlsLoad = undefined
      throw error
    })
  }
  return urlsLoad
}

/**
 * i18n foundation. The console shipped EN + ES from day one (ES = Spain)
 * added ZH (Simplified) / JA / DE / RU / FR for the public launch, then IT, KO, UK and PT. The console bundles
 * the English foundation namespaces below and fetches the active language's; a feature-module adds its OWN
 * namespace (no key collisions) by calling `registerTranslations('<module>', …)`
 * from its feature registration, so its strings live beside its code.
 *
 * Every language MUST carry the same key set as English — a missing key would
 * fall back to English silently. `scripts/check-i18n-parity.mjs` (in the push gate
 * + mainline-ci) and `parity.test.ts` fail on any missing/extra key or placeholder
 * drift, so the fallback can never hide an untranslated string in review.
 *
 * NO hardcoded user-facing strings anywhere — everything goes through a key.
 */
export const SUPPORTED_LANGUAGES = [
  { code: 'en', label: 'English' },
  // language-data-begin: the Spanish endonym of the language option
  { code: 'es', label: 'Español' },
  // language-data-end
  { code: 'zh', label: '中文' },
  { code: 'ja', label: '日本語' },
  { code: 'de', label: 'Deutsch' },
  { code: 'ru', label: 'Русский' },
  { code: 'fr', label: 'Français' },
  { code: 'it', label: 'Italiano' },
  { code: 'ko', label: '한국어' },
  { code: 'uk', label: 'Українська' },
  { code: 'pt', label: 'Português' },
] as const

export type LanguageCode = (typeof SUPPORTED_LANGUAGES)[number]['code']

/** Ordered list of language codes — the canonical parity set. */
export const LANGUAGE_CODES = SUPPORTED_LANGUAGES.map(
  (l) => l.code,
) as readonly LanguageCode[]

/** Foundation namespaces available at init. Features add theirs at runtime. */
export const FOUNDATION_NAMESPACES = [
  'common',
  'nav',
  'auth',
  'errors',
  'settings',
] as const

/**
 * THE NAVIGATION LABELS OF THE EDITION FOLDERS. The
 * locales' nav.json holds Community labels only. A console folder placed above
 * Community keeps its views' labels (`items`, `descriptions`, `commandActions`,
 * `aliases`) with its source, in `features/<dir>/i18n/<language>/nav.json`; the export
 * withholds the folder and its labels with it, and a tree that holds it merges them into
 * each language's `nav`: English's here, before the first render reads `nav:`, and every
 * other language's as its dictionary arrives (dictionaryBackend).
 */
type NavGroups = Record<string, Record<string, unknown>>
const EDITION_NAV_EN = import.meta.glob<NavGroups>(
  '../../features/*/i18n/en/nav.json',
  { eager: true, import: 'default' },
)

/** Merge edition folder `nav` dictionaries into one language's base `nav` dictionary. */
export function mergeEditionNav(
  nav: ResourceKey,
  additions: Iterable<NavGroups>,
): ResourceKey {
  let merged = nav as NavGroups
  for (const groups of additions) {
    merged = { ...merged }
    for (const [group, entries] of Object.entries(groups))
      merged[group] = { ...merged[group], ...entries }
  }
  return merged as ResourceKey
}

// English stays bundled: it is the fallback, and the console reads it offline. The other
// languages are fetched, not imported: a failed import stays failed in the browser until the
// page reloads; a fetch is simply made again.
const english: Readonly<Record<string, ResourceKey>> = {
  common: enCommon,
  nav: mergeEditionNav(enNav, Object.values(EDITION_NAV_EN)),
  auth: enAuth,
  errors: enErrors,
  settings: enSettings,
}

async function fetchDictionary(url: string): Promise<ResourceKey> {
  const response = await fetch(url, { credentials: 'same-origin' })
  if (!response.ok)
    throw new Error(`Translation resource answered ${response.status}`)
  return (await response.json()) as ResourceKey
}

// A feature's dictionaries other than English, by language, for each registration of its
// namespace (an edition extension may add a second one).
const featureUrls = new Map<string, Array<Partial<Record<string, string>>>>()
// One fetch per dictionary file; a failed one is forgotten, so choosing the language again
// fetches it again.
const featureLoads = new Map<string, Promise<boolean>>()

function loadFeatureFile(
  language: string,
  namespace: string,
  url: string,
): Promise<boolean> {
  let load = featureLoads.get(url)
  if (!load) {
    load = fetchDictionary(url).then(
      (bundle) => {
        i18n.addResourceBundle(language, namespace, bundle, true, false)
        return true
      },
      () => {
        featureLoads.delete(url)
        return false
      },
    )
    featureLoads.set(url, load)
  }
  return load
}

/** Fetches a registered feature namespace in one language; true when every file arrived. */
async function loadFeature(
  language: string,
  namespace: string,
): Promise<boolean> {
  const loads = (featureUrls.get(namespace) ?? []).flatMap((byLanguage) => {
    const url = byLanguage[language]
    return url ? [loadFeatureFile(language, namespace, url)] : []
  })
  return (await Promise.all(loads)).every(Boolean)
}

export const dictionaryBackend: BackendModule = {
  type: 'backend',
  init() {},
  read(language, namespace, callback) {
    if (language === 'en' && english[namespace]) {
      callback(null, english[namespace])
      return
    }
    if (featureUrls.has(namespace)) {
      void loadFeature(language, namespace).then((loaded) =>
        loaded
          ? callback(null, i18n.getResourceBundle(language, namespace) ?? {})
          : callback(new Error('Translation resource could not load'), true),
      )
      return
    }
    void loadDictionaryUrls().then(
      ({ dictionaryUrls, editionNavUrls }) => {
        const url = dictionaryUrls[`./locales/${language}/${namespace}.json`]
        if (!url) {
          callback(new Error('Translation resource is not available'), false)
          return
        }
        if (namespace !== 'nav') {
          void fetchDictionary(url).then(
            (bundle) => callback(null, bundle),
            (error: unknown) =>
              callback(
                error instanceof Error
                  ? error
                  : new Error('Translation resource could not load'),
                true,
              ),
          )
          return
        }
        const navUrls = Object.entries(editionNavUrls)
          .filter(([file]) => file.split('/').at(-2) === language)
          .map(([, navUrl]) => navUrl)
        void Promise.all([
          fetchDictionary(url),
          ...navUrls.map(
            (navUrl) => fetchDictionary(navUrl) as Promise<NavGroups>,
          ),
        ]).then(
          ([bundle, ...editions]) =>
            callback(null, mergeEditionNav(bundle, editions)),
          (error: unknown) =>
            callback(
              error instanceof Error
                ? error
                : new Error('Translation resource could not load'),
              true,
            ),
        )
      },
      (error: unknown) =>
        callback(
          error instanceof Error
            ? error
            : new Error('Translation resource could not load'),
          true,
        ),
    )
  },
}

export const i18nReady = i18n
  .use(LanguageDetector)
  .use(dictionaryBackend)
  .use(initReactI18next)
  .init({
    resources: { en: { ...english } },
    partialBundledLanguages: true,
    // Retry on language selection or reload, without delaying fallback.
    maxRetries: 0,
    fallbackLng: 'en',
    supportedLngs: LANGUAGE_CODES as unknown as string[],
    // Resolve region/script variants to the base language: en-US→en, zh-CN/zh-Hans→zh.
    load: 'languageOnly',
    nonExplicitSupportedLngs: true,
    defaultNS: 'common',
    // A copy: i18next appends every namespace it loads to options.ns, and the foundation
    // list must stay the five namespaces it names.
    ns: [...FOUNDATION_NAMESPACES],
    interpolation: { escapeValue: false },
    returnNull: false,
    react: { useSuspense: false },
    detection: {
      order: ['localStorage', 'navigator', 'htmlTag'],
      caches: [],
      lookupLocalStorage: 'olivares.lang',
    },
  })

// Keep the document language in sync (a11y + correct hyphenation/quotes).
function syncHtmlLang(lng: string) {
  if (typeof document !== 'undefined') document.documentElement.lang = lng
}
syncHtmlLang(i18n.resolvedLanguage ?? i18n.language)
i18n.on('languageChanged', syncHtmlLang)

// The person's latest choice wins: a dictionary that arrives late must not switch back to it.
let latestChoice = 0

/** Switch UI language (kept in the user's server preferences). The language's foundation
 * dictionaries, and those of every feature loaded so far, that are not here yet (never chosen,
 * or offline before) are fetched first:
 * i18next never reads a failed namespace a second time, and loading before switching keeps the
 * words and the language together. */
export async function setLanguage(
  code: LanguageCode,
  remember = true,
): Promise<void> {
  const epoch = preferenceStorage.epoch
  const choice = ++latestChoice
  const missing = FOUNDATION_NAMESPACES.filter(
    (namespace) => !i18n.hasResourceBundle(code, namespace),
  )
  await Promise.all([
    missing.length ? i18n.reloadResources(code, [...missing]) : undefined,
    ...[...featureUrls.keys()].map((namespace) => loadFeature(code, namespace)),
  ])
  if (choice === latestChoice && epoch === preferenceStorage.epoch) {
    await i18n.changeLanguage(code)
    if (remember) preferenceStorage.setItem('olivares.lang', code)
  }
}

/**
 * A language tag as Intl takes it. A browser or a stored choice may report a tag Intl
 * refuses with a RangeError: Chromium started with no locale set reports «en-US@posix», a
 * POSIX locale may read «pt_BR.UTF-8». The «@…» modifier and «.…» charset are dropped, «_»
 * reads as «-», and the result is the canonical BCP 47 form; anything still not a tag, an
 * empty one included, is the console's default language. Every Intl formatter, toLocale*
 * call and localeCompare locale in the console takes its locale through this,
 * currentLocale() or currentLanguage() (locale-census.test.ts holds that).
 */
export function localeTag(tag: string | null | undefined): string {
  const bare = (tag ?? '').trim().split(/[@.]/, 1)[0].replace(/_/g, '-')
  if (bare) {
    try {
      const [canonical] = Intl.getCanonicalLocales(bare)
      if (canonical) return canonical
    } catch {
      // not a BCP 47 tag: the console's default below
    }
  }
  return 'en'
}

/** The UI's locale for Intl: the language as i18next detected or the person chose it, with
 *  its region kept (en-GB dates stay day-first), made a tag Intl takes (localeTag). */
export function currentLocale(): string {
  return localeTag(i18n.language)
}

/**
 * The active UI language resolved to one of {@link SUPPORTED_LANGUAGES}: the language
 * subtag of i18next's resolved language (localeTag), or English when no supported
 * language matches, so callers always get a known code.
 */
export function currentLanguage(): LanguageCode {
  const resolved = localeTag(i18n.resolvedLanguage ?? i18n.language).split(
    '-',
    1,
  )[0]
  return (LANGUAGE_CODES.find((c) => c === resolved) ?? 'en') as LanguageCode
}

/**
 * Register a feature-module's translation bundle under its own namespace. English is required
 * (it is the fallback + parity baseline) and is bundled with the feature; the other languages
 * come as dictionary URLs (`import.meta.glob('./*.json', { query: '?url' })`), and only the
 * active language's is fetched, so a feature's chunk carries one language, not eleven.
 * The feature's `i18n/index.ts` awaits the result at the top level, so no view of it renders
 * before its words; a dictionary that cannot load leaves the feature in English and is fetched
 * again when the language is chosen again. The parity check guarantees the files are complete.
 */
export function registerTranslations(
  namespace: string,
  bundles: { en: Record<string, unknown> } & Partial<
    Record<LanguageCode, Record<string, unknown>>
  >,
  urls?: Readonly<Record<string, string>>,
): Promise<void> {
  for (const code of LANGUAGE_CODES) {
    const bundle = bundles[code]
    if (bundle) i18n.addResourceBundle(code, namespace, bundle, true, true)
  }
  if (!urls) return Promise.resolve()
  const byLanguage: Partial<Record<string, string>> = {}
  for (const [file, url] of Object.entries(urls)) {
    const language = /\/([a-z]{2})\.json$/.exec(file)?.[1]
    if (
      language &&
      language !== 'en' &&
      LANGUAGE_CODES.includes(language as LanguageCode)
    )
      byLanguage[language] = url
  }
  featureUrls.set(namespace, [
    ...(featureUrls.get(namespace) ?? []),
    byLanguage,
  ])
  const active = currentLanguage()
  return active === 'en'
    ? Promise.resolve()
    : loadFeature(active, namespace).then(() => undefined)
}

/**
 * Per-file reset used by src/test/isolate-reset.ts under `isolate: false`: the English
 * foundation bundle stays hot across files while feature namespaces and other languages
 * reset between test files. A no-op outside Vitest. It is an export, not a hook on
 * globalThis: a computed key written on the global object is an escape no static reader
 * of the console (scripts/check-console-perms.mjs) can follow.
 */
export function resetI18nForTests(): void {
  if (import.meta.env.MODE !== 'test') return
  featureUrls.clear()
  featureLoads.clear()
  latestChoice = 0
  if (i18n.store?.data) {
    i18n.store.data = { en: { ...english } }
  }
  const services = i18n.services as
    | {
        backendConnector?: { state?: Record<string, unknown> }
        translator?: { changeLanguage?: (lng: string) => void }
      }
    | undefined
  if (services?.backendConnector?.state) {
    services.backendConnector.state = {}
  }
  i18n.language = 'en'
  i18n.resolvedLanguage = 'en'
  i18n.languages = ['en']
  services?.translator?.changeLanguage?.('en')
  syncHtmlLang('en')
  if (i18n.options) {
    i18n.options.ns = [...FOUNDATION_NAMESPACES]
    i18n.options.preload = []
  }
}

export default i18n
