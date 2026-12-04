// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const script = await readFile(new URL('./check-module-editions.mjs', import.meta.url), 'utf8')
const repo = fileURLToPath(new URL('../../', import.meta.url))

// One placed namespace per edition, one of them under its historical page name.
const specs = [
  { namespace: 'sessions', edition: 'community' },
  { namespace: 'skills', edition: 'engineer' },
  { namespace: 'finops', edition: 'business' },
]
const pageOf = { sessions: 'ii-sessions', skills: 'skills', finops: 'xi-finops' }

const GOOD = {
  sessions: 'Module II is part of Olivares AI Community and runs in every edition.',
  skills: 'Skills are part of Olivares AI Engineer and Olivares AI Business.',
  finops: 'Budgets for other people are part of Olivares AI Business.',
}

async function check(t, bodies = {}, extraSpec = []) {
  // Keep scratch on the same filesystem as the checkout, rather than shared /tmp.
  const root = await mkdtemp(join(repo, '.module-editions-test-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const put = async (path, content) => {
    const target = join(root, path)
    await mkdir(dirname(target), { recursive: true })
    await writeFile(target, content)
  }
  await put('docs-site/scripts/check-module-editions.mjs', script)
  await put('core/modulespec/modules.json', JSON.stringify([...specs, ...extraSpec]))
  for (const spec of specs) {
    const body = spec.namespace in bodies ? bodies[spec.namespace] : GOOD[spec.namespace]
    if (body === null) continue
    await put(`docs-site/src/content/docs/reference/modules/${pageOf[spec.namespace]}.md`,
      `---\ntitle: ${spec.namespace}\ndescription: >-\n  Mentions Olivares AI Business here.\n---\n\n${body}\n`)
  }
  return spawnSync(process.execPath, [join(root, 'docs-site/scripts/check-module-editions.mjs')],
    { encoding: 'utf8', timeout: 10000 })
}

test('accepts a first paragraph that names the edition of each namespace', async t => {
  const result = await check(t)
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stdout, /3 placed namespaces/)
})

test('rejects a Business page that names no edition in its first paragraph', async t => {
  const result = await check(t, { finops: 'Budgets are enforced at the cap.\n\nPart of Olivares AI Business.' })
  assert.equal(result.status, 1, result.stdout)
  assert.match(result.stderr, /finops.*xi-finops\.md.*Business/)
})

test('rejects an Engineer page that names only Business', async t => {
  const result = await check(t, { skills: 'Skills are a Business feature.' })
  assert.equal(result.status, 1, result.stdout)
  assert.match(result.stderr, /skills.*skills\.md.*Engineer/)
})

test('rejects a Community page that names no edition', async t => {
  const result = await check(t, { sessions: 'Module II is the live operation view.' })
  assert.equal(result.status, 1, result.stdout)
  assert.match(result.stderr, /sessions.*ii-sessions\.md.*Community/)
})

test('the title and description do not count, only the first paragraph', async t => {
  const result = await check(t, { finops: '# Heading\n\nImports and the heading are skipped.\n\nBusiness appears late.' })
  assert.equal(result.status, 1, result.stdout)
})

test('an edition note block at the top is the first paragraph', async t => {
  const result = await check(t, { skills: ':::note[Edition]\nSkills need Olivares AI Engineer.\n:::\n\nBody.' })
  assert.equal(result.status, 0, result.stderr)
})

test('a page missing for a placed namespace is the coverage check\'s concern, not this one', async t => {
  const result = await check(t, { skills: null })
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stdout, /2 placed namespaces/)
})

test('a namespace with no edition is rejected', async t => {
  const result = await check(t, {}, [{ namespace: 'orphan' }])
  assert.equal(result.status, 1, result.stdout)
  assert.match(result.stderr, /orphan.*no edition/)
})
