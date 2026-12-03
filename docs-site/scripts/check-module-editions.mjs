// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:module-editions — a reference page of a placed namespace names its edition in its first
// paragraph. The edition is the one core/modulespec/modules.json gives; this file holds no roster.

import { readFile, access } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const here = (p) => fileURLToPath(new URL(p, import.meta.url))
const SPEC = here('../../core/modulespec/modules.json')
const REF_DIR = here('../src/content/docs/reference/modules')
const fail = (m) => { console.error(`✗ module-editions: ${m}`); process.exit(1) }
const exists = async (p) => {
  try { await access(p); return true } catch (error) {
    if (error.code === 'ENOENT') return false
    throw error
  }
}

// Historical page names, as in check-module-coverage.mjs. A namespace without an entry uses its own name.
const LEGACY_SLUGS = {
  accessmap: 'iii-access-map',
  adoption: 'claudeadoption',
  capabilities: 'v-capabilities',
  catalog: 'xiv-catalog',
  compliance: 'xiii-compliance',
  deploy: 'vii-deploy',
  evals: 'xii-evals',
  finops: 'xi-finops',
  governance: 'vi-governance',
  health: 'xxii-health',
  inventory: 'i-inventory',
  knowledge: 'viii-knowledge',
  liveingest: 'live-ingest',
  models: 'x-models',
  notify: 'xv-notify',
  orchestration: 'iv-orchestration',
  posture: 'posture-export',
  redteam: 'xviii-redteam',
  sandbox: 'xvii-sandbox',
  security: 'ix-security',
  sessions: 'ii-sessions',
  voice: 'xvi-voice',
}

// What the first paragraph must contain for each edition.
const NAMES = {
  community: { word: 'Community', pattern: /\bCommunity\b|\bevery edition\b/ },
  engineer: { word: 'Engineer', pattern: /\bEngineer\b/ },
  business: { word: 'Business', pattern: /\bBusiness\b/ },
}

// The first paragraph of the body: after the front matter, skipping blank lines, imports,
// headings and the `:::` fences of an admonition (its text is the paragraph).
function firstParagraph(source) {
  const body = source.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, '')
  const lines = []
  for (const raw of body.split(/\r?\n/)) {
    const line = raw.trim()
    const skipped = line === '' || line.startsWith('import ') || line.startsWith('#') ||
      line.startsWith(':::') || line.startsWith('<!--')
    if (skipped) {
      if (lines.length > 0) break
      continue
    }
    lines.push(line)
  }
  return lines.join(' ')
}

const specs = JSON.parse(await readFile(SPEC, 'utf8'))
let checked = 0
const problems = []
for (const { namespace, edition } of specs) {
  if (!NAMES[edition]) fail(`namespace "${namespace}" has no edition in core/modulespec/modules.json`)
  const slug = LEGACY_SLUGS[namespace] ?? namespace
  const page = `${REF_DIR}/${slug}.md`
  if (!(await exists(page))) continue // check-module-coverage.mjs reports a missing page
  checked++
  const first = firstParagraph(await readFile(page, 'utf8'))
  if (!NAMES[edition].pattern.test(first)) {
    problems.push(`namespace "${namespace}" is ${edition}: the first paragraph of reference/modules/${slug}.md must name ${NAMES[edition].word} (it reads: "${first.slice(0, 90)}")`)
  }
}
if (problems.length > 0) fail(`${problems.length} of ${checked} pages:\n  ` + problems.join('\n  '))
console.log(`✓ module-editions: ${checked} placed namespaces name their edition in the first paragraph`)
