// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { filterEnglishOnlyApiHead, isEnglishOnlyApi } from '../src/site-locales.mjs'

describe('English-only OpenAPI hreflang filter', () => {
  it('identifies /reference/api/* and /reference/api-beta/* routes accurately', () => {
    assert.equal(isEnglishOnlyApi('/reference/api/'), true)
    assert.equal(isEnglishOnlyApi('/reference/api-beta/'), true)
    assert.equal(isEnglishOnlyApi('/reference/api/operations/acceptinvite/'), true)
    assert.equal(isEnglishOnlyApi('/reference/api-beta/operations/v1mfoo/'), true)
    assert.equal(isEnglishOnlyApi('/reference/supported-tools/'), false)
    assert.equal(isEnglishOnlyApi('/es/reference/supported-tools/'), false)
    assert.equal(isEnglishOnlyApi('/'), false)
  })

  it('strips non-English hreflang alternates on OpenAPI routes while preserving en, x-default, and canonical links', () => {
    const head = [
      { tag: 'link', attrs: { rel: 'canonical', href: 'https://docs.olivares.ai/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'en', href: 'https://docs.olivares.ai/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'x-default', href: 'https://docs.olivares.ai/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'es', href: 'https://docs.olivares.ai/es/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'zh-CN', href: 'https://docs.olivares.ai/zh/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'ru', href: 'https://docs.olivares.ai/ru/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'ja', href: 'https://docs.olivares.ai/ja/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'de', href: 'https://docs.olivares.ai/de/reference/api/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'fr', href: 'https://docs.olivares.ai/fr/reference/api/' } },
      { tag: 'meta', attrs: { name: 'description', content: 'API docs' } },
    ]
    filterEnglishOnlyApiHead(head, '/reference/api/')
    const hreflangs = head.filter((t) => t.attrs?.hreflang).map((t) => t.attrs.hreflang)
    assert.deepEqual(hreflangs, ['en', 'x-default'])
    assert.equal(head.length, 4)
  })

  it('leaves hreflang alternates untouched on translated documentation routes', () => {
    const head = [
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'en', href: 'https://docs.olivares.ai/start/quickstart/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'es', href: 'https://docs.olivares.ai/es/start/quickstart/' } },
      { tag: 'link', attrs: { rel: 'alternate', hreflang: 'x-default', href: 'https://docs.olivares.ai/start/quickstart/' } },
    ]
    filterEnglishOnlyApiHead(head, '/start/quickstart/')
    assert.equal(head.length, 3)
  })
})
