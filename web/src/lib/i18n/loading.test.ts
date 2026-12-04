// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { createInstance } from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { afterEach, describe, expect, it, vi } from 'vitest'
import i18n, {
  dictionaryBackend,
  FOUNDATION_NAMESPACES,
  LANGUAGE_CODES,
  registerTranslations,
  setLanguage,
} from './index'
import enAuth from './locales/en/auth.json'
import jaCommon from './locales/ja/common.json'

async function languageInstance(language?: string) {
  const instance = createInstance().use(dictionaryBackend).use(LanguageDetector)
  await instance.init({
    lng: language,
    resources: { en: { auth: enAuth } },
    partialBundledLanguages: true,
    maxRetries: 0,
    fallbackLng: 'en',
    supportedLngs: [...LANGUAGE_CODES],
    load: 'languageOnly',
    nonExplicitSupportedLngs: true,
    defaultNS: 'auth',
    ns: ['auth'],
    detection: {
      order: ['localStorage'],
      lookupLocalStorage: 'olivares.lang',
      caches: ['localStorage'],
    },
  })
  return instance
}

afterEach(async () => {
  vi.restoreAllMocks()
  await setLanguage('en')
})

describe('authentication translations', () => {
  // i18next appends each namespace it loads to its options' ns array. Handed the foundation
  // list itself, it grew that list with every feature a test or a page loaded, and the
  // language switch then reloaded those namespaces as if they were the foundation.
  it('keeps the foundation list to its own namespaces when another namespace loads', async () => {
    const foundation = [...FOUNDATION_NAMESPACES]
    await i18n.loadNamespaces('loading-probe')
    expect([...FOUNDATION_NAMESPACES]).toEqual(foundation)
  })
  it('keeps inactive languages out of the initial resource store', () => {
    for (const namespace of FOUNDATION_NAMESPACES) {
      expect(i18n.hasResourceBundle('en', namespace), namespace).toBe(true)
      for (const language of LANGUAGE_CODES.filter((l) => l !== 'en'))
        expect(
          i18n.hasResourceBundle(language, namespace),
          `${language}/${namespace}`,
        ).toBe(false)
    }
  })
  it.each([
    ['en', 'Sign in'],
    // language-data-begin: the Spanish dictionary value the loader must serve
    ['es', 'Iniciar sesión'],
    // language-data-end
    ['zh', '登录'],
    ['ja', 'サインイン'],
    ['de', 'Anmelden'],
    ['ru', 'Вход'],
    ['fr', 'Se connecter'],
    ['it', 'Accedi'],
    ['ko', '로그인'],
  ])(
    'loads persisted %s without unrelated auth dictionaries',
    async (code, title) => {
      localStorage.setItem('olivares.lang', code)
      const instance = await languageInstance()
      expect(instance.t('login.title')).toBe(title)
      expect(instance.language).toBe(code)
      for (const other of LANGUAGE_CODES.filter(
        (lng) => lng !== code && lng !== 'en',
      )) {
        expect(instance.hasResourceBundle(other, 'auth'), other).toBe(false)
      }
      expect(instance.t('login.title', { lng: 'en' })).toBe('Sign in')
    },
  )

  it('starts in a persisted language with its whole foundation fetched, and no other language', async () => {
    localStorage.setItem('olivares.lang', 'ja')
    const instance = createInstance()
      .use(dictionaryBackend)
      .use(LanguageDetector)
    await instance.init({
      partialBundledLanguages: true,
      maxRetries: 0,
      fallbackLng: 'en',
      supportedLngs: [...LANGUAGE_CODES],
      load: 'languageOnly',
      defaultNS: 'common',
      ns: [...FOUNDATION_NAMESPACES],
      detection: {
        order: ['localStorage'],
        lookupLocalStorage: 'olivares.lang',
        caches: [],
      },
    })
    expect(instance.language).toBe('ja')
    for (const namespace of FOUNDATION_NAMESPACES)
      expect(instance.hasResourceBundle('ja', namespace), namespace).toBe(true)
    expect(instance.t('common:actions.save')).toBe(jaCommon.actions.save)
    for (const other of LANGUAGE_CODES.filter(
      (lng) => lng !== 'ja' && lng !== 'en',
    ))
      expect(instance.hasResourceBundle(other, 'common'), other).toBe(false)
  })

  it('resolves a regional persisted language and retains English missing-key fallback', async () => {
    localStorage.setItem('olivares.lang', 'es-ES')
    const instance = await languageInstance()
    // language-data-begin: the Spanish dictionary value the loader must serve
    expect(instance.t('login.title')).toBe('Iniciar sesión')
    // language-data-end
    instance.addResourceBundle('en', 'auth', {
      fallbackProbe: 'Available offline',
    })
    expect(instance.t('fallbackProbe')).toBe('Available offline')
  })

  it('does not change visible language until the requested dictionary is ready', async () => {
    const instance = await languageInstance('en')
    const read = dictionaryBackend.read.bind(dictionaryBackend)
    let finish: (() => void) | undefined
    vi.spyOn(dictionaryBackend, 'read').mockImplementationOnce(
      (language, namespace, callback) => {
        finish = () => read(language, namespace, callback)
      },
    )
    const switching = instance.changeLanguage('es')
    expect(instance.t('login.title')).toBe('Sign in')
    finish!()
    await switching
    // language-data-begin: the Spanish dictionary value the loader must serve
    expect(instance.t('login.title')).toBe('Iniciar sesión')
    // language-data-end
    await instance.changeLanguage('en')
    expect(instance.t('login.title')).toBe('Sign in')
    await instance.changeLanguage('es')
    // language-data-begin: the Spanish dictionary value the loader must serve
    expect(instance.t('login.title')).toBe('Iniciar sesión')
    // language-data-end
  })

  it('keeps login usable offline after a failed chunk and supports explicit retry', async () => {
    vi.spyOn(dictionaryBackend, 'read').mockImplementationOnce(
      (_language, _namespace, callback) => {
        callback(new Error('Offline chunk fixture'), true)
      },
    )
    const instance = await languageInstance('es')
    expect(instance.t('login.title')).toBe('Sign in')
    expect(instance.hasResourceBundle('es', 'auth')).toBe(false)
    await instance.reloadResources(['es'], ['auth'])
    // language-data-begin: the Spanish dictionary value the loader must serve
    expect(instance.t('login.title')).toBe('Iniciar sesión')
    // language-data-end
    expect(instance.hasResourceBundle('es', 'auth')).toBe(true)
  })

  it('switches and persists the console language through its public helper', async () => {
    await setLanguage('es')
    // language-data-begin: the Spanish dictionary value the loader must serve
    expect(i18n.t('auth:login.title')).toBe('Iniciar sesión')
    // language-data-end
    expect(document.documentElement.lang).toBe('es')
    expect(localStorage.getItem('olivares.lang')).toBe('es')
    await setLanguage('en')
    expect(i18n.t('auth:login.title')).toBe('Sign in')
  })
})

