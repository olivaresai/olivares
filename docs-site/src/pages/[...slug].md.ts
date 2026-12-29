// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import type { APIRoute, GetStaticPaths } from 'astro'
import { getCollection } from 'astro:content'
import openapi from '../../../web/openapi/openapi.json'
import { corePathCount, pagesBySection, renderPageMarkdown } from '../llms.mjs'

const CORE_PATHS = corePathCount(openapi)

// /<slug>.md: standalone Markdown for every English, non-draft, non-archived docs page listed by
// /llms.txt. Emitted as dist/<slug>.md so it never collides with dist/<slug>/index.html.
export const getStaticPaths: GetStaticPaths = async () => {
  const pages = pagesBySection(await getCollection('docs')).flatMap((section) => section.pages)
  return pages.map((entry) => ({
    params: { slug: entry.id },
    props: { entry },
  }))
}

export const GET: APIRoute = ({ props }) =>
  new Response(renderPageMarkdown(props.entry, CORE_PATHS), {
    headers: { 'Content-Type': 'text/markdown; charset=utf-8' },
  })
