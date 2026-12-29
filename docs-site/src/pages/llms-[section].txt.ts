// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import type { APIRoute, GetStaticPaths } from 'astro'
import { getCollection } from 'astro:content'
import openapi from '../../../web/openapi/openapi.json'
import { SECTIONS, corePathCount, renderLlmsSectionTxt } from '../llms.mjs'

const CORE_PATHS = corePathCount(openapi)

// /llms-<section>.txt: section-scoped Markdown (or compact index linking to per-page .md files
// when the section exceeds the size budget). See src/llms.mjs.
export const getStaticPaths: GetStaticPaths = () =>
  SECTIONS.map(([section]) => ({ params: { section } }))

export const GET: APIRoute = async ({ params }) => {
  const section = params.section
  if (!section) return new Response('Not found', { status: 404 })
  const body = renderLlmsSectionTxt(section, await getCollection('docs'), CORE_PATHS)
  return new Response(body, {
    headers: { 'Content-Type': 'text/plain; charset=utf-8' },
  })
}