describe('feature translations', () => {
  // A feature bundles English and names its other dictionaries by URL: its chunk must
  // not carry ten languages the person does not use.
  const probeUrls = (feature: string) =>
    Object.fromEntries(
      LANGUAGE_CODES.filter((code) => code !== 'en').map((code) => [
        `./${code}.json`,
        `/assets/${feature}/${code}.json`,
      ]),
    )
  function serveProbes(fail = false) {
    const online = globalThis.fetch
    return vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input)
      const probe = /^\/assets\/probe[^/]*\/([a-z]{2})\.json$/.exec(url)
      if (!probe) return online(input, init)
      if (fail) return Promise.reject(new TypeError('Failed to fetch'))
      return Promise.resolve(
        new Response(JSON.stringify({ greeting: `hello-${probe[1]}` }), {
          headers: { 'content-type': 'application/json' },
        }),
      )
    })
  }
  const probeCalls = (
    network: ReturnType<typeof serveProbes>,
    feature: string,
  ) =>
    network.mock.calls
      .map(([input]) => String(input))
      .filter((url) => url.startsWith(`/assets/${feature}/`))

  it('fetches nothing for a feature while the console is in English', async () => {
    const network = serveProbes()
    await registerTranslations(
      'probeEnglish',
      { en: { greeting: 'hello' } },
      probeUrls('probeEnglish'),
    )
    expect(probeCalls(network, 'probeEnglish')).toEqual([])
    expect(i18n.t('probeEnglish:greeting')).toBe('hello')
  })

  it('fetches only the active language when a feature registers, and another when it is chosen', async () => {
    await setLanguage('ja')
    const network = serveProbes()
    await registerTranslations(
      'probeActive',
      { en: { greeting: 'hello' } },
      probeUrls('probeActive'),
    )
    expect(probeCalls(network, 'probeActive')).toEqual([
      '/assets/probeActive/ja.json',
    ])
    expect(i18n.t('probeActive:greeting')).toBe('hello-ja')
    await setLanguage('de')
    expect(probeCalls(network, 'probeActive')).toEqual([
      '/assets/probeActive/ja.json',
      '/assets/probeActive/de.json',
    ])
    expect(i18n.t('probeActive:greeting')).toBe('hello-de')
  })

  it('keeps a feature in English when its dictionary cannot load, and fetches it again when chosen again', async () => {
    await setLanguage('fr')
    const offline = serveProbes(true)
    await registerTranslations(
      'probeOffline',
      { en: { greeting: 'hello' } },
      probeUrls('probeOffline'),
    )
    expect(i18n.t('probeOffline:greeting')).toBe('hello')
    offline.mockRestore()
    const network = serveProbes()
    await setLanguage('en')
    await setLanguage('fr')
    expect(probeCalls(network, 'probeOffline')).toEqual([
      '/assets/probeOffline/fr.json',
    ])
    expect(i18n.t('probeOffline:greeting')).toBe('hello-fr')
  })
})
