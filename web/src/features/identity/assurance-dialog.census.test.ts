// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A step-up gate never stands around a dialog.
//
// RequireAssurance draws its step-up panel IN PLACE OF its children. Around a dialog, the
// children are the whole dialog: below the check, the dialog never opens, and the panel is
// drawn where the dialog's element sits in the page, often below the fold, under the tables.
// To the person, the control they used did nothing. Real use met this on a role change under
// the Passkey check: the demotion the administrator chose was silently not applied.
//
// A dialog that needs the step-up takes it inside: RequireAssuranceDialog (the step-up
// in the dialog, then its confirmation), or RequireAssurance inside DialogContent.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const SRC = resolve(__dirname, '../..')

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return sources(path)
    return /\.tsx$/.test(name) && !/\.test\.tsx$/.test(name) ? [path] : []
  })
}

/** Every <RequireAssurance …> whose first child element is a dialog of its own. */
function gatesAroundDialogs(source: string): string[] {
  const found: string[] = []
  const open = /<RequireAssurance\b/g
  let m: RegExpExecArray | null
  while ((m = open.exec(source))) {
    // The end of the opening tag: the first '>' outside braces.
    let i = m.index + m[0].length
    let depth = 0
    for (; i < source.length; i++) {
      const c = source[i]
      if (c === '{') depth++
      else if (c === '}') depth--
      else if (c === '>' && depth === 0) break
    }
    if (source[i - 1] === '/') continue // self-closing: no children
    const child = /^\s*<([A-Za-z][\w.]*)/.exec(source.slice(i + 1))
    if (child && /(^|\.)(\w*Dialog|AlertDialog|Sheet|Drawer)$/.test(child[1])) {
      const line = source.slice(0, m.index).split('\n').length
      found.push(`${line} <${child[1]}>`)
    }
  }
  return found
}

describe('a step-up gate never stands around a dialog', () => {
  it('knows the form it looks for', () => {
    expect(
      gatesAroundDialogs(
        '<RequireAssurance minAal={AAL.HARDWARE} action="x">\n  <ConfirmDialog open />\n</RequireAssurance>',
      ),
    ).toEqual(['1 <ConfirmDialog>'])
    expect(
      gatesAroundDialogs(
        '<DialogContent><RequireAssurance minAal={3} action="x"><Form /></RequireAssurance></DialogContent>',
      ),
    ).toEqual([])
  })

  it('finds none in the console', () => {
    const offenders = sources(SRC).flatMap((file) =>
      gatesAroundDialogs(readFileSync(file, 'utf8')).map(
        (where) => `${relative(SRC, file)}:${where}`,
      ),
    )
    expect(offenders).toEqual([])
  })
})
