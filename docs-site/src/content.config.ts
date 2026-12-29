// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { defineCollection } from 'astro:content'
import { z } from 'astro/zod'
import { docsLoader } from '@astrojs/starlight/loaders'
import { docsSchema } from '@astrojs/starlight/schema'
import { PUBLISHED_LOCALES } from './site-locales.mjs'

// Non-English entries never read raw `entry.body` at render time (only English
// pages feed `llms-full.txt`). Omitting duplicate raw Markdown bodies on the
// localized pages trims ~84 MiB from `data-store.json`, keeping the serialized
// store well below V8's 512 MiB string ceiling.
const LOCALE_PREFIX = new RegExp(`^(?:${PUBLISHED_LOCALES.join('|')})/`)
const baseDocsLoader = docsLoader()
const docsCollectionLoader: typeof baseDocsLoader = {
  ...baseDocsLoader,
  load(context) {
    const origSet = context.store.set.bind(context.store)
    context.store.set = (entry) => {
      if (LOCALE_PREFIX.test(entry.id) && entry.body !== undefined) {
        const { body: _unused, ...rest } = entry
        return origSet(rest)
      }
      return origSet(entry)
    }
    return baseDocsLoader.load(context)
  },
}

// The install panel of the home page (src/components/Hero.astro): its text, in the page's language.
const install = z.object({ title: z.string(), description: z.string(), note: z.string() }).optional()

export const collections = {
  docs: defineCollection({ loader: docsCollectionLoader, schema: docsSchema({ extend: z.object({ install }) }) }),
}
