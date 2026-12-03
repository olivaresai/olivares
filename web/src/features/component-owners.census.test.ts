// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE DEFINITION PER SHARED CONSOLE PIECE. Identity and claude-policy
// each kept a copy of `_intel`'s DeclaredSection and ContractPendingNotice, and every copy
// had drifted (one knew the edition boundary, one a live route, one neither); model-ops
// and the catalog each kept their own admission verdict, admit form and policy editor, and
// voice, models and governance reused the editor's names for their own dialogs. This
// census fails when a console file other than the owner below (tests aside) declares a
// function with one of these names again.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')

/** The piece, and the one file that defines it. */
const OWNERS: Record<string, string> = {
  DeclaredSection: 'features/_intel/declared.tsx',
  ContractPendingNotice: 'features/_intel/declared.tsx',
  VerdictBody: 'features/shared/admission/verdict.tsx',
  AdmitDialog: 'features/shared/admission/admit-dialog.tsx',
  AdmitForm: 'features/shared/admission/admit-dialog.tsx',
  PolicySummary: 'features/shared/admission/policy.tsx',
  PolicyDialog: 'features/shared/admission/policy.tsx',
  PolicyForm: 'features/shared/admission/policy.tsx',
}

const SOURCES = walk(SRC, ['.ts', '.tsx'])
  .map((file) => relative(SRC, file))
  .filter((file) => !/\.test\.tsx?$/.test(file))

const defines = (src: string, name: string) =>
  new RegExp(
    `^(?:export\\s+)?(?:default\\s+)?(?:function\\s+${name}\\b|const\\s+${name}\\s*[=:])`,
    'm',
  ).test(src)

describe('each shared console piece has one definition', () => {
  it.each(Object.entries(OWNERS))('%s is defined only in %s', (name, owner) => {
    const copies = SOURCES.filter(
      (file) =>
        file !== owner &&
        defines(readFileSync(resolve(SRC, file), 'utf8'), name),
    )
    expect(copies).toEqual([])
  })
})
