// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE CLOCK HOOK. Sessions kept `useNow`, the relative-time label kept
// another `useNow`, the live figures kept `useSecondClock` and the rail kept
// `useMinuteClock`: four hooks that each set an interval to read the time, with different
// rules for reduced motion and for a clock that starts late. `useClock` in
// `features/shared/clock.ts` is the one now. This census parses every console file (tests
// aside) and fails when any other hook starts an interval.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import ts from 'typescript'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '../..')
const OWNER = 'features/shared/clock.ts:useClock'

/** The name a hook is declared under: `function useX`, `const useX = () =>`. */
function hookName(node: ts.Node): string | undefined {
  if (ts.isFunctionDeclaration(node) && node.name) return node.name.text
  if (
    ts.isVariableDeclaration(node) &&
    ts.isIdentifier(node.name) &&
    node.initializer &&
    (ts.isArrowFunction(node.initializer) ||
      ts.isFunctionExpression(node.initializer))
  )
    return node.name.text
  return undefined
}

/** `setInterval(…)` or `window.setInterval(…)` anywhere under `node`. */
function startsInterval(node: ts.Node): boolean {
  let found = false
  const visit = (n: ts.Node) => {
    if (found) return
    if (ts.isCallExpression(n)) {
      const callee = n.expression
      const name = ts.isIdentifier(callee)
        ? callee.text
        : ts.isPropertyAccessExpression(callee)
          ? callee.name.text
          : ''
      if (name === 'setInterval') found = true
    }
    ts.forEachChild(n, visit)
  }
  visit(node)
  return found
}

function clockHooks(file: string): string[] {
  const text = readFileSync(resolve(SRC, file), 'utf8')
  if (!text.includes('setInterval')) return []
  const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true)
  const out: string[] = []
  const visit = (node: ts.Node) => {
    const name = hookName(node)
    if (name && /^use[A-Z]/.test(name) && startsInterval(node))
      out.push(`${file}:${name}`)
    ts.forEachChild(node, visit)
  }
  visit(source)
  return out
}

describe('the console keeps one clock hook', () => {
  it('only useClock starts an interval', () => {
    const hooks = walk(SRC, ['.ts', '.tsx'])
      .map((file) => relative(SRC, file))
      .filter((file) => !/\.test\.tsx?$/.test(file))
      .flatMap(clockHooks)
    expect(hooks).toEqual([OWNER])
  })
})
