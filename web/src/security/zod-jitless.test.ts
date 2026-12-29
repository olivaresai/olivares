// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Under the console's CSP, Zod's probe for `new Function` is a violation the browser reports on
// every page load. The document sets Zod's `jitless` before any bundle runs (index.html,
// data-zod-jitless), so the library itself stays out of the startup bundle. The name of the
// object is Zod's: these cases run THAT script, as shipped, against the installed Zod, so an
// upgrade that stops reading it fails here. A process of its own, because Zod reads the object
// once, when it loads. The browser's own report is e2e/foundation.spec.ts.
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const webDir = join(__dirname, '../..')
const html = readFileSync(join(__dirname, '../../index.html'), 'utf8')
const tag =
  /<script nonce="__CSP_NONCE__" data-zod-jitless>([\s\S]*?)<\/script>/
const script = tag.exec(html)?.[1]

/** Runs `before`, loads Zod, builds and uses a schema; counts the `new Function` calls. */
function zodAfter(before: string): { probes: number; parsed: boolean } {
  const program = `
    ${before}
    let probes = 0
    globalThis.Function = new Proxy(Function, {
      construct(target, args) {
        probes++
        return new target(...args)
      },
    })
    const { z } = await import('zod')
    const parsed = z.object({ a: z.string() }).safeParse({ a: 'x' }).success
    console.log(JSON.stringify({ probes, parsed }))`
  return JSON.parse(
    execFileSync(process.execPath, ['--input-type=module', '-e', program], {
      cwd: webDir,
      encoding: 'utf8',
      stdio: 'pipe',
      timeout: 20_000,
    }),
  ) as { probes: number; parsed: boolean }
}

describe('Zod does not try what the CSP refuses (index.html)', () => {
  it('is told so by the document, before the module bundle', () => {
    expect(script).toBeTruthy()
    expect(html.search(tag)).toBeLessThan(html.indexOf('<script type="module"'))
  })

  it('never calls new Function, and still validates', () => {
    expect(zodAfter(script as string)).toEqual({ probes: 0, parsed: true })
  })

  it('would call it without the script', () => {
    expect(zodAfter('').probes).toBeGreaterThan(0)
  })
})
