// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LEDGER QUERY'S REMOVE BUTTON IS AT LEAST 24 px (WCAG 2.5.8), and its chip is tall enough
// to hold it: a 24 px button in a 24 px chip with a 1 px border spills over the border.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const source = readFileSync(resolve(__dirname, 'ledger-query.tsx'), 'utf8')

describe('the Ledger query chip', () => {
  it('holds a 24 px remove button inside a 28 px chip', () => {
    const remove =
      /aria-label=\{t\('ledger\.remove'[^]*?className="([^"]*)"/.exec(source)
    expect(remove?.[1]).toMatch(/(?<![\w-])size-6(?![\w-])/)
    const chip = /<li\s+key=\{token\.filter\}\s+className="([^"]*)"/.exec(
      source,
    )
    expect(chip?.[1]).toMatch(/(?<![\w-])h-7(?![\w-])/)
  })
})
