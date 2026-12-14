// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { spawnSync } from 'node:child_process'

const root = fileURLToPath(new URL('../../', import.meta.url))
const checker = path.join(root, 'docs-site/scripts/check-network-destinations.mjs')
const page = 'docs-site/src/content/docs/reference/network-destinations.md'
const files = [page, 'core/driverfacts/facts.go', 'modules/sessions/own_login_hosts.go', 'modules/sessions/driver_opencode.go', 'modules/sessions/child_launch.go', 'modules/sessions/provider_profile_packages.go', 'modules/sessions/provider_record.go']

test('the check rejects a stale page when any host table changes', async (t) => {
  const dir = await mkdtemp(path.join(tmpdir(), 'network-destinations-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const originals = new Map()
  for (const file of files) {
    const text = await readFile(path.join(root, file), 'utf8')
    originals.set(file, text)
    await mkdir(path.dirname(path.join(dir, file)), { recursive: true })
    await writeFile(path.join(dir, file), text)
  }
  const check = () => spawnSync(process.execPath, [checker, dir], { encoding: 'utf8' })
  const initial = check()
  assert.equal(initial.status, 0, initial.stderr)
  const stale = /differ from their sources/
  for (const [file, before, after, refusal = stale] of [
    [files[1], '"auth.openai.com"', '"changed.invalid"'],
    [files[1], 'printed by Codex 0.166.0', 'printed by Codex 0.999.0'],
    [files[2], '"https://models.opencode.ai"', '"https://changed.invalid"'],
    [files[2], '"https://api2.cursor.sh"', '"https://changed.invalid"'],
    [files[2], 'measured on OpenCode 1.19.4 behind', 'measured on OpenCode 1.99.4 behind'],
    [files[2], 'service-urls.ts (2026.10.22-27dcf5f)', 'service-urls.ts (2026.99.22-27dcf5f)'],
    [files[2], 'var openCodeOwnLoginHosts =', 'var openCodeChangedHosts =', /Missing source table openCodeOwnLoginHosts/],
    [files[3], 'const openCodeHostedProviderID = "opencode"', 'const openCodeHostedProviderID = "changed"', /OpenCode login method opencode has no host table mapping/],
    [files[4], 'bound.Endpoint', 'bound.Changed'],
    [files[5], 'append(spec.NetworkPolicy.Providers, r.URL)', 'append(spec.NetworkPolicy.Providers, r.Changed)'],
    [files[6], 'https://api.openai.com/v1', 'https://changed.invalid/v1'],
    [page, '| `codex` | `vendor-login` |', '| `missing` | `vendor-login` |'],
  ]) {
    await t.test(`${file}: ${before}`, async () => {
      assert.ok(originals.get(file).includes(before))
      await writeFile(path.join(dir, file), originals.get(file).replaceAll(before, after))
      const result = check()
      assert.equal(result.status, 1, result.stderr)
      assert.match(result.stderr, refusal)
      await writeFile(path.join(dir, file), originals.get(file))
    })
  }
})

test('the generated table has no duplicate destination rows', async () => {
  const text = await readFile(path.join(root, page), 'utf8')
  const rows = text.split('\n').filter((line) => line.startsWith('| `'))
  assert.ok(rows.length > 0, 'expected destination rows')
  const seen = new Set()
  const duplicates = []
  for (const row of rows) {
    if (seen.has(row)) duplicates.push(row)
    seen.add(row)
  }
  assert.deepEqual(duplicates, [], `duplicate rows in ${page}`)
})
